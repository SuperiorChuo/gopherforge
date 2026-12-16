package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-admin-kit/services/internal/testdb"
	"github.com/go-admin-kit/services/shared/pkg/database"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestReportOverviewBoundedStreamingMatchesPublicContract(t *testing.T) {
	db := testdb.Open(t, &Agent{}, &CCRate{}, &Call{})
	const n = fullread.BatchSize*2 + 1
	calls := make([]Call, n)
	start := time.Now().UTC().Truncate(time.Hour)
	answered := start.Add(5 * time.Second)
	for i := range calls {
		calls[i] = Call{
			TenantID:    7,
			CallID:      fmt.Sprintf("bounded-%d", i),
			Direction:   "inbound",
			CreatedAt:   start,
			StartedAt:   &start,
			AnsweredAt:  &answered,
			DurationSec: 60,
			AgentExt:    "1001",
			Queue:       "fixture",
		}
	}
	// Null started_at must still enter the same report via created_at.
	calls[n-1].StartedAt = nil
	if err := db.CreateInBatches(&calls, 128).Error; err != nil {
		t.Fatal(err)
	}
	excludedTime := start.Add(2 * time.Hour)
	for _, r := range []any{
		&Call{TenantID: 8, CallID: "foreign", CreatedAt: start},
		&Call{TenantID: 7, CallID: "outside", CreatedAt: excludedTime},
	} {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}

	s := &Store{db: db}
	ctx := context.Background()

	testdb.Batches(t, db, func() {
		got, err := s.ReportOverview(ctx, 7, start, start.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if got.Total != n || got.Answered != n || got.TotalInbound != n || got.AvgTalkSec != 60 || got.AvgWaitSec != 5 ||
			len(got.AgentLeaderboard) != 1 || got.AgentLeaderboard[0].Answered != n ||
			len(got.QueueLeaderboard) != 1 || got.QueueLeaderboard[0].Entered != n {
			t.Fatalf("incomplete report: %+v", got)
		}
	})

	testdb.FailLater(t, db, func() {
		got, err := s.ReportOverview(ctx, 7, start, start.Add(time.Hour))
		if err == nil || got != nil {
			t.Fatalf("partial report=%+v err=%v", got, err)
		}
	})
}

func TestReportOverviewRangeValidation(t *testing.T) {
	db := testdb.Open(t, &Call{})
	s := &Store{db: db}
	start := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)

	if got, err := s.ReportOverview(context.Background(), 1, start, start); !errors.Is(err, ErrInvalidReportRange) || got != nil {
		t.Fatalf("equal bounds: got=%+v err=%v, want ErrInvalidReportRange", got, err)
	}
	if got, err := s.ReportOverview(context.Background(), 1, start.Add(time.Hour), start); !errors.Is(err, ErrInvalidReportRange) || got != nil {
		t.Fatalf("inverted bounds: got=%+v err=%v, want ErrInvalidReportRange", got, err)
	}
	if got, err := s.ReportOverview(context.Background(), 1, start, start.Add(MaxReportRange+time.Second)); !errors.Is(err, ErrInvalidReportRange) || got != nil {
		t.Fatalf(">90d bounds: got=%+v err=%v, want ErrInvalidReportRange", got, err)
	}
}

func TestReportOverviewQCAndStatusLogsBoundedStreaming(t *testing.T) {
	db := testdb.Open(t, &Call{}, &CCQcResult{}, &CCAgentStatusLog{})
	start := time.Date(2026, 7, 10, 8, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Hour)
	answered := start.Add(10 * time.Second)

	const totalCalls = fullread.BatchSize*2 + 1
	calls := make([]Call, totalCalls)
	for i := range calls {
		calls[i] = Call{
			TenantID:    3,
			CallID:      fmt.Sprintf("call-%d", i),
			Direction:   "inbound",
			CreatedAt:   start.Add(time.Minute),
			StartedAt:   &start,
			AnsweredAt:  &answered,
			DurationSec: 30,
			AgentExt:    "2001",
			Queue:       "vip",
		}
	}
	if err := db.CreateInBatches(&calls, 128).Error; err != nil {
		t.Fatal(err)
	}

	// Seed 300 QC rows (> BatchSize) and 300 status logs (> BatchSize) to prove
	// SQL QC aggregation and keyset status-log streaming never fetch > BatchSize rows.
	const extra = 300
	qcs := make([]CCQcResult, extra)
	logs := make([]CCAgentStatusLog, extra)
	for i := 0; i < extra; i++ {
		score := 90
		reviewStatus := "auto"
		if i < 50 {
			score = 50
			reviewStatus = "appealed"
		}
		qcs[i] = CCQcResult{
			TenantID:     3,
			CallID:       fmt.Sprintf("call-%d", i),
			Score:        score,
			ReviewStatus: reviewStatus,
			CreatedAt:    start.Add(5 * time.Minute),
		}
		segStart := start.Add(time.Duration(i) * time.Second)
		segEnd := segStart.Add(10 * time.Second)
		st := "available"
		if i%3 == 0 {
			st = "on-break"
		}
		logs[i] = CCAgentStatusLog{
			TenantID:    3,
			AgentExt:    "2001",
			Status:      st,
			StartedAt:   segStart,
			EndedAt:     &segEnd,
			DurationSec: 10,
		}
	}
	if err := db.CreateInBatches(&qcs, 128).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.CreateInBatches(&logs, 128).Error; err != nil {
		t.Fatal(err)
	}

	s := &Store{db: db}
	testdb.Batches(t, db, func() {
		got, err := s.ReportOverview(context.Background(), 3, start, end)
		if err != nil {
			t.Fatal(err)
		}
		if got.Total != totalCalls {
			t.Fatalf("total=%d want=%d", got.Total, totalCalls)
		}
		if got.QcSummary.TotalReviewed != extra || got.QcSummary.FailCount != 50 || got.QcSummary.PendingAppeals != 50 {
			t.Fatalf("unexpected qc summary: %+v", got.QcSummary)
		}
		if len(got.AgentPresence) != 1 {
			t.Fatalf("expected 1 presence row, got %+v", got.AgentPresence)
		}
		p := got.AgentPresence[0]
		if p.AgentExt != "2001" || p.QcCount != extra || p.AvailableSec != 200*10 || p.BreakSec != 100*10 {
			t.Fatalf("unexpected presence row: %+v", p)
		}
	})
}

func TestReportOverviewPostgresCursorStreamingAndPreparedStmtSafety(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	cfg := database.DefaultGORMConfig()
	cfg.Logger = logger.Default.LogMode(logger.Silent)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), cfg)
	if err != nil {
		t.Fatalf("gorm.Open postgres: %v", err)
	}
	cache, ok := db.Statement.ConnPool.(*gorm.PreparedStmtDB)
	if !ok {
		t.Fatal("expected PreparedStmtDB")
	}
	defer cache.Close()

	start := time.Date(2026, 7, 10, 8, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	answered := start.Add(5 * time.Second)

	mock.ExpectBegin()
	mock.ExpectExec(`DECLARE gak_fullread_cc_[0-9]+ NO SCROLL CURSOR WITHOUT HOLD FOR SELECT id, direction, answered_at, started_at, created_at, duration_sec, agent_ext, queue, disposition FROM "cc_calls"`).
		WillReturnResult(sqlmock.NewResult(0, 0))

	batch1 := sqlmock.NewRows([]string{"id", "direction", "answered_at", "started_at", "created_at", "duration_sec", "agent_ext", "queue", "disposition"})
	for i := 1; i <= fullread.BatchSize; i++ {
		batch1.AddRow(uint64(i), "inbound", answered, start, start, 40, "1001", "sales", "resolved")
	}
	mock.ExpectQuery(`FETCH FORWARD 256 FROM gak_fullread_cc_[0-9]+`).WillReturnRows(batch1)

	batch2 := sqlmock.NewRows([]string{"id", "direction", "answered_at", "started_at", "created_at", "duration_sec", "agent_ext", "queue", "disposition"}).
		AddRow(uint64(fullread.BatchSize+1), "outbound", answered, start, start, 20, "1001", "", "")
	mock.ExpectQuery(`FETCH FORWARD 256 FROM gak_fullread_cc_[0-9]+`).WillReturnRows(batch2)
	mock.ExpectExec(`CLOSE gak_fullread_cc_[0-9]+`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	// QC SQL aggregation and status logs queries run on the shared PreparedStmtDB (empty).
	mock.ExpectPrepare(`SELECT COALESCE\(cc_calls\.agent_ext, ''\) AS agent_ext`).
		ExpectQuery().
		WillReturnRows(sqlmock.NewRows([]string{"agent_ext", "cnt", "score_sum", "pass_cnt", "fail_cnt", "appeal_cnt"}))
	mock.ExpectPrepare(`SELECT id, agent_ext, status, started_at, ended_at FROM "cc_agent_status_logs"`).
		ExpectQuery().
		WillReturnRows(sqlmock.NewRows([]string{"id", "agent_ext", "status", "started_at", "ended_at"}))

	s := &Store{db: db}
	got, err := s.ReportOverview(context.Background(), 5, start, end)
	if err != nil {
		t.Fatalf("ReportOverview postgres cursor error = %v", err)
	}
	if got.Total != fullread.BatchSize+1 || got.TotalInbound != fullread.BatchSize || got.TotalOutbound != 1 {
		t.Fatalf("unexpected totals: %+v", got)
	}
	for _, k := range cache.Stmts.Keys() {
		if strings.HasPrefix(k, "DECLARE gak_fullread_") || strings.HasPrefix(k, "FETCH FORWARD ") || strings.HasPrefix(k, "CLOSE gak_fullread_") {
			t.Fatalf("one-shot cursor SQL leaked into PreparedStmtDB: %s", k)
		}
	}

	// Verify Postgres batch-2 failure rolls back and returns (nil, err) with no partial report.
	mock.ExpectBegin()
	mock.ExpectExec(`DECLARE gak_fullread_cc_[0-9]+ NO SCROLL CURSOR WITHOUT HOLD FOR SELECT id, direction, answered_at, started_at, created_at, duration_sec, agent_ext, queue, disposition FROM "cc_calls"`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	batch1Fail := sqlmock.NewRows([]string{"id", "direction", "answered_at", "started_at", "created_at", "duration_sec", "agent_ext", "queue", "disposition"})
	for i := 1; i <= fullread.BatchSize; i++ {
		batch1Fail.AddRow(uint64(i), "inbound", answered, start, start, 40, "1001", "sales", "resolved")
	}
	mock.ExpectQuery(`FETCH FORWARD 256 FROM gak_fullread_cc_[0-9]+`).WillReturnRows(batch1Fail)
	mock.ExpectQuery(`FETCH FORWARD 256 FROM gak_fullread_cc_[0-9]+`).WillReturnError(errors.New("pg cursor batch 2 failed"))
	mock.ExpectRollback()

	gotFail, failErr := s.ReportOverview(context.Background(), 5, start, end)
	if failErr == nil || gotFail != nil {
		t.Fatalf("expected (nil, err) on postgres batch-2 failure, got (%+v, %v)", gotFail, failErr)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sqlmock expectations: %v", err)
	}
}
