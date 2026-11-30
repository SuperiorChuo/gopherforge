package auth

import (
	"context"

	sharedDAO "github.com/go-admin-kit/services/ai/internal/dao"
	"github.com/go-admin-kit/services/shared/pkg/authdao"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"gorm.io/gorm"
)

// UserDAO keeps auth-specific user queries while reusing shared user persistence methods.
type UserDAO struct {
	sharedDAO.UserDAO
	authdao.AuthUserOps[model.User]
	db *gorm.DB
}

func NewUserDAO(db *gorm.DB) *UserDAO {
	return &UserDAO{
		UserDAO:     *sharedDAO.NewUserDAO(db),
		AuthUserOps: *authdao.NewAuthUserOps[model.User](db),
		db:          db,
	}
}

func (d *UserDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return d.db.WithContext(ctx)
}

func (d *UserDAO) ListUnusedTOTPRecoveryCodesContext(ctx context.Context, userID uint) ([]model.TOTPRecoveryCode, error) {
	return fullread.All[model.TOTPRecoveryCode](d.dbWithContext(ctx).
		Where("user_id = ? AND used_at IS NULL", userID).
		Order("id ASC"))
}
