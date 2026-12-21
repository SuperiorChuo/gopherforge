// Package tlsutil 服务间 mTLS 工具：加载证书、构建 TLS credentials。
//
// 内网服务间通信默认明文（insecure），生产部署时启用 mTLS：//
//   1. 证书由 cert-manager / consul-template 签发，挂载到 Pod
//   2. 服务启动时读取证书路径（环境变量 TLS_CERT_PATH / TLS_KEY_PATH / TLS_CA_PATH）
//   3. grpcx.Dial / grpcx 服务注册时自动使用 TLS credentials
//
// 用法：
//
//   // 客户端（拨号时）
//   creds, err := tlsutil.LoadClientCredentials(caPath)
//   conn, err := grpcx.Dial(ctx, resolver, "identity-service", grpc.WithTransportCredentials(creds))
//
//   // 服务端（启动时）
//   srv := grpcx.NewServer(grpc.Creds(creds))
//
// 零信任原则：证书路径为空时回退 insecure（开发模式），生产环境强制校验。
package tlsutil

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"sync"

	"google.golang.org/grpc/credentials"
)

type CertPaths struct {
	CertPath string
	KeyPath  string
	CAPath   string
}

func LoadFromEnv() CertPaths {
	return CertPaths{
		CertPath: os.Getenv("TLS_CERT_PATH"),
		KeyPath:  os.Getenv("TLS_KEY_PATH"),
		CAPath:   os.Getenv("TLS_CA_PATH"),
	}
}

func (p CertPaths) IsComplete() bool {
	return p.CertPath != "" && p.KeyPath != "" && p.CAPath != ""
}

func (p CertPaths) HasAny() bool {
	return p.CertPath != "" || p.KeyPath != "" || p.CAPath != ""
}

// dynamicBundle 支持 cert-manager 挂载 Secret 续期后的零重启热加载：
// 每次新 TLS 握手时读取磁盘 PEM，若文件变更则解析更新，若遇到瞬时半写入则平滑沿用上一版有效证书。
type dynamicBundle struct {
	paths CertPaths

	mu      sync.Mutex
	certPEM []byte
	keyPEM  []byte
	caPEM   []byte
	cert    tls.Certificate
	caPool  *x509.CertPool
}

func newDynamicBundle(paths CertPaths) (*dynamicBundle, error) {
	if !paths.IsComplete() {
		return nil, fmt.Errorf("tlsutil: incomplete cert paths (cert=%q key=%q ca=%q)",
			paths.CertPath, paths.KeyPath, paths.CAPath)
	}
	b := &dynamicBundle{paths: paths}
	if err := b.reload(true); err != nil {
		return nil, err
	}
	return b, nil
}

func (b *dynamicBundle) reload(strict bool) error {
	certPEM, err1 := os.ReadFile(b.paths.CertPath)
	keyPEM, err2 := os.ReadFile(b.paths.KeyPath)
	caPEM, err3 := os.ReadFile(b.paths.CAPath)
	if err1 != nil || err2 != nil || err3 != nil {
		if !strict {
			return nil
		}
		if err1 != nil {
			return fmt.Errorf("tlsutil: read cert %s: %w", b.paths.CertPath, err1)
		}
		if err2 != nil {
			return fmt.Errorf("tlsutil: read key %s: %w", b.paths.KeyPath, err2)
		}
		return fmt.Errorf("tlsutil: read CA bundle %s: %w", b.paths.CAPath, err3)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if bytes.Equal(certPEM, b.certPEM) && bytes.Equal(keyPEM, b.keyPEM) && bytes.Equal(caPEM, b.caPEM) && b.caPool != nil {
		return nil
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		if !strict && b.caPool != nil {
			return nil
		}
		return fmt.Errorf("tlsutil: load key pair: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		if !strict && b.caPool != nil {
			return nil
		}
		return fmt.Errorf("tlsutil: failed to parse CA bundle %s", b.paths.CAPath)
	}
	b.certPEM = certPEM
	b.keyPEM = keyPEM
	b.caPEM = caPEM
	b.cert = cert
	b.caPool = pool
	return nil
}

func (b *dynamicBundle) snapshot() (tls.Certificate, *x509.CertPool) {
	_ = b.reload(false)
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cert, b.caPool
}

func LoadServerCredentials(paths CertPaths) (credentials.TransportCredentials, error) {
	bundle, err := newDynamicBundle(paths)
	if err != nil {
		return nil, err
	}
	_, initialPool := bundle.snapshot()
	base := &tls.Config{
		ClientCAs:  initialPool,
		ClientAuth: tls.RequireAndVerifyClientCert,
		MinVersion: tls.VersionTLS12,
	}
	base.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) {
		cert, pool := bundle.snapshot()
		cfg := base.Clone()
		cfg.GetConfigForClient = nil
		cfg.Certificates = []tls.Certificate{cert}
		cfg.ClientCAs = pool
		return cfg, nil
	}
	return credentials.NewTLS(base), nil
}

// LoadMutualClientCredentials 构建双向 mTLS 客户端凭据（携带客户端证书并在 cert-manager 轮转后自动热重载）。
func LoadMutualClientCredentials(paths CertPaths) (credentials.TransportCredentials, error) {
	bundle, err := newDynamicBundle(paths)
	if err != nil {
		return nil, err
	}
	_, initialPool := bundle.snapshot()
	serverName := os.Getenv("TLS_SERVER_NAME")
	config := &tls.Config{
		RootCAs:    initialPool,
		MinVersion: tls.VersionTLS12,
		ServerName: serverName,
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			cert, _ := bundle.snapshot()
			return &cert, nil
		},
	}
	return credentials.NewTLS(config), nil
}

func LoadClientCredentials(caPath string) (credentials.TransportCredentials, error) {
	if caPath == "" {
		return nil, fmt.Errorf("tlsutil: CA path empty")
	}
	caPool, err := loadCABundle(caPath)
	if err != nil {
		return nil, err
	}
	config := &tls.Config{
		RootCAs:    caPool,
		MinVersion: tls.VersionTLS12,
		ServerName: os.Getenv("TLS_SERVER_NAME"),
	}
	return credentials.NewTLS(config), nil
}

func LoadClientCredentialsFromEnv() (credentials.TransportCredentials, error) {
	paths := LoadFromEnv()
	if paths.IsComplete() {
		return LoadMutualClientCredentials(paths)
	}
	if paths.CAPath == "" {
		return nil, fmt.Errorf("tlsutil: TLS_CA_PATH not set")
	}
	return LoadClientCredentials(paths.CAPath)
}

func loadCABundle(caPath string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(caPath)
	if err != nil {
		return nil, fmt.Errorf("tlsutil: read CA bundle %s: %w", caPath, err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("tlsutil: failed to parse CA bundle %s", caPath)
	}
	return pool, nil
}
