package upload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultPresignTTL = 15 * time.Minute
	MinPresignTTL     = 60 * time.Second
	MaxPresignTTL     = 24 * time.Hour
)

// PresignUploadGrant describes a time-bounded direct upload URL issued by an
// S3-compatible object storage provider.
type PresignUploadGrant struct {
	StorageType      string
	Method           string
	UploadURL        string
	ObjectKey        string
	FileName         string
	Extension        string
	ExpiresInSeconds int
	ExpiresAt        time.Time
}

// NormalizePresignTTL clamps presigned URL lifetimes to safe bounds.
func NormalizePresignTTL(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return DefaultPresignTTL
	}
	if ttl < MinPresignTTL {
		return MinPresignTTL
	}
	if ttl > MaxPresignTTL {
		return MaxPresignTTL
	}
	return ttl
}

// StorageType returns the effective configured storage driver name.
func (u *Uploader) StorageType() string {
	if u == nil {
		return "local"
	}
	if u.provider != nil {
		return u.provider.Type()
	}
	return u.config.EffectiveStorageType()
}

// SupportsPresign reports whether the configured storage backend supports
// direct presigned URLs.
func (u *Uploader) SupportsPresign() bool {
	if u == nil || u.ensureProvider() != nil {
		return false
	}
	_, ok := u.provider.(PresignStorageProvider)
	return ok
}

// ValidatePresignRequest enforces file size, extension allow-list, and declared
// content-type checks before signing an upload URL.
func (u *Uploader) ValidatePresignRequest(fileName string, fileSize int64, contentType string) (string, string, error) {
	if fileSize <= 0 {
		return "", "", ErrFileEmpty
	}
	cleanedName := safeFileName(fileName)
	ext := strings.ToLower(filepath.Ext(cleanedName))
	if ext == "" {
		return "", "", ErrFileTypeNotAllowed
	}
	if u != nil && u.config.MaxSize > 0 {
		maxSize := int64(u.config.MaxSize) * 1024 * 1024
		if fileSize > maxSize {
			return "", "", ErrFileTooLarge
		}
	}
	if u != nil && len(u.config.AllowedTypes) > 0 && !u.isAllowedType(ext) {
		return "", "", ErrFileTypeNotAllowed
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if ct != "" && ct != "application/octet-stream" && !isCompatibleContentType(ext, ct) {
		return "", "", ErrFileTypeNotAllowed
	}
	return ext, cleanedName, nil
}

// PresignPutContext validates the upload request and generates a presigned PUT
// URL when backed by S3/MinIO. Returns ErrPresignNotSupported for local disk.
func (u *Uploader) PresignPutContext(ctx context.Context, fileName string, fileSize int64, contentType string, expiry time.Duration) (*PresignUploadGrant, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := u.ensureProvider(); err != nil {
		return nil, err
	}
	ext, cleanedName, err := u.ValidatePresignRequest(fileName, fileSize, contentType)
	if err != nil {
		return nil, err
	}
	presigner, ok := u.provider.(PresignStorageProvider)
	if !ok {
		return nil, ErrPresignNotSupported
	}
	ttl := NormalizePresignTTL(expiry)
	objectKey := u.generateObjectKey(ext)
	signedURL, err := presigner.PresignPut(ctx, objectKey, contentType, ttl)
	if err != nil {
		return nil, err
	}
	return &PresignUploadGrant{
		StorageType:      u.provider.Type(),
		Method:           http.MethodPut,
		UploadURL:        signedURL,
		ObjectKey:        objectKey,
		FileName:         cleanedName,
		Extension:        ext,
		ExpiresInSeconds: int(ttl.Seconds()),
		ExpiresAt:        time.Now().UTC().Add(ttl),
	}, nil
}

// VerifyPresignedObjectContext inspects an object uploaded directly by a client
// to object storage, verifying existence, size ceiling, and header-sniffed MIME
// compatibility. Suspicious objects are deleted immediately.
func (u *Uploader) VerifyPresignedObjectContext(ctx context.Context, objectKey, fileName, declaredMime string) (*FileInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := u.ensureProvider(); err != nil {
		return nil, err
	}
	presigner, ok := u.provider.(PresignStorageProvider)
	if !ok {
		return nil, ErrPresignNotSupported
	}
	cleanedName := safeFileName(fileName)
	ext := strings.ToLower(filepath.Ext(cleanedName))
	if ext == "" {
		return nil, ErrFileTypeNotAllowed
	}
	if len(u.config.AllowedTypes) > 0 && !u.isAllowedType(ext) {
		return nil, ErrFileTypeNotAllowed
	}

	stat, err := presigner.Stat(ctx, objectKey)
	if err != nil {
		return nil, err
	}
	if stat.Size <= 0 {
		_ = u.provider.Delete(ctx, stat.Key)
		return nil, ErrFileEmpty
	}
	if u.config.MaxSize > 0 {
		maxSize := int64(u.config.MaxSize) * 1024 * 1024
		if stat.Size > maxSize {
			_ = u.provider.Delete(ctx, stat.Key)
			return nil, ErrFileTooLarge
		}
	}

	// Sniff actual magic bytes from the stored object so a client cannot bypass
	// MIME rules by uploading disguised content to a presigned URL.
	opened, err := u.provider.Open(ctx, stat.Key)
	if err != nil {
		return nil, err
	}
	head := make([]byte, 512)
	n, readErr := io.ReadFull(opened.Body, head)
	_ = opened.Body.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("failed to inspect uploaded object: %w", readErr)
	}
	if n == 0 {
		_ = u.provider.Delete(ctx, stat.Key)
		return nil, ErrFileEmpty
	}
	sniffedMime := http.DetectContentType(head[:n])
	if !isCompatibleContentType(ext, sniffedMime) {
		_ = u.provider.Delete(ctx, stat.Key)
		return nil, ErrFileTypeNotAllowed
	}

	publicURL, err := u.provider.PublicURL(stat.Key)
	if err != nil {
		if errors.Is(err, ErrStorageProviderNotConfigured) {
			publicURL = joinPublicURL(u.config.EffectiveLocalURLPrefix(), stat.Key)
		} else {
			return nil, err
		}
	}

	mimeType := sniffedMime
	if mimeType == "application/octet-stream" && strings.TrimSpace(declaredMime) != "" {
		mimeType = strings.TrimSpace(strings.Split(declaredMime, ";")[0])
	}

	return &FileInfo{
		FileName:    cleanedName,
		FilePath:    stat.Key,
		FileSize:    stat.Size,
		FileType:    u.getFileType(ext),
		MimeType:    mimeType,
		Extension:   ext,
		StorageType: u.provider.Type(),
		URL:         publicURL,
		Hash:        stat.ETag,
	}, nil
}

// PresignGetForStorageTypeContext signs a temporary direct download URL when
// the target storage backend supports presigning.
func (u *Uploader) PresignGetForStorageTypeContext(ctx context.Context, storageType, filePath, fileName string, expiry time.Duration) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	provider, err := u.providerForStorageType(storageType)
	if err != nil {
		return "", err
	}
	presigner, ok := provider.(PresignStorageProvider)
	if !ok {
		return "", ErrPresignNotSupported
	}
	return presigner.PresignGet(ctx, filePath, fileName, NormalizePresignTTL(expiry))
}
