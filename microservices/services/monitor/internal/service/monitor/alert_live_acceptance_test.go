//go:build acceptance

package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	monitordao "github.com/go-admin-kit/services/monitor/internal/dao/monitor"
	"github.com/go-admin-kit/services/monitor/internal/gateway"
	localmodel "github.com/go-admin-kit/services/monitor/internal/model"
	"github.com/go-admin-kit/services/monitor/internal/pkg/runtimeconfig"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Opt-in only: a disposable DB and container on an existing gateway network.
// The runner owns this canary route; it never publishes a business-route policy.
func TestGatewayAlertLiveAcceptance(t *testing.T) {
	dsnFile := os.Getenv("ALERT_ACCEPTANCE_DSN_FILE")
	if dsnFile == "" {
		t.Skip("requires disposable PostgreSQL database and gateway canary container")
	}
	dsn, err := os.ReadFile(dsnFile)
	if err != nil {
		t.Fatal("read fixture DSN failed")
	}
	db, err := gorm.Open(postgres.Open(strings.TrimSpace(string(dsn))), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("connect fixture database failed")
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	var database string
	if err := db.Raw("SELECT current_database()").Scan(&database).Error; err != nil || database != "gateway_alert_acceptance_20261128" {
		t.Fatal("refusing non-fixture database")
	}
	var tables int64
	if err := db.Raw("SELECT count(*) FROM pg_tables WHERE schemaname='public'").Scan(&tables).Error; err != nil || tables != 0 {
		t.Fatal("fixture database must be empty")
	}
	// Production migrations use public, while monitor owns tables in monitor_svc.
	// Keep one connection so these fixture-only session settings are deterministic.
	sqlDB.SetMaxOpenConns(1)
	if err := db.Exec("CREATE SCHEMA monitor_svc; SET search_path TO monitor_svc, public").Error; err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"base.sql", "channels.sql", "gateway-alerts.sql"} {
		if name == "gateway-alerts.sql" {
			if err := db.Exec("SET search_path TO public").Error; err != nil {
				t.Fatal(err)
			}
		}
		raw, err := os.ReadFile(filepath.Join(os.Getenv("ALERT_ACCEPTANCE_MIGRATIONS"), name))
		if err != nil {
			t.Fatal(err)
		}
		up := strings.Split(string(raw), "-- +goose Down")[0]
		if name == "base.sql" {
			up = strings.Split(up, "INSERT INTO permissions")[0]
		}
		if err := db.Exec(up).Error; err != nil {
			t.Fatalf("migration %s: %v", name, err)
		}
	}
	var misplaced int64
	if err := db.Raw("SELECT count(*) FROM pg_tables WHERE schemaname='public' AND tablename LIKE 'monitor_alert_%'").Scan(&misplaced).Error; err != nil || misplaced != 0 {
		t.Fatal("alert migration must only modify monitor_svc tables")
	}
	if err := db.AutoMigrate(&gateway.State{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&gateway.State{ID: 1, Status: "applied"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("SET search_path TO monitor_svc, public").Error; err != nil {
		t.Fatal(err)
	}
	t.Log("PostgreSQL alert migration applied with public migrator and monitor_svc tables")

	var healthy, failing atomic.Bool
	healthy.Store(true)
	failing.Store(true)
	listener, err := net.Listen("tcp", ":8088")
	if err != nil {
		t.Fatal(err)
	}
	canary := &http.Server{ReadHeaderTimeout: 3 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			if !healthy.Load() {
				w.WriteHeader(503)
			}
			return
		}
		if failing.Load() {
			time.Sleep(1500 * time.Millisecond)
			w.WriteHeader(500)
		} else {
			w.WriteHeader(200)
		}
		_, _ = w.Write([]byte("isolated gateway alert fixture\n"))
	})}
	go func() { _ = canary.Serve(listener) }()
	defer canary.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	httpClient := &http.Client{Timeout: 3 * time.Second}
	trafficDone := make(chan struct{})
	go func() {
		defer close(trafficDone)
		ticker := time.NewTicker(300 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				req, _ := http.NewRequestWithContext(ctx, "GET", os.Getenv("ALERT_ACCEPTANCE_GATEWAY_URL")+"/api/v1/gateway-alert-fixture", nil)
				res, err := httpClient.Do(req)
				if err == nil {
					_, _ = io.Copy(io.Discard, res.Body)
					_ = res.Body.Close()
				}
			}
		}
	}()
	defer func() { cancel(); <-trafficDone }()

	smtpAddress, mailReceipts := smtpLoopbackSink(t)
	var webhookMu sync.Mutex
	var webhooks []string
	var failOnce atomic.Bool
	failOnce.Store(true)
	webhookSink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var event struct {
			Status string `json:"status"`
		}
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			w.WriteHeader(400)
			return
		}
		webhookMu.Lock()
		webhooks = append(webhooks, event.Status)
		webhookMu.Unlock()
		if failOnce.Swap(false) {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(200)
	}))
	defer webhookSink.Close()
	notifier := &MultiChannelNotifier{channels: map[string]AlertNotifier{
		"email":   NewAlertEmailNotifier(nil, alertEmailReaderStub{policy: runtimeconfig.EmailNotification{Enabled: true, SMTPHost: smtpAddress, Sender: "monitor@fixture.invalid", AlertReceivers: []string{"ops@fixture.invalid"}}}),
		"webhook": &WebhookNotifier{webhook: webhookSink.URL, client: webhookSink.Client(), now: time.Now},
	}}
	cfg := gateway.Config{TraefikURL: os.Getenv("ALERT_ACCEPTANCE_TRAEFIK_URL"), PrometheusURL: os.Getenv("ALERT_ACCEPTANCE_PROMETHEUS_URL")}
	collector := NewGatewayAlertMetricCollector(db, cfg)
	service := NewAlertServiceWithDependencies(monitordao.NewAlertDAO(db), targetedFixture(func(metric, target string, samples int) (float64, error) {
		return collector.CollectTargetContext(ctx, metric, target, samples)
	}), notifier)
	target := "gateway-alert-fixture@docker"
	rules := make(map[string]*localmodel.MonitorAlertRule)
	for _, metric := range []string{"gateway.policy.failed", "gateway.service.unavailable", "gateway.service.error_percent", "gateway.service.p99_ms"} {
		input := AlertRuleInput{Name: "acceptance " + metric, Metric: metric, Operator: "gt", Threshold: 0, DurationSeconds: 2, Severity: "warning", Enabled: true, NotifyOnResolve: true, NotifyChannels: localmodel.NotifyChannelList{"email", "webhook"}}
		if metric != "gateway.policy.failed" {
			input.Target = target
		}
		if metric == "gateway.service.error_percent" {
			input.Threshold = 5
			input.MinRequests = 20
		}
		if metric == "gateway.service.p99_ms" {
			input.Threshold = 1000
			input.MinRequests = 20
		}
		rule, err := service.CreateRuleContext(ctx, input)
		if err != nil {
			t.Fatal(err)
		}
		rules[metric] = rule
	}
	wait := func(label string, limit time.Duration, condition func() bool) {
		t.Helper()
		deadline := time.Now().Add(limit)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			if condition() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timeout: %s", label)
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-ticker.C:
			}
		}
	}
	evaluate := func(metric string) (*localmodel.MonitorAlertRule, *localmodel.MonitorAlertEvent) {
		t.Helper()
		rule, event, err := service.EvaluateRuleContext(ctx, rules[metric].ID)
		if err != nil {
			t.Fatalf("evaluate %s: %v", metric, err)
		}
		return rule, event
	}
	fire := func(metric string) {
		t.Helper()
		wait("firing "+metric, 100*time.Second, func() bool { rule, _ := evaluate(metric); return rule.State == AlertStateFiring })
		_, event := evaluate(metric)
		if event != nil {
			t.Fatal("duplicate firing event")
		}
		t.Log("FIRING", metric)
	}
	recoverRule := func(metric string) {
		t.Helper()
		wait("recovery "+metric, 7*time.Minute, func() bool { rule, _ := evaluate(metric); return rule.State == AlertStateOK })
		t.Log("RESOLVED", metric)
	}
	wait("canary discovery", 40*time.Second, func() bool {
		value, err := collector.CollectTargetContext(ctx, "gateway.service.unavailable", target, 0)
		return err == nil && value == 0
	})
	if err := db.Model(&gateway.State{}).Where("id=1").Update("status", "failed").Error; err != nil {
		t.Fatal(err)
	}
	fire("gateway.policy.failed")
	// The first webhook failed, while SMTP already accepted the firing message.
	wait("durable webhook retry", 45*time.Second, func() bool {
		if err := service.DeliverPendingContext(ctx); err != nil {
			t.Fatal(err)
		}
		var e localmodel.MonitorAlertEvent
		if err := db.First(&e).Error; err != nil {
			t.Fatal(err)
		}
		return e.NotifyStatus == AlertNotifySent && e.NotifyAttempts == 2
	})
	if len(mailReceipts()) != 1 {
		t.Fatal("retry duplicated SMTP delivery")
	}
	if err := db.Model(&gateway.State{}).Where("id=1").Update("status", "applied").Error; err != nil {
		t.Fatal(err)
	}
	recoverRule("gateway.policy.failed")
	healthy.Store(false)
	fire("gateway.service.unavailable")
	healthy.Store(true)
	recoverRule("gateway.service.unavailable")
	fire("gateway.service.error_percent")
	fire("gateway.service.p99_ms")
	failing.Store(false)
	t.Log("Canary now returns fast HTTP 200; waiting for the real five-minute window to recover")
	recoverRule("gateway.service.error_percent")
	recoverRule("gateway.service.p99_ms")
	if err := service.DeliverPendingContext(ctx); err != nil {
		t.Fatal(err)
	}
	var events []localmodel.MonitorAlertEvent
	if err := db.Order("id").Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	if len(events) != 8 || len(mailReceipts()) != 8 {
		t.Fatalf("event/SMTP count=%d/%d want 8/8", len(events), len(mailReceipts()))
	}
	counts := map[string]int{}
	for _, event := range events {
		counts[event.Metric+"/"+event.Status]++
		if event.NotifyStatus != AlertNotifySent || len(event.DeliveredChannels) != 2 {
			t.Fatalf("incomplete receipt: id=%d status=%s", event.ID, event.NotifyStatus)
		}
	}
	for metric := range rules {
		for _, status := range []string{"firing", "resolved"} {
			if counts[metric+"/"+status] != 1 {
				t.Fatal("transition count mismatch", metric, status)
			}
		}
	}
	webhookMu.Lock()
	attempts := len(webhooks)
	webhookMu.Unlock()
	if attempts != 9 {
		t.Fatalf("webhook attempts=%d want 9", attempts)
	}
	t.Log(fmt.Sprintf("LIVE ACCEPTANCE: four metrics, firing=4 resolved=4 SMTP_DATA=8 webhook_attempts=9; all durable receipts sent"))
}
