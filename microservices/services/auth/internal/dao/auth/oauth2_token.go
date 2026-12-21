package auth

import (
	"context"
	"time"

	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"gorm.io/gorm"
)

// OAuth2TokenDAO persists opaque access/refresh tokens (SHA-256 hashes).
type OAuth2TokenDAO struct {
	db *gorm.DB
}

func NewOAuth2TokenDAO(db *gorm.DB) OAuth2TokenDAO {
	return OAuth2TokenDAO{db: db}
}

func (d OAuth2TokenDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return dbscope.System(d.db.WithContext(ctx))
}

func (d OAuth2TokenDAO) CreateAccessContext(ctx context.Context, token *localmodel.OAuth2AccessToken) error {
	var tid uint
	if token != nil {
		tid = token.TenantID
	}
	return scopeTenantOrSystemDB(d.db, ctx, tid).Create(token).Error
}

func (d OAuth2TokenDAO) CreateRefreshContext(ctx context.Context, token *localmodel.OAuth2RefreshToken) error {
	var tid uint
	if token != nil {
		tid = token.TenantID
	}
	return scopeTenantOrSystemDB(d.db, ctx, tid).Create(token).Error
}

// GetAccessByHashContext looks up an access token globally by hash (resource
// servers calling introspect/userinfo carry no tenant context).
func (d OAuth2TokenDAO) GetAccessByHashContext(ctx context.Context, hash string) (*localmodel.OAuth2AccessToken, error) {
	var token localmodel.OAuth2AccessToken
	err := d.dbWithContext(ctx).Where("token_hash = ?", hash).First(&token).Error
	if err != nil {
		return nil, err
	}
	return &token, nil
}

func (d OAuth2TokenDAO) GetRefreshByHashContext(ctx context.Context, hash string) (*localmodel.OAuth2RefreshToken, error) {
	var token localmodel.OAuth2RefreshToken
	err := d.dbWithContext(ctx).Where("token_hash = ?", hash).First(&token).Error
	if err != nil {
		return nil, err
	}
	return &token, nil
}

// RevokeAccessByHashContext marks a single access token revoked. Returns rows affected.
func (d OAuth2TokenDAO) RevokeAccessByHashContext(ctx context.Context, hash string) (int64, error) {
	now := time.Now()
	result := d.dbWithContext(ctx).Model(&localmodel.OAuth2AccessToken{}).
		Where("token_hash = ? AND revoked_at IS NULL", hash).
		Update("revoked_at", now)
	return result.RowsAffected, result.Error
}

func (d OAuth2TokenDAO) RevokeRefreshByHashContext(ctx context.Context, hash string) (int64, error) {
	now := time.Now()
	result := d.dbWithContext(ctx).Model(&localmodel.OAuth2RefreshToken{}).
		Where("token_hash = ? AND revoked_at IS NULL", hash).
		Update("revoked_at", now)
	return result.RowsAffected, result.Error
}

// RevokeAccessByRefreshTokenIDContext cascades: revoking a refresh token also
// revokes the access token it minted (refresh rotation / logout).
func (d OAuth2TokenDAO) RevokeAccessByRefreshTokenIDContext(ctx context.Context, refreshID uint) error {
	now := time.Now()
	return d.dbWithContext(ctx).Model(&localmodel.OAuth2AccessToken{}).
		Where("refresh_token_id = ? AND revoked_at IS NULL", refreshID).
		Update("revoked_at", now).Error
}

// RevokeAccessByIDContext revokes one access token by id, tenant-scoped (management API).
func (d OAuth2TokenDAO) RevokeAccessByIDContext(ctx context.Context, id uint) (int64, error) {
	now := time.Now()
	tid := tenantFromCtx(ctx)
	result := scopeTenantOrSystemDB(d.db, ctx, tid).Model(&localmodel.OAuth2AccessToken{}).
		Where("id = ? AND tenant_id = ? AND revoked_at IS NULL", id, tid).
		Update("revoked_at", now)
	return result.RowsAffected, result.Error
}

// RevokeAllByClientUserContext revokes every live token pair for a (client, user)
// combination. userID=nil revokes client_credentials tokens (no user).
func (d OAuth2TokenDAO) RevokeAllByClientUserContext(ctx context.Context, clientID string, userID *uint) error {
	now := time.Now()
	db := d.dbWithContext(ctx)
	access := db.Model(&localmodel.OAuth2AccessToken{}).Where("client_id = ? AND revoked_at IS NULL", clientID)
	refresh := db.Model(&localmodel.OAuth2RefreshToken{}).Where("client_id = ? AND revoked_at IS NULL", clientID)
	if userID != nil {
		access = access.Where("user_id = ?", *userID)
		refresh = refresh.Where("user_id = ?", *userID)
	}
	if err := access.Update("revoked_at", now).Error; err != nil {
		return err
	}
	return refresh.Update("revoked_at", now).Error
}

// RevokeAllByClientContext revokes every live token for a client (client disabled/deleted).
func (d OAuth2TokenDAO) RevokeAllByClientContext(ctx context.Context, clientID string) error {
	now := time.Now()
	db := d.dbWithContext(ctx)
	if err := db.Model(&localmodel.OAuth2AccessToken{}).
		Where("client_id = ? AND revoked_at IS NULL", clientID).Update("revoked_at", now).Error; err != nil {
		return err
	}
	return db.Model(&localmodel.OAuth2RefreshToken{}).
		Where("client_id = ? AND revoked_at IS NULL", clientID).Update("revoked_at", now).Error
}

// ListAccessContext returns tenant-scoped access tokens for the management view.
func (d OAuth2TokenDAO) ListAccessContext(ctx context.Context, clientID string, page, pageSize int) ([]localmodel.OAuth2AccessToken, int64, error) {
	tid := tenantFromCtx(ctx)
	query := scopeTenantOrSystemDB(d.db, ctx, tid).Model(&localmodel.OAuth2AccessToken{}).Where("tenant_id = ?", tid)
	if clientID != "" {
		query = query.Where("client_id = ?", clientID)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var tokens []localmodel.OAuth2AccessToken
	err := query.Order("id DESC").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Find(&tokens).Error
	return tokens, total, err
}

// LatestAccessCreatedByUserClientsContext returns the most recent access token creation time
// per client_id for a user (used as last_used_at in user authorized-apps listing).
func (d OAuth2TokenDAO) LatestAccessCreatedByUserClientsContext(ctx context.Context, userID uint, clientIDs []string) (map[string]time.Time, error) {
	out := make(map[string]time.Time, len(clientIDs))
	if len(clientIDs) == 0 || userID == 0 {
		return out, nil
	}
	sqlRows, err := d.dbWithContext(ctx).
		Model(&localmodel.OAuth2AccessToken{}).
		Select("client_id, MAX(created_at) AS last_used").
		Where("user_id = ? AND client_id IN ?", userID, clientIDs).
		Group("client_id").
		Limit(100).
		Rows()
	if err != nil {
		return nil, err
	}
	defer sqlRows.Close()
	for sqlRows.Next() {
		var clientID string
		var lastUsed any
		if scanErr := sqlRows.Scan(&clientID, &lastUsed); scanErr != nil {
			continue
		}
		if ts, ok := parseDBTimestamp(lastUsed); ok && !ts.IsZero() {
			out[clientID] = ts
		}
	}
	return out, sqlRows.Err()
}

func parseDBTimestamp(v any) (time.Time, bool) {
	switch tv := v.(type) {
	case time.Time:
		return tv, true
	case *time.Time:
		if tv != nil {
			return *tv, true
		}
	case []byte:
		return parseDBTimestampString(string(tv))
	case string:
		return parseDBTimestampString(tv)
	}
	return time.Time{}, false
}

func parseDBTimestampString(s string) (time.Time, bool) {
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999+00:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02 15:04:05",
	} {
		if ts, err := time.Parse(layout, s); err == nil {
			return ts, true
		}
	}
	return time.Time{}, false
}
