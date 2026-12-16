package events

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	localmodel "github.com/go-admin-kit/services/audit/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/natsx"
	"github.com/go-admin-kit/services/shared/pkg/outbox"
	"github.com/nats-io/nats.go"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestAuditConsumerReplayAndRollback(t *testing.T) {
	checkReplay(t, sqliteReplayDB(t, "audit-replay"))
}

func sqliteReplayDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:" + name + "?mode=memory&cache=shared"))
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.Exec("CREATE TABLE audit_event_receipts(consumer text,event_id text, PRIMARY KEY (consumer,event_id))").Error; err != nil {
		t.Fatal(err)
	}
	return db
}

// The public receipt ledger is shared with the audit worker. Use a dedicated disposable DB.
func TestPostgresAuditConsumerConcurrentReplay(t *testing.T) {
	checkReplay(t, postgresReplayDB(t))
}

func postgresReplayDB(t *testing.T) *gorm.DB {
	t.Helper()
	raw := os.Getenv("AUDIT_REPLAY_TEST_POSTGRES_DSN")
	if raw == "" {
		t.Skip("requires AUDIT_REPLAY_TEST_POSTGRES_DSN")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || !strings.HasPrefix(strings.Trim(u.Path, "/"), "audit_regression_") {
		t.Fatal("requires isolated audit_regression_ database")
	}
	db, err := gorm.Open(postgres.Open(raw))
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	t.Cleanup(func() { _ = pool.Close() })
	sql, err := os.ReadFile("../../../monitor/migrations/000094_audit_event_receipts.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(strings.Split(string(sql), "-- +goose Down")[0]).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func checkReplay(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&localmodel.AuditLog{}, &localmodel.OperationLog{}); err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("replay-%d", time.Now().UnixNano())
	payload := []byte(fmt.Sprintf(`{"tenant_id":7,"action":"approve","target_id":"%s","module":"%s"}`, prefix, prefix))
	ctx := context.Background()
	for _, consumer := range []string{auditConsumer, operationConsumer} {
		first := natsx.BatchMsg{Data: payload, Meta: &natsx.MsgMeta{EventID: prefix + "-1", Sequence: 1}}
		republication := first
		republication.Meta = &natsx.MsgMeta{EventID: first.Meta.EventID, Sequence: 2}
		other := natsx.BatchMsg{Data: payload, Meta: &natsx.MsgMeta{EventID: prefix + "-2", Sequence: 3}}
		bad := other
		bad.Data = []byte("{")
		if err := consumeLogs(ctx, db, consumer, []natsx.BatchMsg{first, bad}); err == nil {
			t.Fatal("expected transaction rollback")
		}
		var receipts int64
		if err := db.Table("audit_event_receipts").Where("consumer = ? AND event_id IN ?", consumer, []string{first.Meta.EventID, other.Meta.EventID}).Count(&receipts).Error; err != nil || receipts != 0 {
			t.Fatalf("rollback receipts=%d, %v", receipts, err)
		}
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := consumeLogs(ctx, db, consumer, []natsx.BatchMsg{first, republication, other}); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		var n int64
		q := db.Model(&localmodel.AuditLog{}).Where("target_id = ?", prefix)
		if consumer == operationConsumer {
			q = db.Model(&localmodel.OperationLog{}).Where("module = ?", prefix)
		}
		if err := q.Count(&n).Error; err != nil || n != 2 {
			t.Fatalf("%s logs=%d want 2, %v", consumer, n, err)
		}
	}
}

// Exercise redelivery after commit/before ACK and producer replay after the broker
// deduplication window. This stream uses private subjects on an opt-in local broker.
func TestJetStreamRedeliveryAfterAuditCommit(t *testing.T) {
	endpoint := os.Getenv("NATS_TEST_URL")
	if endpoint == "" {
		t.Skip("requires isolated NATS_TEST_URL")
	}
	nc, err := nats.Connect(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("audit_replay_%d", time.Now().UnixNano())
	subject := "test." + name
	if _, err := js.AddStream(&nats.StreamConfig{Name: name, Subjects: []string{subject}, Duplicates: time.Second}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = js.DeleteStream(name) })
	var db *gorm.DB
	if os.Getenv("AUDIT_REPLAY_TEST_POSTGRES_DSN") != "" {
		db = postgresReplayDB(t)
	} else {
		db = sqliteReplayDB(t, name)
	}
	if err := db.AutoMigrate(&localmodel.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	var first atomic.Bool
	deliveries := make(chan string, 8)
	stop, err := natsx.StartConsumer(context.Background(), endpoint, natsx.ConsumerConfig{
		StreamName: name, Subject: subject, ConsumerName: name + "_worker", AckWait: 2 * time.Second, MaxDeliver: 5,
		ProcessFunc: func(ctx context.Context, data []byte, meta *natsx.MsgMeta) error {
			if err := consumeLogs(ctx, db, auditConsumer, []natsx.BatchMsg{{Data: data, Meta: meta}}); err != nil {
				return err
			}
			deliveries <- meta.EventID
			if first.CompareAndSwap(false, true) {
				return errors.New("lost ACK after commit")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	eventID := uint64(time.Now().UnixNano())
	id := outbox.Event{ID: eventID}.MessageID()
	body := []byte(fmt.Sprintf(`{"action":"edit","target_id":"%s"}`, name))
	publish := func(id string) bool {
		t.Helper()
		ack, err := js.Publish(subject, body, nats.MsgId(id))
		if err != nil {
			t.Fatal(err)
		}
		return ack.Duplicate
	}
	wait := func(want string) {
		t.Helper()
		select {
		case got := <-deliveries:
			if got != want {
				t.Fatalf("delivered ID=%s want=%s", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("missing delivery for %s", want)
		}
	}
	if publish(id) || !publish(id) {
		t.Fatal("broker did not suppress same-ID publication")
	}
	wait(id)
	wait(id)
	time.Sleep(1200 * time.Millisecond)
	if publish(id) {
		t.Fatal("republication did not pass broker duplicate window")
	}
	wait(id)
	second := outbox.Event{ID: eventID + 1}.MessageID()
	publish(second)
	wait(second)
	var count int64
	if err := db.Model(&localmodel.AuditLog{}).Where("target_id = ?", name).Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("logs=%d, %v", count, err)
	}
}
