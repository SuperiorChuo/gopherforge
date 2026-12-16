package ai

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestScheduledOccurrenceRecoversAfterCrash(t *testing.T) {
	db, _, _, studio, agent := setupAgentStudioFixture(t, &stubAgentModelPort{})
	checkScheduleRecovery(t, db, studio, agent)
}

func TestPostgresScheduledOccurrenceConcurrentRecovery(t *testing.T) {
	raw := os.Getenv("AI_SCHEDULE_TEST_POSTGRES_DSN")
	if raw == "" {
		t.Skip("requires AI_SCHEDULE_TEST_POSTGRES_DSN")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || !strings.HasPrefix(strings.Trim(u.Path, "/"), "ai_regression_") {
		t.Fatal("requires isolated ai_regression_ database")
	}
	q := u.Query()
	schema := fmt.Sprintf("schedule_test_%d", time.Now().UnixNano())
	q.Set("search_path", schema+",public")
	u.RawQuery = q.Encode()
	db, err := gorm.Open(postgres.Open(u.String()))
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	t.Cleanup(func() { _ = pool.Close() })
	sql, err := os.ReadFile("../../../../monitor/migrations/000095_ai_schedule_occurrences.sql")
	if err != nil {
		t.Fatal(err)
	}
	up := strings.ReplaceAll(strings.Split(string(sql), "-- +goose Down")[0], "ai_svc", schema)
	if err := db.Exec(up).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
			t.Error(err)
		}
	})
	_, _, _, studio, agent := setupAgentStudioDB(t, db, &stubAgentModelPort{})
	checkScheduleRecovery(t, db, studio, agent)
}

func checkScheduleRecovery(t *testing.T, db *gorm.DB, studio *AgentStudioService, agent uint64) {
	t.Helper()
	ctx := tenant.WithContext(context.Background(), 3)
	trigger, err := studio.CreateTrigger(ctx, TriggerInput{AgentID: agent, Name: "test", IntervalMinutes: 15, InputTemplate: "inspect order", CreatedBy: 17})
	if err != nil {
		t.Fatal(err)
	}
	slot := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Minute)
	if err := db.Model(trigger).Update("next_run_at", slot).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	// Failure inserting the intent must keep this exact slot due.
	if err := db.Callback().Create().Before("gorm:create").Register("test:crash_enqueue", func(tx *gorm.DB) {
		if tx.Statement.Table == "ai_agent_schedule_occurrences" {
			tx.AddError(errors.New("stop at insert"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := studio.enqueueScheduledOccurrences(ctx, now, 20); err == nil {
		t.Fatal("expected enqueue failure")
	}
	if err := db.Callback().Create().Remove("test:crash_enqueue"); err != nil {
		t.Fatal(err)
	}
	var current localmodel.AIAgentTrigger
	if err := db.First(&current, trigger.ID).Error; err != nil || !current.NextRunAt.Equal(slot) {
		t.Fatalf("lost due slot: %+v, %v", current, err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := studio.enqueueScheduledOccurrences(ctx, now, 20); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	var job scheduledOccurrence
	if err := db.Where("trigger_id = ?", trigger.ID).First(&job).Error; err != nil {
		t.Fatal(err)
	}
	// Disable the definition temporarily. A failed run creation must remain pending with backoff.
	if err := db.Model(&agentcore.AgentDefinition{}).Where("id = ?", agent).Update("status", agentcore.DefinitionDisabled).Error; err != nil {
		t.Fatal(err)
	}
	if done, err := studio.deliverScheduledOccurrence(ctx, job.ID, now); !errors.Is(err, agentcore.ErrDefinitionDisabled) || done {
		t.Fatalf("disabled definition result=%v %v", done, err)
	}
	if err := db.First(&job, job.ID).Error; err != nil || job.RunID != 0 || job.Attempts != 1 || job.LastError == "" || !job.NextAttemptAt.After(now) {
		t.Fatalf("retry state=%+v %v", job, err)
	}
	if err := db.Model(&agentcore.AgentDefinition{}).Where("id = ?", agent).Update("status", agentcore.DefinitionActive).Error; err != nil {
		t.Fatal(err)
	}
	now = now.Add(90 * time.Second)
	// Simulate process termination after CreateRun commits but before acknowledgement.
	if err := db.Callback().Update().Before("gorm:update").Register("test:crash_finish", func(tx *gorm.DB) {
		if tx.Statement.Table == job.TableName() {
			if m, ok := tx.Statement.Dest.(map[string]any); ok && m["run_id"] != nil {
				tx.AddError(errors.New("lost after CreateRun"))
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if fired, err := studio.deliverScheduledOccurrence(ctx, job.ID, now); err == nil || fired {
		t.Fatal("expected interrupted delivery")
	}
	if err := db.Callback().Update().Remove("test:crash_finish"); err != nil {
		t.Fatal(err)
	}
	restarted := NewAgentStudioService(db, studio.agents)
	done := make(chan bool, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fired, err := restarted.deliverScheduledOccurrence(ctx, job.ID, now.Add(3*time.Minute))
			if err != nil {
				t.Error(err)
			}
			done <- fired
		}()
	}
	wg.Wait()
	close(done)
	count := 0
	for ok := range done {
		if ok {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("recovered occurrences=%d", count)
	}
	var n int64
	key := fmt.Sprintf("schedule-%d-%d", trigger.ID, slot.UnixNano())
	if err := db.Model(&agentcore.AgentRun{}).Where("idempotency_key = ?", key).Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("runs=%d err=%v", n, err)
	}
	if err := db.First(&current, trigger.ID).Error; err != nil || current.TriggerCount != 1 || current.LastRunID == 0 || !current.NextRunAt.Equal(slot.Add(15*time.Minute)) {
		t.Fatalf("completed trigger %+v, %v", current, err)
	}
}
