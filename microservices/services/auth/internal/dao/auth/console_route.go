package auth

import (
	"context"
	"errors"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"gorm.io/gorm"
)

var ErrConsoleRouteDatabaseNotInitialized = errors.New("database is not initialized")

type ConsoleRouteDAO struct {
	db *gorm.DB
}

func NewConsoleRouteDAO(db *gorm.DB) ConsoleRouteDAO {
	return ConsoleRouteDAO{db: db}
}

func (d ConsoleRouteDAO) Ready() bool {
	return d.db != nil
}

func (d ConsoleRouteDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return dbscope.System(d.db.WithContext(ctx))
}

func (d ConsoleRouteDAO) TransactionContext(ctx context.Context, fn func(ConsoleRouteDAO) error) error {
	if d.db == nil {
		return ErrConsoleRouteDatabaseNotInitialized
	}
	return d.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(ConsoleRouteDAO{db: tx})
	})
}

func (d ConsoleRouteDAO) ListAllContext(ctx context.Context) ([]model.ConsoleRoute, error) {
	var rows []model.ConsoleRoute
	//nolint:unbounded-find // platform console route catalog (dozens of static routes)
	err := d.dbWithContext(ctx).Order("sort_order ASC").Order("route_key ASC").Find(&rows).Error
	return rows, err
}

func (d ConsoleRouteDAO) ListEnabledContext(ctx context.Context) ([]model.ConsoleRoute, error) {
	var rows []model.ConsoleRoute
	//nolint:unbounded-find // platform console route catalog (dozens of static routes)
	err := d.dbWithContext(ctx).Where("enabled = ?", true).Order("sort_order ASC").Order("route_key ASC").Find(&rows).Error
	return rows, err
}

func (d ConsoleRouteDAO) ListPermissionRowsContext(ctx context.Context) ([]model.ConsoleRoute, error) {
	var rows []model.ConsoleRoute
	//nolint:unbounded-find // platform console route catalog (dozens of static routes)
	err := d.dbWithContext(ctx).Select("permissions_json").Find(&rows).Error
	return rows, err
}

func (d ConsoleRouteDAO) GetByRouteKeyContext(ctx context.Context, routeKey string) (*model.ConsoleRoute, error) {
	var route model.ConsoleRoute
	err := d.dbWithContext(ctx).Where("route_key = ?", routeKey).First(&route).Error
	return &route, err
}

func (d ConsoleRouteDAO) CreateContext(ctx context.Context, route *model.ConsoleRoute) error {
	return d.dbWithContext(ctx).Create(route).Error
}

func (d ConsoleRouteDAO) SaveContext(ctx context.Context, route *model.ConsoleRoute) error {
	return d.dbWithContext(ctx).Save(route).Error
}

func (d ConsoleRouteDAO) DeleteContext(ctx context.Context, route *model.ConsoleRoute) error {
	return d.dbWithContext(ctx).Delete(route).Error
}

func (d ConsoleRouteDAO) CountByRouteKeyContext(ctx context.Context, routeKey string) (int64, error) {
	var count int64
	err := d.dbWithContext(ctx).Model(&model.ConsoleRoute{}).Where("route_key = ?", routeKey).Count(&count).Error
	return count, err
}

func (d ConsoleRouteDAO) FindRouteKeyByPathContext(ctx context.Context, path string) (string, error) {
	return d.findRouteKeyContext(ctx, "path = ?", path)
}

func (d ConsoleRouteDAO) FindRouteKeyByNameContext(ctx context.Context, name string) (string, error) {
	return d.findRouteKeyContext(ctx, "name = ?", name)
}

func (d ConsoleRouteDAO) findRouteKeyContext(ctx context.Context, query string, arg any) (string, error) {
	var routeKey string
	err := d.dbWithContext(ctx).Model(&model.ConsoleRoute{}).Select("route_key").Where(query, arg).Limit(1).Scan(&routeKey).Error
	return routeKey, err
}
