package ai

import (
	"context"

	"gorm.io/gorm"

	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// CollectionDAO persists tenant-scoped knowledge-base collections (datasets).
type CollectionDAO struct {
	db *gorm.DB
}

// NewCollectionDAO builds a CollectionDAO backed by an injected handle.
func NewCollectionDAO(db *gorm.DB) *CollectionDAO {
	return &CollectionDAO{db: db}
}

func (d *CollectionDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return d.db.WithContext(ctx)
}

// CreateContext inserts a new collection row.
func (d *CollectionDAO) CreateContext(ctx context.Context, col *localmodel.AIKBCollection) error {
	return d.dbWithContext(ctx).Create(col).Error
}

// GetContext loads one collection within the tenant.
func (d *CollectionDAO) GetContext(ctx context.Context, id uint) (*localmodel.AIKBCollection, error) {
	var col localmodel.AIKBCollection
	err := d.dbWithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenant.FromContextOrDefault(ctx)).
		First(&col).Error
	if err != nil {
		return nil, err
	}
	return &col, nil
}

type collectionDocCount struct {
	CollectionID uint  `gorm:"column:collection_id"`
	Total        int64 `gorm:"column:total"`
}

// ListContext lists collections for the current tenant with document counts.
func (d *CollectionDAO) ListContext(ctx context.Context) ([]localmodel.AIKBCollection, error) {
	tenantID := tenant.FromContextOrDefault(ctx)
	var collections []localmodel.AIKBCollection
	if err := d.dbWithContext(ctx).
		Where("tenant_id = ?", tenantID).
		Order("id DESC").
		Limit(500).
		Find(&collections).Error; err != nil {
		return nil, err
	}
	if len(collections) == 0 {
		return collections, nil
	}

	var counts []collectionDocCount
	if err := d.dbWithContext(ctx).
		Model(&localmodel.AIDocument{}).
		Select("collection_id, COUNT(*) AS total").
		Where("tenant_id = ? AND collection_id IS NOT NULL", tenantID).
		Group("collection_id").
		Limit(500).
		Find(&counts).Error; err == nil {
		countMap := make(map[uint]int64, len(counts))
		for _, row := range counts {
			countMap[row.CollectionID] = row.Total
		}
		for i := range collections {
			collections[i].DocumentCount = countMap[collections[i].ID]
		}
	}
	return collections, nil
}

// UpdateContext updates editable collection metadata.
func (d *CollectionDAO) UpdateContext(ctx context.Context, col *localmodel.AIKBCollection) error {
	res := d.dbWithContext(ctx).
		Model(&localmodel.AIKBCollection{}).
		Where("id = ? AND tenant_id = ?", col.ID, tenant.FromContextOrDefault(ctx)).
		Updates(map[string]any{
			"name":           col.Name,
			"description":    col.Description,
			"chunk_size":     col.ChunkSize,
			"chunk_overlap":  col.ChunkOverlap,
			"rerank_enabled": col.RerankEnabled,
			"updated_at":     col.UpdatedAt,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// DeleteContext detaches documents belonging to the collection and deletes it.
func (d *CollectionDAO) DeleteContext(ctx context.Context, id uint) error {
	tenantID := tenant.FromContextOrDefault(ctx)
	return d.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&localmodel.AIDocument{}).
			Where("tenant_id = ? AND collection_id = ?", tenantID, id).
			Update("collection_id", nil).Error; err != nil {
			return err
		}
		res := tx.Where("id = ? AND tenant_id = ?", id, tenantID).Delete(&localmodel.AIKBCollection{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}
