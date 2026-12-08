package ai

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/glebarez/sqlite"
	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type stubEmbedProvider struct {
	vec [][]float32
	err error
}

func (s *stubEmbedProvider) Chat(context.Context, []aiclient.ChatMessage, func(aiclient.ChatDelta) error) error {
	return nil
}
func (s *stubEmbedProvider) Embed(context.Context, []string) ([][]float32, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.vec, nil
}
func (s *stubEmbedProvider) GenerateImage(context.Context, string, aiclient.ImageOptions) (aiclient.ImageResult, error) {
	return aiclient.ImageResult{}, nil
}
func (s *stubEmbedProvider) Name() string { return "stub" }

func setupKnowledgeHybridSQLiteDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:kb-hybrid-svc-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&localmodel.AIDocument{}, &localmodel.AIDocumentChunk{}); err != nil {
		t.Fatalf("migrate kb models: %v", err)
	}
	ctx := tenant.WithContext(context.Background(), 5)
	for _, seed := range []struct {
		title   string
		content string
	}{
		{"年假与病假规定", "正式员工每年享有 15 天带薪年假，病假需上传三甲医院证明。"},
		{"财务退款规范", "提交退款申请后 3 个工作日内原路退回，需附订单编号。"},
	} {
		doc := localmodel.AIDocument{TenantID: 5, Title: seed.title, Content: seed.content, ChunkCount: 1}
		if err := db.WithContext(ctx).Create(&doc).Error; err != nil {
			t.Fatalf("seed doc: %v", err)
		}
		chunk := localmodel.AIDocumentChunk{DocumentID: doc.ID, ChunkIndex: 0, Content: seed.content}
		if err := db.WithContext(ctx).Create(&chunk).Error; err != nil {
			t.Fatalf("seed chunk: %v", err)
		}
	}
	return db
}

func TestKnowledgeServiceSearchHybridDegradesGracefullyWhenEmbedUnavailable(t *testing.T) {
	db := setupKnowledgeHybridSQLiteDB(t)
	ctx := tenant.WithContext(context.Background(), 5)

	svc := NewKnowledgeServiceWithDB(db, aiclient.Providers{
		Embed: &stubEmbedProvider{err: aiclient.ErrAnthropicEmbeddingsUnsupported},
	})

	res, err := svc.SearchWithOptions(ctx, HybridSearchRequest{
		Query: "退款申请流程",
		TopK:  5,
		Mode:  aidao.SearchModeHybrid,
	})
	if err != nil {
		t.Fatalf("SearchWithOptions(hybrid) degraded unexpectedly failed: %v", err)
	}
	if !res.Degraded || res.DegradedReason != "embed_unsupported" || res.EffectiveMode != aidao.SearchModeKeyword {
		t.Fatalf("unexpected degrade metadata: %+v", res)
	}
	if len(res.Matches) != 1 || res.Matches[0].Title != "财务退款规范" {
		t.Fatalf("unexpected fallback matches: %+v", res.Matches)
	}
	if len(res.Citations) != 1 || res.Citations[0].Citation == "" || res.Citations[0].Snippet == "" {
		t.Fatalf("missing structured citations: %+v", res.Citations)
	}

	// Search wrapper inherits graceful degradation cleanly.
	matches, err := svc.Search(ctx, "退款申请", 5)
	if err != nil || len(matches) != 1 {
		t.Fatalf("Search() = (%+v, %v), want 1 keyword fallback match", matches, err)
	}

	// Explicit vector mode fails strictly when embeddings are unsupported.
	if _, err := svc.SearchWithOptions(ctx, HybridSearchRequest{
		Query: "退款申请",
		Mode:  aidao.SearchModeVector,
	}); !errors.Is(err, aiclient.ErrAnthropicEmbeddingsUnsupported) {
		t.Fatalf("explicit vector mode error = %v, want ErrAnthropicEmbeddingsUnsupported", err)
	}

	// Invalid mode returns ErrInvalidSearchMode.
	if _, err := svc.SearchWithOptions(ctx, HybridSearchRequest{
		Query: "退款",
		Mode:  "unknown_mode",
	}); !errors.Is(err, ErrInvalidSearchMode) {
		t.Fatalf("invalid mode error = %v, want ErrInvalidSearchMode", err)
	}
}

func TestKnowledgeServiceSearchWithOptionsPostgresHybridRRFFusion(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	if err != nil {
		t.Fatalf("gorm.Open postgres: %v", err)
	}

	kwRows := sqlmock.NewRows([]string{"chunk_id", "document_id", "title", "chunk_index", "content", "score"}).
		AddRow(12, 2, "OAuth2 登录排障", 0, "检查回调域名和 ERR_TIMEOUT 网关日志。", 0.6).
		AddRow(13, 3, "网关超时配置", 1, "默认超时 30 秒，可配置 ERR_TIMEOUT 重试。", 0.4)
	mock.ExpectQuery(`c\.tsv @@ plainto_tsquery\('simple', \$1\)`).WillReturnRows(kwRows)

	vecRows := sqlmock.NewRows([]string{"document_id", "title", "chunk_index", "content", "score"}).
		AddRow(1, "认证概念总览", 0, "介绍系统统一鉴权方案。", 0.88).
		AddRow(3, "网关超时配置", 1, "默认超时 30 秒，可配置 ERR_TIMEOUT 重试。", 0.79)
	mock.ExpectQuery(`ORDER BY c\.embedding <=> \$1::vector`).WillReturnRows(vecRows)

	svc := NewKnowledgeServiceWithDB(db, aiclient.Providers{
		Embed: &stubEmbedProvider{vec: [][]float32{{0.1, 0.9}}},
	})
	ctx := tenant.WithContext(context.Background(), 2)
	res, err := svc.SearchWithOptions(ctx, HybridSearchRequest{
		Query: "ERR_TIMEOUT 配置",
		TopK:  3,
		Mode:  aidao.SearchModeHybrid,
	})
	if err != nil {
		t.Fatalf("SearchWithOptions(postgres hybrid) error = %v", err)
	}
	if res.Degraded || res.EffectiveMode != aidao.SearchModeHybrid {
		t.Fatalf("unexpected hybrid state: %+v", res)
	}
	if len(res.Matches) != 3 || res.Matches[0].DocumentID != 3 || res.Matches[0].MatchType != aidao.MatchTypeHybrid {
		t.Fatalf("expected dual-channel doc#3 ranked first via RRF: %+v", res.Matches)
	}
	if len(res.Citations) != 3 || res.Citations[0].MatchType != aidao.MatchTypeHybrid {
		t.Fatalf("expected citations matching fused matches: %+v", res.Citations)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sqlmock expectations: %v", err)
	}
}
