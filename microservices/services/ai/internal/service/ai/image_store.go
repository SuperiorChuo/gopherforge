package ai

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"gorm.io/gorm"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

const (
	maxStoredImageBytes = 10 * 1024 * 1024 // 10 MiB hard cap per generated image
	imageFetchTimeout   = 25 * time.Second
)

// ErrImageNotFound reports a missing or cross-tenant generated image.
var ErrImageNotFound = errors.New("generated image not found")

// ImageStore persists generated images in ai_generated_images and returns
// stable tenant-scoped API paths (/api/v1/ai/images/:id).
type ImageStore struct {
	db         *gorm.DB
	httpClient *http.Client
}

// NewImageStore builds an ImageStore backed by db.
func NewImageStore(db *gorm.DB) *ImageStore {
	return &ImageStore{
		db: db,
	}
}

// PersistImageResult saves all b64 and remote URL outputs from an ImageResult
// and returns durable preview URLs suitable for chat markdown and tool results.
func (s *ImageStore) PersistImageResult(
	ctx context.Context,
	userID, conversationID uint,
	modelName, prompt string,
	result aiclient.ImageResult,
) []string {
	urls := make([]string, 0, len(result.URLs)+len(result.B64))
	for _, b64 := range result.B64 {
		b64 = strings.TrimSpace(b64)
		if b64 == "" {
			continue
		}
		if savedURL, err := s.SaveFromBase64(ctx, userID, conversationID, modelName, prompt, b64); err == nil {
			urls = append(urls, savedURL)
		}
	}
	for _, remoteURL := range result.URLs {
		remoteURL = strings.TrimSpace(remoteURL)
		if remoteURL == "" {
			continue
		}
		if savedURL, err := s.SaveFromURL(ctx, userID, conversationID, modelName, prompt, remoteURL); err == nil {
			urls = append(urls, savedURL)
		} else {
			// Fall back to the upstream URL if download/persistence fails.
			urls = append(urls, remoteURL)
		}
	}
	return urls
}

// SaveFromBase64 decodes a base64 image (raw or data URI) and stores it in DB.
func (s *ImageStore) SaveFromBase64(
	ctx context.Context,
	userID, conversationID uint,
	modelName, prompt, b64 string,
) (string, error) {
	if s == nil || s.db == nil {
		return "", fmt.Errorf("image store is not configured")
	}
	raw := strings.TrimSpace(b64)
	declaredMime := ""
	if strings.HasPrefix(raw, "data:") {
		parts := strings.SplitN(raw, ",", 2)
		if len(parts) != 2 {
			return "", fmt.Errorf("invalid data URI image")
		}
		meta := strings.TrimPrefix(parts[0], "data:")
		if idx := strings.Index(meta, ";"); idx > 0 {
			declaredMime = strings.TrimSpace(meta[:idx])
		}
		raw = parts[1]
	}
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(raw)
		if err != nil {
			return "", fmt.Errorf("decode base64 image: %w", err)
		}
	}
	return s.saveBytes(ctx, userID, conversationID, modelName, prompt, declaredMime, decoded, "")
}

// SaveFromURL downloads an upstream generated image and persists it locally so
// it remains previewable even after upstream signed URLs expire.
func (s *ImageStore) SaveFromURL(
	ctx context.Context,
	userID, conversationID uint,
	modelName, prompt, remoteURL string,
) (string, error) {
	if s == nil || s.db == nil {
		return "", fmt.Errorf("image store is not configured")
	}
	remoteURL = strings.TrimSpace(remoteURL)
	if err := aiclient.ValidateEndpointURL(ctx, remoteURL); err != nil {
		return "", fmt.Errorf("invalid remote image url: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, remoteURL, nil)
	if err != nil {
		return "", err
	}
	client := s.httpClient
	if client == nil {
		client = aiclient.NewOutboundHTTPClient(imageFetchTimeout)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetch image status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxStoredImageBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxStoredImageBytes {
		return "", fmt.Errorf("generated image exceeds size limit")
	}
	contentType := strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0])
	return s.saveBytes(ctx, userID, conversationID, modelName, prompt, contentType, data, remoteURL)
}

func (s *ImageStore) saveBytes(
	ctx context.Context,
	userID, conversationID uint,
	modelName, prompt, declaredMime string,
	data []byte,
	sourceURL string,
) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("empty image payload")
	}
	if len(data) > maxStoredImageBytes {
		return "", fmt.Errorf("image exceeds 10 MiB limit")
	}
	mimeType := normalizeRasterImageMime(declaredMime, data)
	if mimeType == "" {
		return "", fmt.Errorf("unsupported image mime type")
	}

	id := newImageID()
	row := &localmodel.AIGeneratedImage{
		ID:             id,
		TenantID:       tenant.FromContextOrDefault(ctx),
		UserID:         userID,
		ConversationID: conversationID,
		ModelName:      strings.TrimSpace(modelName),
		Prompt:         strings.TrimSpace(prompt),
		MimeType:       mimeType,
		Data:           data,
		SourceURL:      strings.TrimSpace(sourceURL),
		CreatedAt:      time.Now().UTC(),
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return "", err
	}
	return "/api/v1/ai/images/" + id, nil
}

// GetImage loads a generated image scoped to the current tenant.
func (s *ImageStore) GetImage(ctx context.Context, id string) (*localmodel.AIGeneratedImage, error) {
	if s == nil || s.db == nil {
		return nil, ErrImageNotFound
	}
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 36 {
		return nil, ErrImageNotFound
	}
	var img localmodel.AIGeneratedImage
	tid := tenant.FromContextOrDefault(ctx)
	err := s.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tid).
		First(&img).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrImageNotFound
		}
		return nil, err
	}
	return &img, nil
}

func normalizeRasterImageMime(declared string, data []byte) string {
	detected := strings.ToLower(strings.TrimSpace(http.DetectContentType(data)))
	for _, candidate := range []string{detected, strings.ToLower(strings.TrimSpace(declared))} {
		switch candidate {
		case "image/png", "image/jpeg", "image/webp", "image/gif":
			return candidate
		case "image/jpg":
			return "image/jpeg"
		}
	}
	return ""
}

func newImageID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("img-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
