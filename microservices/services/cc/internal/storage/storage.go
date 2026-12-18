// Package storage provides S3/MinIO-compatible object storage for CC call recordings.
package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// ErrNotFound indicates the recording object does not exist in object storage.
var ErrNotFound = errors.New("recording object not found")

// ObjectMeta carries metadata returned when opening an archived recording.
type ObjectMeta struct {
	Size        int64
	ContentType string
	ETag        string
	ModTime     time.Time
}

// RecordingStore abstracts object storage backends (MinIO/S3 in production, MemoryStore in tests).
type RecordingStore interface {
	Type() string
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
	Open(ctx context.Context, key string) (io.ReadSeekCloser, ObjectMeta, error)
	Delete(ctx context.Context, key string) error
}

// CleanKey rejects path traversal, backslashes, and empty keys.
func CleanKey(key string) (string, error) {
	normalized := strings.TrimSpace(strings.ReplaceAll(key, "\\", "/"))
	normalized = strings.TrimPrefix(normalized, "/")
	if normalized == "" {
		return "", fmt.Errorf("invalid recording key %q", key)
	}
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return "", fmt.Errorf("invalid recording key %q", key)
		}
	}
	clean := strings.TrimPrefix(path.Clean("/"+normalized), "/")
	if clean == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("invalid recording key %q", key)
	}
	return clean, nil
}

// RecordingObjectKey builds the tenant-scoped compliance archive object key:
// cc/recordings/<tenant_id>/<YYYY>/<MM>/<call_id>.wav
func RecordingObjectKey(tenantID uint64, callID string, at time.Time) string {
	if tenantID == 0 {
		tenantID = 1
	}
	ts := at.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	safeCall := sanitizeSegment(callID)
	if safeCall == "" {
		safeCall = fmt.Sprintf("call-%d", ts.UnixNano())
	}
	return fmt.Sprintf("cc/recordings/%d/%04d/%02d/%s.wav", tenantID, ts.Year(), ts.Month(), safeCall)
}

func sanitizeSegment(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' || ch == '.' {
			b.WriteByte(ch)
		}
	}
	out := strings.Trim(b.String(), ".")
	if len(out) > 128 {
		out = out[:128]
	}
	return out
}

func safeAudioContentType(key string) string {
	switch strings.ToLower(filepath.Ext(key)) {
	case ".wav":
		return "audio/wav"
	case ".mp3":
		return "audio/mpeg"
	case ".ogg":
		return "audio/ogg"
	default:
		return "application/octet-stream"
	}
}

// ---------- MinIO / S3 ----------

// MinIOConfig configures the MinIO/S3 recording archive backend.
type MinIOConfig struct {
	Endpoint  string
	AccessKey string
	SecretKey string
	Bucket    string
	UseSSL    bool
	// Prefix optionally namespaces objects inside a shared bucket.
	// Empty keeps keys verbatim (e.g. cc/recordings/<tenant_id>/<YYYY>/<MM>/<call_id>.wav).
	Prefix string
}

// MinIO implements RecordingStore backed by MinIO or S3-compatible object storage.
type MinIO struct {
	client *minio.Client
	bucket string
	prefix string
}

// NewMinIO connects to MinIO/S3 and ensures the target bucket exists.
func NewMinIO(ctx context.Context, cfg MinIOConfig) (*MinIO, error) {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	bucket := strings.TrimSpace(cfg.Bucket)
	if endpoint == "" || bucket == "" {
		return nil, errors.New("minio endpoint and bucket required")
	}
	client, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: cfg.UseSSL,
	})
	if err != nil {
		return nil, err
	}
	exists, err := client.BucketExists(ctx, bucket)
	if err != nil {
		return nil, fmt.Errorf("minio unreachable: %w", err)
	}
	if !exists {
		if err := client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
			return nil, fmt.Errorf("create bucket %s: %w", bucket, err)
		}
	}
	return &MinIO{
		client: client,
		bucket: bucket,
		prefix: strings.Trim(cfg.Prefix, "/"),
	}, nil
}

func (m *MinIO) Type() string { return "minio" }

func (m *MinIO) objectName(key string) (string, error) {
	clean, err := CleanKey(key)
	if err != nil {
		return "", err
	}
	if m.prefix == "" {
		return clean, nil
	}
	return m.prefix + "/" + clean, nil
}

func (m *MinIO) Put(ctx context.Context, key string, r io.Reader, size int64, _ string) error {
	name, err := m.objectName(key)
	if err != nil {
		return err
	}
	_, err = m.client.PutObject(ctx, m.bucket, name, r, size, minio.PutObjectOptions{
		ContentType: safeAudioContentType(key),
	})
	return err
}

func (m *MinIO) Open(ctx context.Context, key string) (io.ReadSeekCloser, ObjectMeta, error) {
	name, err := m.objectName(key)
	if err != nil {
		return nil, ObjectMeta{}, err
	}
	stat, err := m.client.StatObject(ctx, m.bucket, name, minio.StatObjectOptions{})
	if err != nil {
		if minio.ToErrorResponse(err).Code == "NoSuchKey" {
			return nil, ObjectMeta{}, ErrNotFound
		}
		return nil, ObjectMeta{}, err
	}
	obj, err := m.client.GetObject(ctx, m.bucket, name, minio.GetObjectOptions{})
	if err != nil {
		return nil, ObjectMeta{}, err
	}
	return obj, ObjectMeta{
		Size:        stat.Size,
		ContentType: safeAudioContentType(key),
		ETag:        stat.ETag,
		ModTime:     stat.LastModified,
	}, nil
}

func (m *MinIO) Delete(ctx context.Context, key string) error {
	name, err := m.objectName(key)
	if err != nil {
		return err
	}
	return m.client.RemoveObject(ctx, m.bucket, name, minio.RemoveObjectOptions{})
}

// ---------- In-memory store (unit tests) ----------

type memoryObject struct {
	data        []byte
	contentType string
	modTime     time.Time
}

type nopSeekCloser struct {
	*bytes.Reader
}

func (nopSeekCloser) Close() error { return nil }

// MemoryStore is a concurrency-safe in-memory RecordingStore for unit tests.
type MemoryStore struct {
	mu      sync.RWMutex
	objects map[string]memoryObject
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{objects: make(map[string]memoryObject)}
}

func (m *MemoryStore) Type() string { return "memory" }

func (m *MemoryStore) Put(_ context.Context, key string, r io.Reader, _ int64, contentType string) error {
	clean, err := CleanKey(key)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if strings.TrimSpace(contentType) == "" {
		contentType = safeAudioContentType(clean)
	}
	m.mu.Lock()
	m.objects[clean] = memoryObject{
		data:        data,
		contentType: contentType,
		modTime:     time.Now().UTC(),
	}
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) Open(_ context.Context, key string) (io.ReadSeekCloser, ObjectMeta, error) {
	clean, err := CleanKey(key)
	if err != nil {
		return nil, ObjectMeta{}, err
	}
	m.mu.RLock()
	obj, ok := m.objects[clean]
	m.mu.RUnlock()
	if !ok {
		return nil, ObjectMeta{}, ErrNotFound
	}
	cp := make([]byte, len(obj.data))
	copy(cp, obj.data)
	return nopSeekCloser{Reader: bytes.NewReader(cp)}, ObjectMeta{
		Size:        int64(len(cp)),
		ContentType: obj.contentType,
		ModTime:     obj.modTime,
	}, nil
}

func (m *MemoryStore) Delete(_ context.Context, key string) error {
	clean, err := CleanKey(key)
	if err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.objects, clean)
	m.mu.Unlock()
	return nil
}
