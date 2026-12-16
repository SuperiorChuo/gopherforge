package ai

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/glebarez/sqlite"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func openHybridTestSQLiteDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&localmodel.AIDocument{}, &localmodel.AIDocumentChunk{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	return db
}

func TestExtractSearchTermsMixedCJKAndASCII(t *testing.T) {
	terms := ExtractSearchTerms("请问 OAuth2 回调 ERR_TIMEOUT 退款流程是什么？")
	for _, want := range []string{"oauth2", "err_timeout", "退款流程", "退款", "流程"} {
		if !slices.Contains(terms, want) {
			t.Fatalf("ExtractSearchTerms() = %v, missing %q", terms, want)
		}
	}
	if slices.Contains(terms, "什么") || slices.Contains(terms, "请问") {
		t.Fatalf("ExtractSearchTerms() leaked stopword: %v", terms)
	}
}

func TestFuseHybridMatchesRRFRankingAndMetadata(t *testing.T) {
	vec := []ChunkMatch{
		{DocumentID: 1, Title: "通用常见问题", ChunkIndex: 0, Content: "这里介绍一般账户设置问题。", Score: 0.91},
		{DocumentID: 2, Title: "财务报销规范", ChunkIndex: 1, Content: "加班打车费用与差旅退款审批流程说明。", Score: 0.78},
	}
	kw := []ChunkMatch{
		{ChunkID: 22, DocumentID: 2, Title: "财务报销规范", ChunkIndex: 1, Content: "加班打车费用与差旅退款审批流程说明。", Score: 0.85, KeywordScore: 0.85, MatchedTerms: []string{"退款", "流程"}},
		{ChunkID: 33, DocumentID: 3, Title: "退款指南", ChunkIndex: 0, Content: "7 天内无理由退款申请流程入口。", Score: 0.72, KeywordScore: 0.72, MatchedTerms: []string{"退款", "流程"}},
	}

	fused := FuseHybridMatches(vec, kw, "退款流程", []string{"退款流程", "退款", "流程"}, 5)
	if len(fused) != 3 {
		t.Fatalf("len(fused) = %d, want 3 (deduplicated)", len(fused))
	}
	// Hit appearing in both vector rank #2 and keyword rank #1 must outrank single-channel #1s.
	top := fused[0]
	if top.DocumentID != 2 || top.ChunkIndex != 1 {
		t.Fatalf("top hit = doc#%d chunk#%d, want doc#2 chunk#1", top.DocumentID, top.ChunkIndex)
	}
	if top.MatchType != MatchTypeHybrid || top.VectorScore != 0.78 || top.KeywordScore != 0.85 {
		t.Fatalf("unexpected hybrid scores/type: %+v", top)
	}
	if top.Score <= 0.8 || top.Score > 1.0 {
		t.Fatalf("normalized hybrid score out of expected range: %v", top.Score)
	}
	if top.Citation != "[Doc#2 · 财务报销规范 · #1]" || !strings.Contains(top.Snippet, "退款") {
		t.Fatalf("missing citation/snippet: %+v", top)
	}
}

func TestKeywordSearchChunksContextSQLiteTenantIsolationAndWildcardEscape(t *testing.T) {
	db := openHybridTestSQLiteDB(t)
	ctxT7 := tenant.WithContext(context.Background(), 7)
	ctxT9 := tenant.WithContext(context.Background(), 9)

	docs := []struct {
		tenantID uint
		title    string
		content  string
	}{
		{7, "员工售后服务规范", "客户申请退款需要在订单详情页点击退款申请按钮。"},
		{7, "SLA 折扣规则", "VIP 客户享受 100% 运费减免。"},
		{7, "普通日志规则", "记录 1000 条日志后再归档。"},
		{9, "隔离文档退款说明", "租户 9 的专属退款流程不得泄露给租户 7。"},
	}
	for _, item := range docs {
		doc := localmodel.AIDocument{TenantID: item.tenantID, Title: item.title, Content: item.content, ChunkCount: 1}
		if err := db.Create(&doc).Error; err != nil {
			t.Fatalf("insert doc: %v", err)
		}
		chunk := localmodel.AIDocumentChunk{DocumentID: doc.ID, ChunkIndex: 0, Content: item.content}
		if err := db.Create(&chunk).Error; err != nil {
			t.Fatalf("insert chunk: %v", err)
		}
	}

	dao := NewDocumentDAO(db)
	hits, err := dao.KeywordSearchChunksContext(ctxT7, "如何申请退款流程", 5)
	if err != nil {
		t.Fatalf("KeywordSearchChunksContext() error = %v", err)
	}
	if len(hits) != 1 || hits[0].Title != "员工售后服务规范" {
		t.Fatalf("unexpected hits for tenant 7: %+v", hits)
	}
	if hits[0].MatchType != MatchTypeKeyword || hits[0].Citation == "" || hits[0].Snippet == "" {
		t.Fatalf("expected enriched keyword citation metadata: %+v", hits[0])
	}

	// Verify tenant 9 only sees tenant 9 docs.
	hitsT9, err := dao.KeywordSearchChunksContext(ctxT9, "退款", 5)
	if err != nil {
		t.Fatalf("KeywordSearchChunksContext(t9) error = %v", err)
	}
	if len(hitsT9) != 1 || !strings.Contains(hitsT9[0].Title, "隔离文档") {
		t.Fatalf("tenant 9 isolation failed: %+v", hitsT9)
	}

	// Verify literal % escaping does not treat "100%" as "100" + wildcard matching "1000".
	pctHits, err := dao.KeywordSearchChunksContext(ctxT7, "减免 100%?", 5)
	if err != nil {
		t.Fatalf("KeywordSearchChunksContext(wildcard) error = %v", err)
	}
	for _, h := range pctHits {
		if h.Title == "普通日志规则" {
			t.Fatalf("wildcard leaked unescaped LIKE match: %+v", pctHits)
		}
	}
}

func TestKeywordSearchChunksContextPostgresSQLUsesTSVectorAndTenantFilter(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	if err != nil {
		t.Fatalf("gorm.Open postgres: %v", err)
	}

	rows := sqlmock.NewRows([]string{"chunk_id", "document_id", "title", "chunk_index", "content", "score"}).
		AddRow(10, 5, "Agent Runbook", 2, "handle ERR_TIMEOUT by retrying with backoff", 0.5)
	mock.ExpectQuery(`WHERE d\.tenant_id = \$2 AND \(c\.tsv @@ plainto_tsquery\('simple', \$1\)\)`).
		WithArgs("err_timeout", uint(3), 20).
		WillReturnRows(rows)

	ctx := tenant.WithContext(context.Background(), 3)
	matches, err := NewDocumentDAO(db).KeywordSearchChunksContext(ctx, "ERR_TIMEOUT", 4)
	if err != nil {
		t.Fatalf("KeywordSearchChunksContext postgres error = %v", err)
	}
	if len(matches) != 1 || matches[0].DocumentID != 5 || matches[0].MatchType != MatchTypeKeyword {
		t.Fatalf("unexpected postgres matches: %+v", matches)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sqlmock expectations: %v", err)
	}
}

func TestKeywordSearchChunksContextPostgresPrimaryFTSUsesStoredTSVWithoutILIKE(t *testing.T) {
	var capturedSQL []string
	matcher := sqlmock.QueryMatcherFunc(func(expectedSQL, actualSQL string) error {
		capturedSQL = append(capturedSQL, actualSQL)
		return nil
	})
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(matcher))
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	if err != nil {
		t.Fatalf("gorm.Open postgres: %v", err)
	}

	colID := uint(12)
	rows := sqlmock.NewRows([]string{"chunk_id", "document_id", "title", "chunk_index", "content", "score"}).
		AddRow(10, 5, "Agent Runbook", 2, "handle ERR_TIMEOUT by retrying with backoff", 0.5)
	mock.ExpectQuery("primary fts").
		WithArgs("err_timeout", uint(3), colID, 20).
		WillReturnRows(rows)

	ctx := tenant.WithContext(context.Background(), 3)
	matches, err := NewDocumentDAO(db).KeywordSearchChunksFilteredContext(ctx, "ERR_TIMEOUT", 4, &colID)
	if err != nil {
		t.Fatalf("KeywordSearchChunksFilteredContext postgres error = %v", err)
	}
	if len(matches) != 1 || matches[0].DocumentID != 5 {
		t.Fatalf("unexpected postgres matches: %+v", matches)
	}
	if len(capturedSQL) != 1 {
		t.Fatalf("expected exactly 1 primary FTS query when hits found, got %d: %v", len(capturedSQL), capturedSQL)
	}
	q := capturedSQL[0]
	if !strings.Contains(q, "ts_rank_cd(c.tsv, plainto_tsquery('simple', $1))") {
		t.Fatalf("primary FTS query must rank against stored c.tsv, got: %s", q)
	}
	if !strings.Contains(q, "WHERE d.tenant_id = $2 AND d.collection_id = $3 AND (c.tsv @@ plainto_tsquery('simple', $1))") {
		t.Fatalf("primary FTS query missing clean GIN predicate, got: %s", q)
	}
	if strings.Contains(strings.ToUpper(q), "ILIKE") {
		t.Fatalf("primary FTS query must not OR ILIKE predicates into GIN plan: %s", q)
	}
	if strings.Contains(strings.ToLower(q), "to_tsvector") {
		t.Fatalf("primary FTS query must not recompute to_tsvector per row: %s", q)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sqlmock expectations: %v", err)
	}
}

func TestKeywordSearchChunksContextPostgresFallbackRunsOnlyOnZeroFTSHits(t *testing.T) {
	var capturedSQL []string
	matcher := sqlmock.QueryMatcherFunc(func(expectedSQL, actualSQL string) error {
		capturedSQL = append(capturedSQL, actualSQL)
		return nil
	})
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(matcher))
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	if err != nil {
		t.Fatalf("gorm.Open postgres: %v", err)
	}

	// 1st query: clean FTS returns 0 rows (e.g. unspaced CJK query).
	mock.ExpectQuery("primary fts").
		WithArgs("退款流程 退款 款流 流程", uint(7), 20).
		WillReturnRows(sqlmock.NewRows([]string{"chunk_id", "document_id", "title", "chunk_index", "content", "score"}))
	// 2nd query: bounded ILIKE fallback returns the CJK hit.
	mock.ExpectQuery("fallback ilike").
		WithArgs(uint(7), "%退款流程%", "%退款流程%", "%退款%", "%退款%", "%款流%", "%款流%", "%流程%", "%流程%", 20).
		WillReturnRows(sqlmock.NewRows([]string{"chunk_id", "document_id", "title", "chunk_index", "content", "score"}).
			AddRow(22, 8, "售后服务规范", 0, "客户申请退款流程说明", 0))

	ctx := tenant.WithContext(context.Background(), 7)
	matches, err := NewDocumentDAO(db).KeywordSearchChunksContext(ctx, "退款流程", 5)
	if err != nil {
		t.Fatalf("KeywordSearchChunksContext fallback error = %v", err)
	}
	if len(matches) != 1 || matches[0].DocumentID != 8 {
		t.Fatalf("expected fallback match doc#8, got %+v", matches)
	}
	if len(capturedSQL) != 2 {
		t.Fatalf("expected 2 queries (primary FTS + fallback), got %d", len(capturedSQL))
	}
	if strings.Contains(strings.ToUpper(capturedSQL[0]), "ILIKE") {
		t.Fatalf("primary query unexpectedly contained ILIKE: %s", capturedSQL[0])
	}
	if strings.Contains(strings.ToLower(capturedSQL[1]), "to_tsvector") {
		t.Fatalf("fallback query must not compute to_tsvector: %s", capturedSQL[1])
	}
	if !strings.Contains(capturedSQL[1], "LIMIT $") {
		t.Fatalf("fallback query must be bounded with LIMIT: %s", capturedSQL[1])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sqlmock expectations: %v", err)
	}
}
