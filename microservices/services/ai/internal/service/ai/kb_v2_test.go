package ai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
	"gorm.io/gorm"
)

type kbV2StubEmbedProvider struct {
	name      string
	dim       int
	calls     atomic.Int32
	textsSeen atomic.Int32
	fail      atomic.Bool
}

func (p *kbV2StubEmbedProvider) Chat(context.Context, []aiclient.ChatMessage, func(aiclient.ChatDelta) error) error {
	return nil
}

func (p *kbV2StubEmbedProvider) Embed(_ context.Context, texts []string) ([][]float32, error) {
	p.calls.Add(1)
	if p.fail.Load() {
		return nil, errors.New("upstream embed outage")
	}
	p.textsSeen.Add(int32(len(texts)))
	dim := p.dim
	if dim <= 0 {
		dim = 3
	}
	out := make([][]float32, len(texts))
	for i := range texts {
		v := make([]float32, dim)
		v[0] = 0.8
		v[dim-1] = float32(i+1) * 0.1
		out[i] = v
	}
	return out, nil
}

func (p *kbV2StubEmbedProvider) GenerateImage(context.Context, string, aiclient.ImageOptions) (aiclient.ImageResult, error) {
	return aiclient.ImageResult{}, nil
}

func (p *kbV2StubEmbedProvider) Name() string {
	if p.name != "" {
		return p.name
	}
	return "stub-embed-v1"
}

func setupKBV2SQLiteDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:kb-v2-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(
		&localmodel.AIKBCollection{},
		&localmodel.AIDocument{},
		&localmodel.AIDocumentChunk{},
		&localmodel.AIKBIngestJob{},
	); err != nil {
		t.Fatalf("automigrate kb v2 tables: %v", err)
	}
	return db
}

func TestKBV2ChineseSegmentationAndStructureAwareChunking(t *testing.T) {
	segmented := SegmentForFTS("生产环境灰度发布期间出现主从延迟与 ERR_TIMEOUT 告警")
	for _, want := range []string{"生产环境", "灰度发布", "主从延迟", "err_timeout", "timeout"} {
		if !strings.Contains(segmented, want) {
			t.Fatalf("expected segmented FTS string to contain %q, got %q", want, segmented)
		}
	}

	docMD := strings.Join([]string{
		"# 运维手册",
		"本手册覆盖生产集群核心故障处理流程。",
		"",
		"## 数据库故障",
		"### 主从延迟排查",
		"发现主从延迟超过 10 秒时，立即检查大事务与慢查询日志，必要时限流写入。",
		"",
		"```sql",
		"SELECT pid, state, query FROM pg_stat_activity WHERE state <> 'idle';",
		"```",
		"",
		"## 错误码速查表",
		"| 错误码 | 含义 | 处理动作 |",
		"| --- | --- | --- |",
		"| ERR_1001 | 连接池耗尽 | 扩容连接池并排查连接泄漏 |",
		"| ERR_1002 | 事务锁超时 | 终止长事务并优化索引 |",
		"| ERR_1003 | 磁盘空间不足 | 清理归档 WAL 并扩容存储卷 |",
		"| ERR_1004 | 复制槽积压 | 检查从库回放速率与网络带宽 |",
	}, "\n")

	chunks := SplitDocumentStructured(context.Background(), docMD, ChunkingOptions{
		Title:               "SRE 故障手册",
		TargetSize:          160,
		Overlap:             20,
		ContextualRetrieval: true,
	})
	if len(chunks) < 3 {
		t.Fatalf("expected multiple structured chunks, got %d", len(chunks))
	}

	foundHeadingPath := false
	tableChunksWithHeader := 0
	for _, ch := range chunks {
		if ch.ContentHash == "" || ch.SearchTokens == "" {
			t.Fatalf("expected non-empty ContentHash and SearchTokens on chunk %+v", ch)
		}
		if !strings.Contains(ch.ContextPrefix, "文档：SRE 故障手册") || !strings.Contains(ch.ContextPrefix, "摘要：") {
			t.Fatalf("expected Contextual Retrieval prefix, got %q", ch.ContextPrefix)
		}
		if strings.Contains(ch.HeadingPath, "运维手册 > 数据库故障 > 主从延迟排查") {
			foundHeadingPath = true
		}
		if strings.Contains(ch.Content, "| ERR_100") && strings.Contains(ch.Content, "| 错误码 | 含义 | 处理动作 |") {
			tableChunksWithHeader++
		}
	}
	if !foundHeadingPath {
		t.Fatalf("expected nested heading path preserved in chunks: %+v", chunks)
	}
	if tableChunksWithHeader < 2 {
		t.Fatalf("expected split table chunks to repeat markdown table header, count=%d", tableChunksWithHeader)
	}
}

func TestKBV2ChunkLevelDiffReuseAndTransactionalSync(t *testing.T) {
	db := setupKBV2SQLiteDB(t)
	ctx := tenant.WithContext(context.Background(), 1)
	embedder := &kbV2StubEmbedProvider{name: "stub-embed-v1", dim: 3}
	svc := NewKnowledgeServiceWithDB(db, aiclient.Providers{Embed: embedder})

	sectionA := "# 第一章 退款规则\n" + strings.Repeat("客户提交退款申请后 3 个工作日内原路退回，须核验订单编号与发票状态。", 6)
	sectionB := "# 第二章 审批规范\n" + strings.Repeat("超过 5000 元的退款必须经过财务总监审批后方可执行打款。", 6)

	created, err := svc.CreateDocumentWithOptions(ctx, CreateDocumentOptions{
		Title:        "财务制度",
		Content:      sectionA + "\n\n" + sectionB,
		UploaderID:   1,
		ChunkSize:    180,
		ChunkOverlap: 0,
	})
	if err != nil {
		t.Fatalf("CreateDocumentWithOptions: %v", err)
	}
	if created.ChunkCount < 2 || created.EmbeddedChunks != created.ChunkCount || created.EmbedModel != "stub-embed-v1" {
		t.Fatalf("unexpected create stats: %+v", created)
	}
	initialEmbedded := embedder.textsSeen.Load()

	// Update ONLY section B; section A chunks must be reused without re-embedding!
	sectionBModified := "# 第二章 审批规范\n" + strings.Repeat("超过 10000 元的退款需 CFO 二次复核后执行打款。", 6)
	updated, err := svc.UpdateDocumentWithOptions(ctx, created.ID, CreateDocumentOptions{
		Title:      "财务制度",
		Content:    sectionA + "\n\n" + sectionBModified,
		UploaderID: 1,
	}, false)
	if err != nil {
		t.Fatalf("UpdateDocumentWithOptions: %v", err)
	}
	if updated.ReusedChunks == 0 {
		t.Fatalf("expected unchanged section A chunks to be reused via chunk-level diff, got %+v", updated)
	}
	if updated.EmbeddedChunks >= updated.ChunkCount {
		t.Fatalf("expected fewer embedded chunks than total chunks, got %+v", updated)
	}
	newlyEmbedded := embedder.textsSeen.Load() - initialEmbedded
	if int(newlyEmbedded) != updated.EmbeddedChunks {
		t.Fatalf("embedder saw %d new texts, expected %d", newlyEmbedded, updated.EmbeddedChunks)
	}

	// Verify SyncURLDocument transactional safety: if embed fails, old chunks stay intact!
	pageBody := "初始页面内容：版本一"
	urlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(pageBody))
	}))
	defer urlSrv.Close()

	urlDoc, err := svc.CreateDocumentWithOptions(ctx, CreateDocumentOptions{
		Title:      "在线手册",
		Content:    pageBody,
		SourceType: localmodel.AIDocSourceURL,
		SourceURI:  urlSrv.URL,
		UploaderID: 1,
	})
	if err != nil {
		t.Fatalf("create url doc: %v", err)
	}
	pageBody = "更新后的页面内容：版本二（触发重嵌）"
	embedder.fail.Store(true)
	if _, err := svc.SyncURLDocument(ctx, urlDoc.ID, webhookx.Policy{AllowHTTP: true, AllowPrivate: true}, false); err == nil {
		t.Fatalf("expected SyncURLDocument to fail during embed outage")
	}
	chunksAfterFail, err := svc.ListDocumentChunks(ctx, urlDoc.ID)
	if err != nil || len(chunksAfterFail) == 0 || !strings.Contains(chunksAfterFail[0].Content, "版本一") {
		t.Fatalf("existing chunks must be preserved on SyncURLDocument embed failure, got %+v err=%v", chunksAfterFail, err)
	}
}

func TestKBV2DurableIngestWorkerAndEmbeddingMigration(t *testing.T) {
	db := setupKBV2SQLiteDB(t)
	ctx := tenant.WithContext(context.Background(), 2)
	embedV1 := &kbV2StubEmbedProvider{name: "embed-v1", dim: 3}
	svc := NewKnowledgeServiceWithDB(db, aiclient.Providers{Embed: embedV1})

	// 1. Async ingestion creates a durable queued AIKBIngestJob.
	res, err := svc.CreateDocumentWithOptions(ctx, CreateDocumentOptions{
		Title:      "异步入库手册",
		Content:    "# 概览\n这是通过持久化 Worker 异步分块并向量化的文档。",
		UploaderID: 9,
		Async:      true,
	})
	if err != nil {
		t.Fatalf("CreateDocumentWithOptions(async): %v", err)
	}
	if res.Status != localmodel.AIDocStatusIndexing || res.JobID == 0 {
		t.Fatalf("expected indexing status with job_id, got %+v", res)
	}

	worker := NewKBIngestWorker(&svc, KBIngestWorkerConfig{
		OwnerID:       "test-kb-worker",
		PollInterval:  time.Second,
		LeaseDuration: time.Minute,
	})
	worked, err := worker.ProcessOnce(ctx)
	if err != nil || !worked {
		t.Fatalf("worker.ProcessOnce() worked=%v err=%v", worked, err)
	}

	job, err := svc.GetIngestJob(ctx, res.JobID)
	if err != nil || job.Status != localmodel.KBIngestJobSucceeded || job.TotalChunks == 0 || job.TargetEmbedModel != "embed-v1" {
		t.Fatalf("unexpected completed ingest job: %+v err=%v", job, err)
	}
	doc, err := svc.GetDocument(ctx, res.ID)
	if err != nil || doc.Status != localmodel.AIDocStatusReady || doc.ChunkCount == 0 {
		t.Fatalf("expected document ready after worker execution, got %+v err=%v", doc, err)
	}

	// 2. Switch embedder to embed-v2 (dim=4) and run MigrateEmbeddings!
	svc.providers.Embed = &kbV2StubEmbedProvider{name: "embed-v2", dim: 4}
	migRes, err := svc.MigrateEmbeddings(ctx, MigrateEmbeddingsRequest{})
	if err != nil {
		t.Fatalf("MigrateEmbeddings: %v", err)
	}
	if migRes.TargetEmbedModel != "embed-v2" || migRes.TargetEmbedDim != 4 || migRes.MatchedDocuments != 1 || len(migRes.QueuedJobs) != 1 {
		t.Fatalf("unexpected MigrateEmbeddings result: %+v", migRes)
	}

	worked, err = worker.ProcessOnce(ctx)
	if err != nil || !worked {
		t.Fatalf("migration worker.ProcessOnce() worked=%v err=%v", worked, err)
	}
	chunks, err := svc.ListDocumentChunks(ctx, res.ID)
	if err != nil || len(chunks) == 0 || chunks[0].EmbedModel != "embed-v2" || chunks[0].EmbedDim != 4 {
		t.Fatalf("expected chunks migrated to embed-v2 dim=4, got %+v err=%v", chunks, err)
	}
}

func TestKBV2TagsFilterAndMinScoreThreshold(t *testing.T) {
	db := setupKBV2SQLiteDB(t)
	ctx := tenant.WithContext(context.Background(), 3)
	embedder := &kbV2StubEmbedProvider{name: "stub-embed", dim: 3}
	svc := NewKnowledgeServiceWithDB(db, aiclient.Providers{Embed: embedder})

	seedDocs := []struct {
		title   string
		content string
		tags    []string
	}{
		{"中国区退款指南", "退款申请在 3 个工作日内原路退回，支持支付宝和微信。", []string{"finance", "cn"}},
		{"北美区退款指南", "Refund requests are processed within 5 business days.", []string{"finance", "us"}},
		{"Kubernetes 运维", "退款接口超时时检查 Pod 副本数和网关限流。", []string{"ops", "k8s"}},
	}
	for _, sd := range seedDocs {
		if _, err := svc.CreateDocumentWithOptions(ctx, CreateDocumentOptions{
			Title:      sd.title,
			Content:    sd.content,
			Tags:       sd.tags,
			UploaderID: 1,
		}); err != nil {
			t.Fatalf("seed %s: %v", sd.title, err)
		}
	}

	// Filter by Tags=["finance", "cn"] -> must return ONLY doc 1.
	taggedRes, err := svc.SearchWithOptions(ctx, HybridSearchRequest{
		Query:      "退款",
		TopK:       5,
		Mode:       aidao.SearchModeKeyword,
		Tags:       []string{"finance", "cn"},
		SkipVector: true,
	})
	if err != nil {
		t.Fatalf("SearchWithOptions(tags): %v", err)
	}
	if len(taggedRes.Matches) != 1 || taggedRes.Matches[0].Title != "中国区退款指南" {
		t.Fatalf("expected only 中国区退款指南 under tags=[finance,cn], got %+v", taggedRes.Matches)
	}
	if len(taggedRes.Citations) != 1 || taggedRes.Citations[0].Index != 1 {
		t.Fatalf("expected Citation.Index=1, got %+v", taggedRes.Citations)
	}

	// MinScore threshold drops low-relevance results cleanly.
	strictRes, err := svc.SearchWithOptions(ctx, HybridSearchRequest{
		Query:      "退款",
		TopK:       5,
		Mode:       aidao.SearchModeKeyword,
		MinScore:   0.99,
		SkipVector: true,
	})
	if err != nil {
		t.Fatalf("SearchWithOptions(min_score): %v", err)
	}
	if len(strictRes.Matches) != 0 {
		t.Fatalf("expected 0 matches above min_score=0.99, got %+v", strictRes.Matches)
	}
}
