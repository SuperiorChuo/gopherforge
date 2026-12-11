package store

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func openTestStore(t *testing.T, dsn string) *Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&Call{}, &CCTranscript{}, &CCQcResult{}, &CCTranscribeJob{}, &CCVoiceNotify{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewWithDB(db)
}

func TestTranscriptAndQcResultNormalizeEmptyJSONB(t *testing.T) {
	st := openTestStore(t, ":memory:")
	ctx := context.Background()

	if err := st.UpsertTranscript(ctx, &CCTranscript{
		TenantID: 1, CallID: "jsonb-call-1", Status: "failed", Segments: "", Error: "boom",
	}); err != nil {
		t.Fatalf("UpsertTranscript empty segments: %v", err)
	}
	gotTr, err := st.GetTranscript(ctx, 1, "jsonb-call-1")
	if err != nil {
		t.Fatalf("GetTranscript: %v", err)
	}
	if gotTr.Segments != "[]" {
		t.Fatalf("Segments = %q, want []", gotTr.Segments)
	}

	if err := st.UpsertTranscript(ctx, &CCTranscript{
		TenantID: 1, CallID: "jsonb-call-1", Status: "done", Text: "hello", Segments: "   ",
	}); err != nil {
		t.Fatalf("UpsertTranscript whitespace segments: %v", err)
	}
	gotTr, _ = st.GetTranscript(ctx, 1, "jsonb-call-1")
	if gotTr.Segments != "[]" {
		t.Fatalf("updated Segments = %q, want []", gotTr.Segments)
	}

	if err := st.UpsertQcResult(ctx, &CCQcResult{
		TenantID: 1, CallID: "jsonb-call-1", Score: 100, Hits: "", SpeakerAnalysisJSON: "",
	}); err != nil {
		t.Fatalf("UpsertQcResult empty jsonb: %v", err)
	}
	gotQC, err := st.GetQcResult(ctx, 1, "jsonb-call-1")
	if err != nil {
		t.Fatalf("GetQcResult: %v", err)
	}
	if gotQC.Hits != "[]" || gotQC.SpeakerAnalysisJSON != "{}" {
		t.Fatalf("qc jsonb = (%q, %q), want ([], {})", gotQC.Hits, gotQC.SpeakerAnalysisJSON)
	}
}

func TestTruncateRunesMultiByteUTF8(t *testing.T) {
	src := "中文外呼风控备注内容测试一二三四五六七八九十"
	got := TruncateRunes(src, 8)
	if !utf8.ValidString(got) {
		t.Fatalf("result is not valid UTF-8: %q", got)
	}
	if utf8.RuneCountInString(got) != 8 {
		t.Fatalf("rune count = %d, want 8 (%q)", utf8.RuneCountInString(got), got)
	}
	if got != "中文外呼风控备注" {
		t.Fatalf("got = %q, want 中文外呼风控备注", got)
	}
	if TruncateRunes(src, 100) != src {
		t.Fatalf("shorter string should not be truncated")
	}
	if TruncateRunes(src, 0) != "" {
		t.Fatalf("max=0 should return empty")
	}
}

func TestApplyEventConcurrentRace(t *testing.T) {
	// Shared in-memory SQLite file so multiple goroutines genuinely contend on call_id unique index.
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	st := openTestStore(t, dsn)
	sqlDB, err := st.DB().DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	ctx := context.Background()
	for round := 0; round < 10; round++ {
		callID := fmt.Sprintf("race-call-%d", round)
		var wg sync.WaitGroup
		errCh := make(chan error, 4)
		events := []struct {
			ev   string
			call *Call
		}{
			{"call.hangup", &Call{TenantID: 2, CallID: callID, Direction: "outbound", Caller: "1001", Callee: "13800138000", Status: "hangup", HangupCause: "NORMAL_CLEARING"}},
			{"cdr.json", &Call{TenantID: 2, CallID: callID, Direction: "outbound", Caller: "1001", Callee: "13800138000", Status: "hangup", DurationSec: 42, Recording: "/rec/r.wav"}},
			{"call.answered", &Call{TenantID: 2, CallID: callID, Direction: "outbound", Status: "answered"}},
		}
		start := make(chan struct{})
		for _, item := range events {
			wg.Add(1)
			go func(ev string, c *Call) {
				defer wg.Done()
				<-start
				if _, err := st.ApplyEvent(ctx, ev, c); err != nil {
					errCh <- err
				}
			}(item.ev, item.call)
		}
		close(start)
		wg.Wait()
		close(errCh)
		for e := range errCh {
			t.Fatalf("round %d concurrent ApplyEvent failed: %v", round, e)
		}
		got, err := st.GetCall(ctx, 2, callID)
		if err != nil {
			t.Fatalf("round %d GetCall: %v", round, err)
		}
		if got.Status != "hangup" || got.DurationSec != 42 || got.Recording != "/rec/r.wav" {
			t.Fatalf("round %d merged call wrong: %+v", round, got)
		}
	}
}

func TestFilterTenantRecordingFilesBeyond1000(t *testing.T) {
	st := openTestStore(t, ":memory:")
	ctx := context.Background()

	// Seed 1050 calls for tenant 2; call #0 has the oldest recording (beyond old 1000-row cap).
	batch := make([]Call, 0, 1050)
	for i := 0; i < 1050; i++ {
		batch = append(batch, Call{
			TenantID:  2,
			CallID:    fmt.Sprintf("c-rec-%04d", i),
			Status:    "hangup",
			Recording: fmt.Sprintf("/var/lib/freeswitch/recordings/rec_%04d.wav", i),
		})
	}
	batch = append(batch, Call{
		TenantID:  3,
		CallID:    "c-rec-other-tenant",
		Status:    "hangup",
		Recording: "/var/lib/freeswitch/recordings/other_tenant.wav",
	})
	if err := st.DB().CreateInBatches(&batch, 100).Error; err != nil {
		t.Fatalf("seed batch: %v", err)
	}

	got, err := st.FilterTenantRecordingFiles(ctx, 2, []string{"rec_0000.wav", "rec_1049.wav", "other_tenant.wav", "missing.wav"})
	if err != nil {
		t.Fatalf("FilterTenantRecordingFiles: %v", err)
	}
	if !got["rec_0000.wav"] || !got["rec_1049.wav"] {
		t.Fatalf("missing tenant 2 recordings beyond 1000 cap: %v", got)
	}
	if got["other_tenant.wav"] || got["missing.wav"] {
		t.Fatalf("leaked foreign/missing recording: %v", got)
	}
}

func TestPeriodRangeUsesAsiaShanghai(t *testing.T) {
	from, to, err := PeriodRange("2026-06")
	if err != nil {
		t.Fatalf("PeriodRange: %v", err)
	}
	_, offFrom := from.Zone()
	_, offTo := to.Zone()
	if offFrom != 8*3600 || offTo != 8*3600 {
		t.Fatalf("offsets = (%d, %d), want Asia/Shanghai (+28800)", offFrom, offTo)
	}
}
