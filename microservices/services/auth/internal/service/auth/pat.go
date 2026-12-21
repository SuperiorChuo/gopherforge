package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/cache"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

const (
	PATPrefix             = "gf_pat_"
	patTouchMinInterval   = time.Minute
	patTouchQueueCapacity = 256
	patTouchWriteTimeout  = 3 * time.Second
)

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

type patTouchEvent struct {
	tokenID uint64
	ip      string
	at      time.Time
}

type PATService struct {
	db           *gorm.DB
	cache        *cache.CacheService
	syncLastUsed bool

	touchMu      sync.Mutex
	lastTouch    map[uint64]time.Time
	touchSem     chan struct{}
}

func NewPATServiceWithDB(db *gorm.DB) *PATService {
	return NewPATServiceWithDeps(db, nil)
}

// NewPATServiceWithDeps builds a PATService with optional Redis-backed cache invalidation.
func NewPATServiceWithDeps(db *gorm.DB, redisClient cache.RedisClient) *PATService {
	var cs *cache.CacheService
	if redisClient != nil {
		cs = cache.NewCacheServiceWithClient(redisClient)
	} else {
		cs = cache.NewCacheService()
	}
	return &PATService{
		db:        db,
		cache:     cs,
		lastTouch: make(map[uint64]time.Time, 64),
		touchSem:  make(chan struct{}, 8),
	}
}

// WithSyncLastUsed toggles synchronous last_used_at updates (useful in deterministic tests).
func (s *PATService) WithSyncLastUsed(syncMode bool) *PATService {
	if s != nil {
		s.syncLastUsed = syncMode
	}
	return s
}

func IsPersonalAccessToken(token string) bool {
	return strings.HasPrefix(strings.TrimSpace(token), PATPrefix)
}

func hashPAT(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// NormalizePATScopes trims, splits comma-separated entries, deduplicates, and
// collapses wildcard or empty/blank-only scope lists to []string{"*"}.
func NormalizePATScopes(scopes []string) []string {
	clean := make([]string, 0, len(scopes))
	seen := make(map[string]struct{}, len(scopes))
	for _, raw := range scopes {
		for _, part := range strings.Split(raw, ",") {
			sc := strings.TrimSpace(part)
			if sc == "" {
				continue
			}
			if sc == "*" || sc == "*:*" || sc == "*:*:*" {
				return []string{"*"}
			}
			if _, dup := seen[sc]; !dup {
				seen[sc] = struct{}{}
				clean = append(clean, sc)
			}
		}
	}
	if len(clean) == 0 {
		return []string{"*"}
	}
	return clean
}

// HasWildcardPATScope reports whether scopes explicitly grants wildcard access.
// Returns false for empty slices (fail-closed).
func HasWildcardPATScope(scopes []string) bool {
	if len(scopes) == 0 {
		return false
	}
	for _, raw := range scopes {
		for _, part := range strings.Split(raw, ",") {
			sc := strings.TrimSpace(part)
			if sc == "*" || sc == "*:*" || sc == "*:*:*" {
				return true
			}
		}
	}
	return false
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

	scopesCSV := strings.Join(NormalizePATScopes(req.Scopes), ",")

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
	if err := s.db.WithContext(tenant.WithContext(ctx, tenantID)).Create(&record).Error; err != nil {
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
	tctx := tenant.WithContext(ctx, tenantID)
	var list []model.PersonalAccessToken
	err := s.db.WithContext(tctx).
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
	tctx := tenant.WithContext(ctx, tenantID)
	var pat model.PersonalAccessToken
	if err := s.db.WithContext(tctx).
		Select("id, token_hash").
		Where("id = ? AND tenant_id = ? AND user_id = ? AND revoked_at IS NULL", id, tenantID, userID).
		First(&pat).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrPATNotFound
		}
		return err
	}
	now := time.Now()
	res := s.db.WithContext(tctx).Model(&model.PersonalAccessToken{}).
		Where("id = ? AND tenant_id = ? AND user_id = ? AND revoked_at IS NULL", id, tenantID, userID).
		Update("revoked_at", &now)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrPATNotFound
	}
	if s.cache != nil {
		s.cache.InvalidatePATContext(ctx, pat.TokenHash)
	} else {
		cache.EvictPATAuthL1(pat.TokenHash)
	}
	return nil
}

// AuthenticateContext validates a `gf_pat_*` token (using L1 auth cache on the hot
// path when enabled), verifies the owning user is active, and asynchronously
// updates last_used_at (throttled to 60s to avoid blocking or write amplification).
func (s *PATService) AuthenticateContext(ctx context.Context, rawToken, clientIP string) (*PATAuthResult, error) {
	if s == nil || s.db == nil {
		return nil, ErrPATInvalid
	}
	rawToken = strings.TrimSpace(rawToken)
	if !IsPersonalAccessToken(rawToken) {
		return nil, ErrPATInvalid
	}

	tokenHash := hashPAT(rawToken)
	if s.cache != nil {
		if cached, ok := s.cache.GetPATAuthContext(ctx, tokenHash); ok {
			s.scheduleTouchLastUsed(cached.TokenID, clientIP, time.Now())
			return &PATAuthResult{
				UserID:        cached.UserID,
				Username:      cached.Username,
				TenantID:      cached.TenantID,
				PlatformAdmin: cached.PlatformAdmin,
				Scopes:        cached.Scopes,
				TokenID:       cached.TokenID,
			}, nil
		}
	} else if cached, ok := cache.GetPATAuthL1(tokenHash); ok {
		s.scheduleTouchLastUsed(cached.TokenID, clientIP, time.Now())
		return &PATAuthResult{
			UserID:        cached.UserID,
			Username:      cached.Username,
			TenantID:      cached.TenantID,
			PlatformAdmin: cached.PlatformAdmin,
			Scopes:        cached.Scopes,
			TokenID:       cached.TokenID,
		}, nil
	}

	var pat model.PersonalAccessToken
	if err := dbscope.System(s.db.WithContext(ctx)).Where("token_hash = ?", tokenHash).First(&pat).Error; err != nil {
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
	if err := dbscope.System(s.db.WithContext(ctx)).Select("id, username, tenant_id, status, is_platform_admin").
		Where("id = ?", pat.UserID).First(&user).Error; err != nil {
		return nil, ErrPATInvalid
	}
	if user.Status != 1 {
		return nil, ErrPATUserBanned
	}

	now := time.Now()
	if pat.LastUsedAt == nil || now.Sub(*pat.LastUsedAt) >= patTouchMinInterval {
		s.scheduleTouchLastUsed(pat.ID, clientIP, now)
	}

	scopes := NormalizePATScopes([]string{pat.Scopes})

	res := &PATAuthResult{
		UserID:        user.ID,
		Username:      user.Username,
		TenantID:      jwt.NormalizeTenantID(user.TenantID),
		PlatformAdmin: user.IsPlatformAdmin,
		Scopes:        scopes,
		TokenID:       pat.ID,
	}

	var tokenExpiry int64
	if pat.ExpiresAt != nil {
		tokenExpiry = pat.ExpiresAt.UnixNano()
	}
	entry := cache.PATAuthL1Entry{
		UserID:        res.UserID,
		Username:      res.Username,
		TenantID:      res.TenantID,
		PlatformAdmin: res.PlatformAdmin,
		Scopes:        res.Scopes,
		TokenID:       res.TokenID,
		TokenExpiry:   tokenExpiry,
	}
	if s.cache != nil {
		_ = s.cache.SetPATAuthContext(ctx, tokenHash, entry)
	} else {
		cache.SetPATAuthL1(tokenHash, entry)
	}

	return res, nil
}

func (s *PATService) scheduleTouchLastUsed(tokenID uint64, clientIP string, now time.Time) {
	if s == nil || s.db == nil || tokenID == 0 {
		return
	}
	ip := strings.TrimSpace(clientIP)
	if len(ip) > 64 {
		ip = ip[:64]
	}

	s.touchMu.Lock()
	if s.lastTouch == nil {
		s.lastTouch = make(map[uint64]time.Time, 64)
	}
	if prev, ok := s.lastTouch[tokenID]; ok && now.Sub(prev) < patTouchMinInterval {
		s.touchMu.Unlock()
		return
	}
	if len(s.lastTouch) >= patTouchQueueCapacity {
		for k, v := range s.lastTouch {
			if now.Sub(v) >= patTouchMinInterval {
				delete(s.lastTouch, k)
			}
		}
		if len(s.lastTouch) >= patTouchQueueCapacity {
			clear(s.lastTouch)
		}
	}
	s.lastTouch[tokenID] = now
	s.touchMu.Unlock()

	evt := patTouchEvent{tokenID: tokenID, ip: ip, at: now}
	if s.syncLastUsed {
		s.persistTouch(evt)
		return
	}
	// Non-blocking bounded async update: drop if workers are saturated rather than stalling auth.
	select {
	case s.touchSem <- struct{}{}:
		go func() {
			defer func() { <-s.touchSem }()
			s.persistTouch(evt)
		}()
	default:
	}
}

func (s *PATService) persistTouch(evt patTouchEvent) {
	ctx, cancel := context.WithTimeout(context.Background(), patTouchWriteTimeout)
	defer cancel()
	_ = dbscope.Worker(s.db.WithContext(ctx)).Model(&model.PersonalAccessToken{}).
		Where("id = ?", evt.tokenID).
		Updates(map[string]any{"last_used_at": evt.at, "last_used_ip": evt.ip}).Error
}

// RestrictPermissionsHeader intersects a user's granted permission header with PAT scopes.
func RestrictPermissionsHeader(userPermHeader string, scopes []string) string {
	normalized := NormalizePATScopes(scopes)
	if HasWildcardPATScope(normalized) {
		return userPermHeader
	}
	scopeSet := make(map[string]struct{}, len(normalized))
	for _, sc := range normalized {
		scopeSet[sc] = struct{}{}
	}
	trimmedUserPerm := strings.TrimSpace(userPermHeader)
	if trimmedUserPerm == "*" || trimmedUserPerm == "*:*:*" {
		return strings.Join(normalized, ",")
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
