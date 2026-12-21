package authdao

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"gorm.io/gorm"
)

type ConsoleSessionDAO struct {
	db *gorm.DB
}

func NewConsoleSessionDAO(db *gorm.DB) ConsoleSessionDAO {
	return ConsoleSessionDAO{db: db}
}

func (d ConsoleSessionDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return dbscope.System(d.db.WithContext(ctx))
}

func (d ConsoleSessionDAO) Ready() bool {
	return d.db != nil
}

func (d ConsoleSessionDAO) CreateContext(ctx context.Context, record *model.ConsoleSession) error {
	return d.dbWithContext(ctx).Create(record).Error
}

func (d ConsoleSessionDAO) GetBySessionIDContext(ctx context.Context, sessionID string) (*model.ConsoleSession, error) {
	var record model.ConsoleSession
	err := d.dbWithContext(ctx).First(&record, "session_id = ?", sessionID).Error
	return &record, err
}

// TouchContext refreshes last_seen_at, but only when the stored value is already
// older than staleAfter. last_seen_at is a liveness hint, not an audit record, so
// writing it on every authenticated request bought second-resolution freshness at
// the cost of a row lock, a WAL record and an index write per request. The
// WHERE clause does the throttling server-side, so concurrent requests on the
// same session collapse into at most one write per window without a read first.
func (d ConsoleSessionDAO) TouchContext(ctx context.Context, sessionID string, seenAt time.Time, staleAfter time.Duration) error {
	query := d.dbWithContext(ctx).Model(&model.ConsoleSession{}).
		Where("session_id = ?", sessionID)
	if staleAfter > 0 {
		query = query.Where("last_seen_at IS NULL OR last_seen_at <= ?", seenAt.Add(-staleAfter))
	}
	return query.Update("last_seen_at", seenAt).Error
}

func (d ConsoleSessionDAO) RevokeContext(ctx context.Context, record *model.ConsoleSession, revokedAt time.Time) error {
	return d.dbWithContext(ctx).Model(record).Update("revoked_at", revokedAt).Error
}

// RevokeAllByUserIDContext revokes all active console sessions belonging to
// userID (optionally keeping exceptSessionID alive) and returns the revoked
// session IDs so callers can evict them from the validation cache.
func (d ConsoleSessionDAO) RevokeAllByUserIDContext(ctx context.Context, userID uint, exceptSessionID string, revokedAt time.Time) ([]string, error) {
	if !d.Ready() || userID == 0 {
		return nil, nil
	}
	// console_sessions indexes sessions by username (no user_id column).
	var user model.User
	if err := d.dbWithContext(ctx).Select("username").Where("id = ?", userID).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	username := strings.TrimSpace(user.Username)
	if username == "" {
		return nil, nil
	}
	query := d.dbWithContext(ctx).Model(&model.ConsoleSession{}).
		Where("username = ? AND revoked_at IS NULL", username)
	if exceptSessionID != "" {
		query = query.Where("session_id <> ?", exceptSessionID)
	}
	var sessionIDs []string
	if err := query.Pluck("session_id", &sessionIDs).Error; err != nil {
		return nil, err
	}
	if len(sessionIDs) == 0 {
		return nil, nil
	}
	if err := d.dbWithContext(ctx).Model(&model.ConsoleSession{}).
		Where("session_id IN ?", sessionIDs).
		Update("revoked_at", revokedAt).Error; err != nil {
		return nil, err
	}
	return sessionIDs, nil
}
