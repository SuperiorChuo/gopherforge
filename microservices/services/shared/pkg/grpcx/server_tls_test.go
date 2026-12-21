package grpcx

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

func TestTLSRequiredEnv(t *testing.T) {
	t.Setenv("GRPC_TLS_REQUIRED", "")
	if tlsRequired() {
		t.Fatal("empty should be false")
	}
	t.Setenv("GRPC_TLS_REQUIRED", "1")
	if !tlsRequired() {
		t.Fatal("1 should be true")
	}
	t.Setenv("GRPC_TLS_REQUIRED", "true")
	if !tlsRequired() {
		t.Fatal("true should be true")
	}
	t.Setenv("GRPC_TLS_REQUIRED", "no")
	if tlsRequired() {
		t.Fatal("no should be false")
	}
}

func TestNewServerInsecureWithoutCerts(t *testing.T) {
	t.Setenv("GRPC_TLS_REQUIRED", "")
	t.Setenv("TLS_CERT_PATH", "")
	t.Setenv("TLS_KEY_PATH", "")
	t.Setenv("TLS_CA_PATH", "")
	srv := NewServer()
	if srv == nil {
		t.Fatal("nil server")
	}
	srv.Stop()
}

func TestNewServerExitsWhenTLSRequiredWithoutCerts(t *testing.T) {
	t.Setenv("GRPC_TLS_REQUIRED", "1")
	t.Setenv("TLS_CERT_PATH", "")
	t.Setenv("TLS_KEY_PATH", "")
	t.Setenv("TLS_CA_PATH", "")

	old := exitFunc
	exited := 0
	exitFunc = func(code int) { exited = code }
	t.Cleanup(func() { exitFunc = old })

	// NewServer 在 require 且无证书时调用 exitFunc(1)；测试用桩避免真退出。
	// 调用后进程逻辑本应中止，此处仍可能返回已部分构造的 server。
	_ = NewServer()
	if exited != 1 {
		t.Fatalf("exit code = %d, want 1", exited)
	}
	_ = os.Stderr // silence unused if any
}

func generateTestPKI(t *testing.T, dir string, serial int64) (caCert *x509.Certificate, caKey *ecdsa.PrivateKey, caPath, certPath, keyPath string) {
	t.Helper()
	privCA, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}
	caTpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "gak-test-grpc-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &privCA.PublicKey, privCA)
	if err != nil {
		t.Fatalf("create CA cert: %v", err)
	}
	parsedCA, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("parse CA cert: %v", err)
	}
	caPath = filepath.Join(dir, "ca.crt")
	if err := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0o600); err != nil {
		t.Fatalf("write CA: %v", err)
	}
	certPath = filepath.Join(dir, "tls.crt")
	keyPath = filepath.Join(dir, "tls.key")
	writeLeafCert(t, parsedCA, privCA, serial, certPath, keyPath)
	return parsedCA, privCA, caPath, certPath, keyPath
}

func writeLeafCert(t *testing.T, caCert *x509.Certificate, caKey *ecdsa.PrivateKey, serial int64, certPath, keyPath string) {
	t.Helper()
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate leaf key: %v", err)
	}
	leafTpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: "go-admin-kit-identity"},
		DNSNames:     []string{"localhost", "go-admin-kit-identity"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create leaf cert: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		t.Fatalf("marshal leaf key: %v", err)
	}
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER}), 0o600); err != nil {
		t.Fatalf("write leaf cert: %v", err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatalf("write leaf key: %v", err)
	}
}

func TestMutualTLSHandshakeAndLiveCertRotation(t *testing.T) {
	dir := t.TempDir()
	caCert, caKey, caPath, certPath, keyPath := generateTestPKI(t, dir, 100)

	t.Setenv("GRPC_TLS_REQUIRED", "1")
	t.Setenv("GRPC_AUTH_REQUIRED", "1")
	t.Setenv("GRPC_INTERNAL_TOKEN", "test-mtls-internal-token")
	t.Setenv("TLS_CA_PATH", caPath)
	t.Setenv("TLS_CERT_PATH", certPath)
	t.Setenv("TLS_KEY_PATH", keyPath)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer lis.Close()

	t.Setenv("GRPC_DNS_TARGET_IDENTITY_SERVICE", "passthrough:///"+lis.Addr().String())
	srv := NewServer()
	hs := health.NewServer()
	hs.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(srv, hs)
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	resolver, err := NewResolver("disabled")
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}

	// 1. Initial mTLS handshake succeeds.
	conn1, err := DialWithEnvTLS(context.Background(), resolver, "identity-service")
	if err != nil {
		t.Fatalf("DialWithEnvTLS initial: %v", err)
	}
	defer conn1.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	resp, err := healthpb.NewHealthClient(conn1).Check(ctx, &healthpb.HealthCheckRequest{})
	if err != nil || resp.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("initial mTLS health check failed: resp=%v err=%v", resp, err)
	}

	// 2. Simulate cert-manager rotating leaf cert & key on disk without restarting server.
	writeLeafCert(t, caCert, caKey, 200, certPath, keyPath)
	conn2, err := DialWithEnvTLS(context.Background(), resolver, "identity-service")
	if err != nil {
		t.Fatalf("DialWithEnvTLS after cert rotation: %v", err)
	}
	defer conn2.Close()

	resp2, err := healthpb.NewHealthClient(conn2).Check(ctx, &healthpb.HealthCheckRequest{})
	if err != nil || resp2.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("post-rotation mTLS health check failed: resp=%v err=%v", resp2, err)
	}

	// 3. Client missing client certificate must be rejected when GRPC_TLS_REQUIRED=1.
	t.Setenv("TLS_CERT_PATH", "")
	if _, err := DialWithEnvTLS(context.Background(), resolver, "identity-service"); err == nil {
		t.Fatal("expected DialWithEnvTLS to reject incomplete mTLS paths when GRPC_TLS_REQUIRED=1")
	}
}
