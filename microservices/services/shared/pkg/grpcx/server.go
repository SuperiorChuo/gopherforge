package grpcx

import (
	"context"
	"crypto/subtle"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/envsecret"
	"github.com/go-admin-kit/services/shared/pkg/tlsutil"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"
)

const (
	defaultKeepAliveTime         = 30 * time.Second
	defaultKeepAliveTimeout      = 10 * time.Second
	defaultMaxConnectionAge      = 5 * time.Minute
	defaultMaxConnectionAgeGrace = 15 * time.Second

	// InternalTokenMetadataKey 是内部 gRPC 零信任鉴权元数据键。
	InternalTokenMetadataKey = "x-internal-token"
)

// grpcWriter 用于 gRPC 拦截器日志输出，默认写 stderr，可由调用方覆盖。
var grpcWriter io.Writer = os.Stderr

// exitFunc 可测：GRPC_TLS_REQUIRED 失败时调用（默认 os.Exit）。
var exitFunc = os.Exit

func SetGRPCLogWriter(w io.Writer) {
	if w != nil {
		grpcWriter = w
	}
}

// tlsRequired 为 true 时：服务端/客户端缺证书不得明文启动。
// 开关：GRPC_TLS_REQUIRED=1|true（显式强制，不随 production 自动启用；启用前须配置证书）。
func tlsRequired() bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv("GRPC_TLS_REQUIRED")))
	return v == "1" || v == "true" || v == "yes"
}

func grpcInternalToken() string {
	return strings.TrimSpace(envsecret.Get("GRPC_INTERNAL_TOKEN", ""))
}

func grpcAuthRequired() bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv("GRPC_AUTH_REQUIRED")))
	return v == "1" || v == "true" || v == "yes"
}

// reflectionEnabled 生产环境默认关闭 gRPC Server Reflection，防内网服务探测枚举；
// 可通过 GRPC_REFLECTION_ENABLED=1|true 显式开启，或在非生产通过 0|false 关闭。
func reflectionEnabled() bool {
	if raw := strings.TrimSpace(strings.ToLower(os.Getenv("GRPC_REFLECTION_ENABLED"))); raw != "" {
		return raw == "1" || raw == "true" || raw == "yes"
	}
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("APP_ENV")), "production")
}

type internalTokenCreds struct {
	token string
}

func (c internalTokenCreds) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{InternalTokenMetadataKey: c.token}, nil
}

func (internalTokenCreds) RequireTransportSecurity() bool { return false }

// NewServer 创建 gRPC server。
// 若 TLS_CERT_PATH / TLS_KEY_PATH / TLS_CA_PATH 齐备 → 自动 mTLS；
// 若 GRPC_TLS_REQUIRED 且证书不全 → 进程退出（拒绝明文）。
// 开发默认无证书 = 明文，行为与历史一致。
func NewServer(opts ...grpc.ServerOption) *grpc.Server {
	return newServer(true, opts...)
}

// newServer applyEnvTLS=true 时按环境注入服务端证书。
func newServer(applyEnvTLS bool, opts ...grpc.ServerOption) *grpc.Server {
	if applyEnvTLS {
		paths := tlsutil.LoadFromEnv()
		if tlsRequired() && !paths.IsComplete() {
			fmt.Fprintf(os.Stderr, "grpcx: GRPC_TLS_REQUIRED=1 但 TLS_CERT_PATH/TLS_KEY_PATH/TLS_CA_PATH 未齐备，拒绝明文启动\n")
			exitFunc(1)
			return nil
		}
		if paths.IsComplete() {
			creds, err := tlsutil.LoadServerCredentials(paths)
			if err != nil {
				if tlsRequired() {
					fmt.Fprintf(os.Stderr, "grpcx: 加载服务端 mTLS 失败: %v\n", err)
					exitFunc(1)
					return nil
				}
				fmt.Fprintf(grpcWriter, "grpcx: mTLS 加载失败，回退明文: %v\n", err)
			} else {
				opts = append([]grpc.ServerOption{grpc.Creds(creds)}, opts...)
				fmt.Fprintf(grpcWriter, "grpcx: server mTLS enabled (cert=%s)\n", paths.CertPath)
			}
		}
	}

	token := grpcInternalToken()
	if grpcAuthRequired() && token == "" {
		fmt.Fprintf(os.Stderr, "grpcx: GRPC_AUTH_REQUIRED=1 但 GRPC_INTERNAL_TOKEN 未设置，拒绝无鉴权启动\n")
		exitFunc(1)
		return nil
	}

	unaryInterceptors := []grpc.UnaryServerInterceptor{recoveryUnaryInterceptor}
	streamInterceptors := []grpc.StreamServerInterceptor{recoveryStreamInterceptor}
	if token != "" {
		unaryInterceptors = append(unaryInterceptors, tokenAuthUnaryInterceptor(token))
		streamInterceptors = append(streamInterceptors, tokenAuthStreamInterceptor(token))
	}
	unaryInterceptors = append(unaryInterceptors, loggingUnaryInterceptor)

	baseOpts := []grpc.ServerOption{
		// Align server keepalive enforcement with Dial's 30s PermitWithoutStream client pings
		// to prevent HTTP/2 GOAWAY ENHANCE_YOUR_CALM connection thrashing.
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             15 * time.Second,
			PermitWithoutStream: true,
		}),
		// Periodically rotate long-lived HTTP/2 connections with graceful GOAWAY
		// (gRPC adds ±10% jitter automatically) so ConnPool clients rebalance across
		// replicas behind L4 VIP / ClusterIP and during rolling updates without dropping RPCs.
		grpc.KeepaliveParams(keepalive.ServerParameters{
			MaxConnectionAge:      defaultMaxConnectionAge,
			MaxConnectionAgeGrace: defaultMaxConnectionAgeGrace,
		}),
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.ChainUnaryInterceptor(unaryInterceptors...),
		grpc.ChainStreamInterceptor(streamInterceptors...),
	}
	baseOpts = append(baseOpts, opts...)
	srv := grpc.NewServer(baseOpts...)
	if reflectionEnabled() {
		reflection.Register(srv)
	}
	return srv
}

func NewServerWithTLS(paths tlsutil.CertPaths) (*grpc.Server, error) {
	if !paths.IsComplete() {
		return newServer(false), nil
	}
	creds, err := tlsutil.LoadServerCredentials(paths)
	if err != nil {
		return nil, err
	}
	return newServer(false, grpc.Creds(creds)), nil
}

func NewServerWithEnvTLS() (*grpc.Server, error) {
	return NewServerWithTLS(tlsutil.LoadFromEnv())
}

func DialWithTLS(ctx context.Context, r *Resolver, serviceName string, caPath string, opts ...grpc.DialOption) (*grpc.ClientConn, error) {
	creds, err := tlsutil.LoadClientCredentials(caPath)
	if err != nil {
		return nil, err
	}
	return Dial(ctx, r, serviceName, append([]grpc.DialOption{grpc.WithTransportCredentials(creds)}, opts...)...)
}

func DialWithMutualTLS(ctx context.Context, r *Resolver, serviceName string, paths tlsutil.CertPaths, opts ...grpc.DialOption) (*grpc.ClientConn, error) {
	creds, err := tlsutil.LoadMutualClientCredentials(paths)
	if err != nil {
		return nil, err
	}
	return Dial(ctx, r, serviceName, append([]grpc.DialOption{grpc.WithTransportCredentials(creds)}, opts...)...)
}

func DialWithEnvTLS(ctx context.Context, r *Resolver, serviceName string, opts ...grpc.DialOption) (*grpc.ClientConn, error) {
	paths := tlsutil.LoadFromEnv()
	if paths.IsComplete() {
		return DialWithMutualTLS(ctx, r, serviceName, paths, opts...)
	}
	if tlsRequired() {
		return nil, fmt.Errorf("grpcx: GRPC_TLS_REQUIRED=1 但 TLS_CERT_PATH/TLS_KEY_PATH/TLS_CA_PATH 未齐备")
	}
	caPath := strings.TrimSpace(paths.CAPath)
	if caPath == "" {
		return Dial(ctx, r, serviceName, opts...)
	}
	return DialWithTLS(ctx, r, serviceName, caPath, opts...)
}

func Dial(ctx context.Context, r *Resolver, serviceName string, opts ...grpc.DialOption) (*grpc.ClientConn, error) {
	token := grpcInternalToken()
	if grpcAuthRequired() && token == "" {
		return nil, fmt.Errorf("grpcx: GRPC_AUTH_REQUIRED=1 但 GRPC_INTERNAL_TOKEN 未设置")
	}
	addr, err := r.Resolve(ctx, serviceName)
	if err != nil {
		return nil, err
	}
	// 注意：若 opts 已含 TransportCredentials（如 DialWithTLS），后者覆盖 insecure。
	dialOpts := []grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time:                defaultKeepAliveTime,
			Timeout:             defaultKeepAliveTimeout,
			PermitWithoutStream: true,
		}),
		grpc.WithDefaultServiceConfig(`{
			"loadBalancingPolicy": "round_robin",
			"retryPolicy": {
				"maxAttempts": 3,
				"initialBackoff": "0.1s",
				"maxBackoff": "2s",
				"backoffMultiplier": 2,
				"retryableStatusCodes": ["UNAVAILABLE", "ABORTED", "RESOURCE_EXHAUSTED"]
			}
		}`),
	}
	if token != "" {
		dialOpts = append(dialOpts, grpc.WithPerRPCCredentials(internalTokenCreds{token: token}))
	}
	dialOpts = append(dialOpts, opts...)
	return grpc.NewClient(addr, dialOpts...)
}

func verifyInternalToken(ctx context.Context, fullMethod, expected string) error {
	if strings.HasPrefix(fullMethod, "/grpc.health.v1.Health/") {
		return nil
	}
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return status.Error(codes.Unauthenticated, "missing internal gRPC metadata")
	}
	vals := md.Get(InternalTokenMetadataKey)
	if len(vals) == 0 || subtle.ConstantTimeCompare([]byte(vals[0]), []byte(expected)) != 1 {
		return status.Error(codes.Unauthenticated, "invalid internal gRPC token")
	}
	return nil
}

func tokenAuthUnaryInterceptor(expected string) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if err := verifyInternalToken(ctx, info.FullMethod, expected); err != nil {
			return nil, err
		}
		return handler(ctx, req)
	}
}

func tokenAuthStreamInterceptor(expected string) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if err := verifyInternalToken(ss.Context(), info.FullMethod, expected); err != nil {
			return err
		}
		return handler(srv, ss)
	}
}

func recoveryUnaryInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(grpcWriter, "[grpcx] panic recovered: method=%s panic=%v\n", info.FullMethod, r)
			err = status.Errorf(codes.Internal, "internal error")
		}
	}()
	return handler(ctx, req)
}

func recoveryStreamInterceptor(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(grpcWriter, "[grpcx] stream panic recovered: method=%s panic=%v\n", info.FullMethod, r)
			err = status.Errorf(codes.Internal, "internal error")
		}
	}()
	return handler(srv, ss)
}

func loggingUnaryInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	start := time.Now()
	resp, err := handler(ctx, req)
	if latency := time.Since(start); err != nil || latency > time.Second {
		if err != nil {
			fmt.Fprintf(grpcWriter, "[grpcx] call failed: method=%s latency=%v err=%v\n", info.FullMethod, latency, err)
		} else {
			fmt.Fprintf(grpcWriter, "[grpcx] slow call: method=%s latency=%v\n", info.FullMethod, latency)
		}
	}
	return resp, err
}
