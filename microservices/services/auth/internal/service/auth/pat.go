package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"gorm.io/gorm"
)

const PATPrefix = "gf_pat_"

var (
	ErrPATInvalid    = errors.New("invalid personal access token")
	ErrPATExpired    = errors.New("personal access token expired")
	ErrPATRevoked    = errors.New("personal access token revoked")
	ErrPATNotFound   = errors.New("personal access token not found")
	ErrPATUserBanned = errors.New("personal access token owner disabled")
)

type CreatePATRequest struct {
	Name          string   `json:"name" binding:"required"`
	Scopes        []string `json:"scopes"`
	ExpiresInDays int      `json:"expires_in_days"` // 0 = never expires
}

type CreatePATResponse struct {
	Token model.PersonalAccessToken `json:"token"`
	Plain string                    `json:"plain_token"`
}

type PATAuthResult struct {
	UserID        uint
	Username      string
	TenantID      uint
	PlatformAdmin bool
	Scopes        []string
	TokenID       uint64
}

type PATService struct {
	db *gorm.DB
}

func NewPATServiceWithDB(db *gorm.DB) *PATService {
	return &PATService{db: db}
}

func IsPersonalAccessToken(token string) bool {
	return strings.HasPrefix(strings.TrimSpace(token), PATPrefix)
}

func hashPAT(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (s *PATService) CreateContext(ctx context.Context, tenantID, userID uint, req CreatePATRequest) (*CreatePATResponse, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("pat store unavailable")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > 100 {
		return nil, errors.New("token name is required (1-100 chars)")
	}
	if req.ExpiresInDays < 0 || req.ExpiresInDays > 3650 {
		return nil, errors.New("expires_in_days must be between 0 and 3650")
	}
	if tenantID == 0 {
		tenantID = 1
	}

	rawBytes := make([]byte, 32)
	if _, err := rand.Read(rawBytes); err != nil {
		return nil, err
	}
	plain := PATPrefix + base64.RawURLEncoding.EncodeToString(rawBytes)
	prefix := plain
	if len(prefix) > 15 {
		prefix = prefix[:15] + "..."
	}

	scopesCSV := "*"
	if len(req.Scopes) > 0 {
		clean := make([]string, 0, len(req.Scopes))
		seen := make(map[string]struct{}, len(req.Scopes))
		for _, sc := range req.Scopes {
			sc = strings.TrimSpace(sc)
			if sc == "" {
				continue
			}
			if sc == "*" {
				clean = []string{"*"}
				break
			}
			if _, dup := seen[sc]; !dup {
				seen[sc] = struct{}{}
				clean = append(clean, sc)
			}
		}
		if len(clean) > 0 {
			scopesCSV = strings.Join(clean, ",")
		}
	}

	var expiresAt *time.Time
	if req.ExpiresInDays > 0 {
		t := time.Now().Add(time.Duration(req.ExpiresInDays) * 24 * time.Hour)
		expiresAt = &t
	}

	record := model.PersonalAccessToken{
		TenantID:    tenantID,
		UserID:      userID,
		Name:        name,
		TokenPrefix: prefix,
		TokenHash:   hashPAT(plain),
		Scopes:      scopesCSV,
		ExpiresAt:   expiresAt,
	}
	if err := s.db.WithContext(ctx).Create(&record).Error; err != nil {
		return nil, err
	}
	return &CreatePATResponse{Token: record, Plain: plain}, nil
}

func (s *PATService) ListContext(ctx context.Context, tenantID, userID uint) ([]model.PersonalAccessToken, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("pat store unavailable")
	}
	if tenantID == 0 {
		tenantID = 1
	}
	var list []model.PersonalAccessToken
	err := s.db.WithContext(ctx).
		Where("tenant_id = ? AND user_id = ?", tenantID, userID).
		Order("id DESC").
		Limit(100).
		Find(&list).Error
	return list, err
}

func (s *PATService) RevokeContext(ctx context.Context, tenantID, userID uint, id uint64) error {
	if s == nil || s.db == nil {
		return errors.New("pat store unavailable")
	}
	if tenantID == 0 {
		tenantID = 1
	}
	now := time.Now()
	res := s.db.WithContext(ctx).Model(&model.PersonalAccessToken{}).
		Where("id = ? AND tenant_id = ? AND user_id = ? AND revoked_at IS NULL", id, tenantID, userID).
		Update("revoked_at", &now)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrPATNotFound
	}
	return nil
}

// AuthenticateContext validates a `gf_pat_*` token, verifies the owning user is active,
// and updates last_used_at (throttled to 60s to avoid per-request write amplification).
func (s *PATService) AuthenticateContext(ctx context.Context, rawToken, clientIP string) (*PATAuthResult, error) {
	if s == nil || s.db == nil {
		return nil, ErrPATInvalid
	}
	rawToken = strings.TrimSpace(rawToken)
	if !IsPersonalAccessToken(rawToken) {
		return nil, ErrPATInvalid
	}

	var pat model.PersonalAccessToken
	if err := s.db.WithContext(ctx).Where("token_hash = ?", hashPAT(rawToken)).First(&pat).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPATInvalid
		}
		return nil, err
	}
	if pat.RevokedAt != nil {
		return nil, ErrPATRevoked
	}
	if pat.ExpiresAt != nil && time.Now().After(*pat.ExpiresAt) {
		return nil, ErrPATExpired
	}

	var user model.User
	if err := s.db.WithContext(ctx).Select("id, username, tenant_id, status, is_platform_admin").
		Where("id = ?", pat.UserID).First(&user).Error; err != nil {
		return nil, ErrPATInvalid
	}
	if user.Status != 1 {
		return nil, ErrPATUserBanned
	}

	now := time.Now()
	if pat.LastUsedAt == nil || now.Sub(*pat.LastUsedAt) >= time.Minute {
		ip := strings.TrimSpace(clientIP)
		if len(ip) > 64 {
			ip = ip[:64]
		}
		_ = s.db.WithContext(ctx).Model(&model.PersonalAccessToken{}).
			Where("id = ?", pat.ID).
			Updates(map[string]any{"last_used_at": now, "last_used_ip": ip}).Error
	}

	var scopes []string
	for _, sc := range strings.Split(pat.Scopes, ",") {
		if sc = strings.TrimSpace(sc); sc != "" {
			scopes = append(scopes, sc)
		}
	}
	if len(scopes) == 0 {
		scopes = []string{"*"}
	}

	return &PATAuthResult{
		UserID:        user.ID,
		Username:      user.Username,
		TenantID:      jwt.NormalizeTenantID(user.TenantID),
		PlatformAdmin: user.IsPlatformAdmin,
		Scopes:        scopes,
		TokenID:       pat.ID,
	}, nil
}

// RestrictPermissionsHeader intersects a user's granted permission header with PAT scopes.
func RestrictPermissionsHeader(userPermHeader string, scopes []string) string {
	if len(scopes) == 0 {
		return userPermHeader
	}
	for _, sc := range scopes {
		if sc == "*" {
			return userPermHeader
		}
	}
	scopeSet := make(map[string]struct{}, len(scopes))
	for _, sc := range scopes {
		scopeSet[sc] = struct{}{}
	}
	if strings.TrimSpace(userPermHeader) == "*" {
		return strings.Join(scopes, ",")
	}
	var allowed []string
	for _, perm := range strings.Split(userPermHeader, ",") {
		perm = strings.TrimSpace(perm)
		if _, ok := scopeSet[perm]; ok {
			allowed = append(allowed, perm)
		}
	}
	return strings.Join(allowed, ",")
}
