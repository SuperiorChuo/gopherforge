package system

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/file/internal/config"
	localmodel "github.com/go-admin-kit/services/file/internal/model"
	"github.com/go-admin-kit/services/file/internal/pkg/upload"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

var (
	ErrPresignTokenInvalid   = errors.New("invalid presign upload token")
	ErrPresignTokenExpired   = errors.New("presign upload token has expired")
	ErrPresignTokenForbidden = errors.New("presign upload token does not belong to current user")
)

var (
	ephemeralPresignSecretOnce sync.Once
	ephemeralPresignSecret     []byte
)

func presignTokenSecret() []byte {
	if s := strings.TrimSpace(config.Cfg.Upload.URLSignSecret); s != "" {
		return []byte(s)
	}
	if s := strings.TrimSpace(config.Cfg.JWT.Secret); s != "" {
		return []byte(s)
	}
	ephemeralPresignSecretOnce.Do(func() {
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err != nil {
			panic(fmt.Sprintf("presign: crypto/rand unavailable: %v", err))
		}
		ephemeralPresignSecret = buf
	})
	return ephemeralPresignSecret
}

// PresignUploadRequest describes a client's request to obtain a direct object
// storage upload URL.
type PresignUploadRequest struct {
	FileName       string `json:"file_name" binding:"required"`
	FileSize       int64  `json:"file_size" binding:"required"`
	ContentType    string `json:"content_type"`
	ExpiresSeconds int    `json:"expires_seconds"`
}

// PresignUploadResponse returns either a presigned direct upload grant (for
// S3/MinIO) or a graceful local-storage fallback hint.
type PresignUploadResponse struct {
	Supported        bool              `json:"supported"`
	Mode             string            `json:"mode"`
	StorageType      string            `json:"storage_type"`
	Method           string            `json:"method,omitempty"`
	UploadURL        string            `json:"upload_url,omitempty"`
	ObjectKey        string            `json:"object_key,omitempty"`
	UploadToken      string            `json:"upload_token,omitempty"`
	Headers          map[string]string `json:"headers,omitempty"`
	ExpiresIn        int               `json:"expires_in,omitempty"`
	ExpiresAt        *time.Time        `json:"expires_at,omitempty"`
	FallbackEndpoint string            `json:"fallback_endpoint,omitempty"`
}

// PresignConfirmRequest registers an object previously uploaded directly to
// object storage using the signed upload_token issued by PresignUploadContext.
type PresignConfirmRequest struct {
	UploadToken string `json:"upload_token" binding:"required"`
	Hash        string `json:"hash"`
}

// PresignDownloadResponse describes a temporary direct download URL (or proxy
// fallback when stored on local disk).
type PresignDownloadResponse struct {
	Supported   bool       `json:"supported"`
	Mode        string     `json:"mode"`
	StorageType string     `json:"storage_type"`
	DownloadURL string     `json:"download_url"`
	ExpiresIn   int        `json:"expires_in,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

type presignUploadClaims struct {
	TenantID     uint   `json:"tid"`
	UserID       uint   `json:"uid"`
	ObjectKey    string `json:"key"`
	FileName     string `json:"name"`
	ExpectedSize int64  `json:"size"`
	ContentType  string `json:"ct,omitempty"`
	ExpiresAt    int64  `json:"exp"`
}

// SetUploader replaces the underlying uploader instance (useful in tests).
func (s *FileService) SetUploader(u *upload.Uploader) {
	if s != nil && u != nil {
		s.uploader = u
	}
}

// PresignUploadContext validates quota and upload rules, then issues a signed
// S3/MinIO direct PUT URL and tamper-proof upload_token. When running on local
// storage, it returns Supported=false with Mode="local" so callers fall back
// cleanly to /api/v1/files/upload.
func (s *FileService) PresignUploadContext(ctx context.Context, req PresignUploadRequest, userID uint) (*PresignUploadResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.enforceStorageQuota(ctx, req.FileSize); err != nil {
		return nil, err
	}

	ttl := time.Duration(req.ExpiresSeconds) * time.Second
	grant, err := s.uploader.PresignPutContext(ctx, req.FileName, req.FileSize, req.ContentType, ttl)
	if err != nil {
		if errors.Is(err, upload.ErrPresignNotSupported) {
			return &PresignUploadResponse{
				Supported:        false,
				Mode:             "local",
				StorageType:      s.uploader.StorageType(),
				FallbackEndpoint: "/api/v1/files/upload",
			}, nil
		}
		return nil, err
	}

	tenantID := tenant.IDFromContext(ctx)
	if tenantID == 0 {
		tenantID = 1
	}

	// Keep the confirm token valid slightly longer than the PUT URL so an upload
	// that finishes near expiry can still be confirmed.
	confirmExp := grant.ExpiresAt.Add(5 * time.Minute)
	token, err := signPresignUploadToken(presignUploadClaims{
		TenantID:     tenantID,
		UserID:       userID,
		ObjectKey:    grant.ObjectKey,
		FileName:     grant.FileName,
		ExpectedSize: req.FileSize,
		ContentType:  strings.TrimSpace(req.ContentType),
		ExpiresAt:    confirmExp.Unix(),
	})
	if err != nil {
		return nil, err
	}

	var headers map[string]string
	if ct := strings.TrimSpace(req.ContentType); ct != "" {
		headers = map[string]string{"Content-Type": ct}
	}
	expAt := grant.ExpiresAt
	return &PresignUploadResponse{
		Supported:   true,
		Mode:        "direct",
		StorageType: grant.StorageType,
		Method:      grant.Method,
		UploadURL:   grant.UploadURL,
		ObjectKey:   grant.ObjectKey,
		UploadToken: token,
		Headers:     headers,
		ExpiresIn:   grant.ExpiresInSeconds,
		ExpiresAt:   &expAt,
	}, nil
}

// ConfirmPresignUploadContext verifies the HMAC upload token, inspects the
// object in S3/MinIO (existence, size, quota, magic-byte MIME check), and
// persists the file metadata row.
func (s *FileService) ConfirmPresignUploadContext(ctx context.Context, req PresignConfirmRequest, userID uint) (*localmodel.File, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	claims, err := verifyPresignUploadToken(req.UploadToken, time.Now())
	if err != nil {
		return nil, err
	}

	tenantID := tenant.IDFromContext(ctx)
	if tenantID == 0 {
		tenantID = 1
	}
	if claims.TenantID != tenantID || claims.UserID != userID {
		return nil, ErrPresignTokenForbidden
	}

	info, err := s.uploader.VerifyPresignedObjectContext(ctx, claims.ObjectKey, claims.FileName, claims.ContentType)
	if err != nil {
		return nil, err
	}
	if err := s.enforceStorageQuota(ctx, info.FileSize); err != nil {
		_ = s.uploader.DeleteContext(ctx, info.FilePath)
		return nil, err
	}

	hash := strings.TrimSpace(req.Hash)
	if hash == "" {
		hash = info.Hash
	}

	record := &localmodel.File{
		TenantID:    tenantID,
		UserID:      userID,
		FileName:    info.FileName,
		FilePath:    info.FilePath,
		FileSize:    info.FileSize,
		FileType:    info.FileType,
		MimeType:    info.MimeType,
		Extension:   info.Extension,
		StorageType: info.StorageType,
		URL:         info.URL,
		Hash:        hash,
	}
	if err := s.fileDAO.CreateContext(ctx, record); err != nil {
		_ = s.uploader.DeleteContext(ctx, info.FilePath)
		return nil, err
	}
	return record, nil
}

// PresignDownloadContext issues a temporary direct object-storage download URL
// for S3/MinIO files, or returns a proxy fallback pointer for local files.
func (s *FileService) PresignDownloadContext(ctx context.Context, file *localmodel.File, expiry time.Duration) (*PresignDownloadResponse, error) {
	if file == nil {
		return nil, ErrFileNotFoundOrPermissionDenied
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ttl := upload.NormalizePresignTTL(expiry)
	signedURL, err := s.uploader.PresignGetForStorageTypeContext(ctx, file.StorageType, file.FilePath, file.FileName, ttl)
	if err != nil {
		if errors.Is(err, upload.ErrPresignNotSupported) {
			storageType := strings.TrimSpace(file.StorageType)
			if storageType == "" {
				storageType = "local"
			}
			return &PresignDownloadResponse{
				Supported:   false,
				Mode:        "proxy",
				StorageType: storageType,
				DownloadURL: fmt.Sprintf("/api/v1/files/%d/download", file.ID),
			}, nil
		}
		return nil, err
	}
	expAt := time.Now().UTC().Add(ttl)
	return &PresignDownloadResponse{
		Supported:   true,
		Mode:        "presigned",
		StorageType: file.StorageType,
		DownloadURL: signedURL,
		ExpiresIn:   int(ttl.Seconds()),
		ExpiresAt:   &expAt,
	}, nil
}

func signPresignUploadToken(claims presignUploadClaims) (string, error) {
	raw, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, presignTokenSecret())
	_, _ = mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return payload + "." + sig, nil
}

func verifyPresignUploadToken(token string, now time.Time) (*presignUploadClaims, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, ErrPresignTokenInvalid
	}
	mac := hmac.New(sha256.New, presignTokenSecret())
	_, _ = mac.Write([]byte(parts[0]))
	expectedSig := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(parts[1]), []byte(expectedSig)) {
		return nil, ErrPresignTokenInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, ErrPresignTokenInvalid
	}
	var claims presignUploadClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, ErrPresignTokenInvalid
	}
	if claims.ObjectKey == "" || claims.FileName == "" {
		return nil, ErrPresignTokenInvalid
	}
	if claims.ExpiresAt <= now.Unix() {
		return nil, ErrPresignTokenExpired
	}
	return &claims, nil
}
