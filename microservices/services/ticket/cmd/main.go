package main

import (
	"github.com/go-admin-kit/services/shared/pkg/observability"

	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/graceful"
	"github.com/go-admin-kit/services/shared/pkg/jobbeat"
	"github.com/go-admin-kit/services/shared/pkg/leader"
	"github.com/go-admin-kit/services/shared/pkg/metrics"
	"github.com/go-admin-kit/services/shared/pkg/notifyclient"
	"github.com/go-admin-kit/services/ticket/internal/aiclient"
	"github.com/go-admin-kit/services/ticket/internal/api/ticket"
	"github.com/go-admin-kit/services/ticket/internal/config"
	"github.com/go-admin-kit/services/ticket/internal/model"
	"github.com/go-admin-kit/services/ticket/internal/store/ticket"
)

func main() {
	cfg := config.Load()
	if cfg.AppEnv != "development" {
		gin.SetMode(gin.ReleaseMode)
	}

	st, err := store.Open(cfg.DSN())
	if err != nil {
		log.Fatalf("db: %v", err)
	}
	if err := sharedaudit.Register(st.DB(), sharedaudit.Config{
		Targets: []sharedaudit.Target{
			{Model: &model.Ticket{}, Table: "ticket_tickets", TargetType: "ticket", TenantField: "tenant_id",
				SnapshotFields: []string{
					"ID", "TenantID", "TicketNo", "Title", "Description", "Status", "Priority",
					"Source", "CreatorUserID", "AssigneeUserID", "CustomerID", "ConversationPublicID",
					"IMVisitorID", "ContactName", "ContactPhone", "DueAt", "ResolvedAt", "ClosedAt",
					"ResolveNote", "CreatedAt", "UpdatedAt",
				}},
			{Model: &model.TicketEvent{}, Table: "ticket_events", TargetType: "ticket_event", TenantField: "tenant_id",
				SnapshotFields: []string{
					"ID", "TenantID", "TicketID", "Kind", "Content", "FromStatus", "ToStatus",
					"ByUserID", "CreatedAt",
				}},
		},
	}); err != nil {
		log.Fatalf("audit trail: %v", err)
	}

	notify := notifyclient.New(cfg.NotifyAPIBase, cfg.NotifyInternalToken)
	if notify.Enabled() {
		log.Printf("ticket notify: enabled → %s", cfg.NotifyAPIBase)
	} else {
		log.Printf("ticket notify: disabled (set NOTIFY_INTERNAL_TOKEN to enable)")
	}
	loopCtx, loopCancel := context.WithCancel(context.Background())
	if notify.Enabled() {
		sqlDB, _ := st.DB().DB()
		go leader.RunSingleton(loopCtx, leader.Options{
			Name:       "ticket-sla-notify",
			LockID:     231,
			DB:         sqlDB,
			DriverName: st.DB().Name(),
			Logger:     log.Printf,
		}, func(leaderCtx context.Context) {
			runTicketNotifyLoop(leaderCtx, st, notify)
		})
		go runNotificationOutbox(loopCtx, st, notify)
	}

	aiCli := aiclient.New(cfg.AIServiceURL, cfg.AIInternalToken)
	if aiCli.Enabled() {
		log.Printf("ticket ai copilot: enabled → %s", cfg.AIServiceURL)
	} else {
		log.Printf("ticket ai copilot: rule-fallback mode (set AI_INTERNAL_TOKEN to enable LLM)")
	}

	srv := &api.Server{Store: st, Secret: cfg.JWTSecret, Notify: notify, AI: aiCli}

	// OpenTelemetry tracing (noop when TRACING_ENABLED != "true").
	shutdownTracing, err := observability.InitTracerFromEnv(context.Background(), "ticket")
	if err != nil {
		log.Printf("tracing init: %v", err)
	}

	r := gin.New()
	r.Use(observability.GinTracing("ticket", "request_id"))
	// HTTP 指标（GET /metrics，Prometheus 抓取）；先于 Logger 注册，抓取不刷访问日志
	metrics.Install(r)
	// 健康探针每 10s 一次；成功探测不进访问日志，失败（>=400）仍记录
	r.Use(gin.Recovery(), gin.LoggerWithConfig(gin.LoggerConfig{
		Skip: func(c *gin.Context) bool {
			p := c.Request.URL.Path
			return c.Writer.Status() < 400 &&
				(strings.HasSuffix(p, "/health/live") || strings.HasSuffix(p, "/health/ready"))
		},
	}))
	srv.RegisterRoutes(r)

	httpSrv := &http.Server{
		Addr:              ":" + cfg.AppPort,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		log.Printf("ticket-service listening on :%s", cfg.AppPort)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	sh := graceful.New(graceful.WithTimeout(10 * time.Second))
	sh.Register("tracing", func(ctx context.Context) error {
		return shutdownTracing(ctx)
	})
	sh.Register("workers", func(ctx context.Context) error {
		loopCancel()
		return nil
	})
	sh.Register("http", func(ctx context.Context) error {
		return httpSrv.Shutdown(ctx)
	})
	if err := sh.WaitAndShutdown(); err != nil {
		log.Printf("ticket graceful shutdown: %v", err)
	}
}

// runTicketNotifyLoop: overdue + SLA pre-warning every 2 minutes.
func runTicketNotifyLoop(ctx context.Context, st *store.Store, notify *notifyclient.Client) {
	select {
	case <-time.After(15 * time.Second):
	case <-ctx.Done():
		return
	}
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()
	for {
		start := time.Now()
		scanOverdueOnce(st, notify)
		scanDueSoonOnce(st, notify, 4) // 4h window before due
		if _, escErr := st.EscalateOverdueTickets(ctx, 50); escErr != nil {
			log.Printf("ticket sla escalate: %v", escErr)
		}
		jobbeat.Report(st.DB(), jobbeat.Run{
			Key: "ticket.sla_notify", Service: "ticket-service",
			Description: "工单超时/SLA 预警扫描", IntervalSec: 120, StartedAt: start,
		})
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

func runNotificationOutbox(ctx context.Context, st *store.Store, notify *notifyclient.Client) {
	const (
		baseInterval = 5 * time.Second
		maxInterval  = 30 * time.Second
	)
	interval := baseInterval
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
		case <-ctx.Done():
			return
		}
		processed, err := processNotificationOutboxBatch(ctx, st, notify)
		if err != nil && ctx.Err() == nil {
			log.Printf("ticket notify outbox: %v", err)
		}
		if ctx.Err() != nil {
			return
		}
		if processed > 0 {
			interval = baseInterval
		} else if interval < maxInterval {
			interval *= 2
			if interval > maxInterval {
				interval = maxInterval
			}
		}
		timer.Reset(interval)
	}
}

type notificationSender interface {
	Send(context.Context, notifyclient.SendInput) (*notifyclient.SendResult, error)
}

func processNotificationOutboxOnce(ctx context.Context, st *store.Store, notify notificationSender) error {
	_, err := processNotificationOutboxBatch(ctx, st, notify)
	return err
}

func processNotificationOutboxBatch(ctx context.Context, st *store.Store, notify notificationSender) (int, error) {
	processed := 0
	for i := 0; i < 50; i++ {
		if err := ctx.Err(); err != nil {
			return processed, err
		}
		// Do not lease 50 rows up front: serial sends can outlive the last
		// rows' leases. Claim only the next delivery and bound its network time.
		jobs, err := st.ClaimNotificationJobs(1, time.Minute)
		if err != nil {
			return processed, err
		}
		if len(jobs) == 0 {
			return processed, nil
		}
		processed++
		job := jobs[0]
		var vars map[string]string
		if err = json.Unmarshal(job.VarsJSON, &vars); err != nil {
			err = fmt.Errorf("decode vars: %w", err)
		} else {
			deliveryCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			_, err = notify.Send(deliveryCtx, notifyclient.SendInput{TenantID: job.TenantID, UserID: job.UserID,
				TemplateCode: job.TemplateCode, Type: "ticket", RefType: job.RefType, RefID: job.RefID, Vars: vars})
			cancel()
		}
		if err == nil {
			err = st.FinishNotificationJob(job)
		} else {
			err = st.RetryNotificationJob(job, 8, err.Error())
		}
		if err != nil {
			return processed, fmt.Errorf("notification job %d: %w", job.ID, err)
		}
	}
	return processed, nil
}

func ticketNotifyUser(t *model.Ticket) uint64 {
	if t.AssigneeUserID > 0 {
		return t.AssigneeUserID
	}
	return t.CreatorUserID
}

func scanOverdueOnce(st *store.Store, notify *notifyclient.Client) {
	list, err := st.ListOverdueForNotify(100)
	if err != nil {
		log.Printf("ticket overdue-notify list: %v", err)
		return
	}
	if len(list) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	created, skipped, failed := 0, 0, 0
	for i := range list {
		t := &list[i]
		uid := ticketNotifyUser(t)
		if uid == 0 {
			continue
		}
		res, err := notify.Send(ctx, notifyclient.SendInput{
			TenantID:     t.TenantID,
			UserID:       uid,
			TemplateCode: "ticket.overdue",
			Type:         "ticket",
			RefType:      "ticket",
			RefID:        strconv.FormatUint(t.ID, 10),
			Vars: map[string]string{
				"ticket_id": strconv.FormatUint(t.ID, 10),
				"ticket_no": t.TicketNo,
				"title":     t.Title,
			},
		})
		if err != nil {
			failed++
			log.Printf("ticket overdue-notify id=%d: %v", t.ID, err)
			continue
		}
		if res != nil {
			created += res.Created
			skipped += res.Skipped
		}
	}
	if created > 0 || failed > 0 {
		log.Printf("ticket overdue-notify: scanned=%d created=%d skipped=%d failed=%d",
			len(list), created, skipped, failed)
	}
}

func scanDueSoonOnce(st *store.Store, notify *notifyclient.Client, withinHours int) {
	list, err := st.ListDueSoonForNotify(withinHours, 100)
	if err != nil {
		log.Printf("ticket sla-warn list: %v", err)
		return
	}
	if len(list) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	now := time.Now()
	created, skipped, failed := 0, 0, 0
	for i := range list {
		t := &list[i]
		uid := ticketNotifyUser(t)
		if uid == 0 || t.DueAt == nil {
			continue
		}
		// 按优先级 SLA 比例裁剪预警窗口：min(withinHours, slaHours/4)（保底 1h），
		// 避免 urgent（默认 4h SLA）刚建单即在 4h 窗口内立刻误报即将超时。
		slaHours := store.DefaultSLAHours(t.Priority)
		effWindow := withinHours
		if slaHours > 0 {
			proportional := slaHours / 4
			if proportional < 1 {
				proportional = 1
			}
			if proportional < effWindow {
				effWindow = proportional
			}
		}
		remaining := t.DueAt.Sub(now)
		if remaining > time.Duration(effWindow)*time.Hour {
			continue
		}
		hoursLeft := int(math.Ceil(remaining.Hours()))
		if hoursLeft < 1 {
			hoursLeft = 1
		}
		// ref_id includes window day so re-warn next day if still open; 24h dedupe per day
		dayKey := t.DueAt.Format("20060102")
		res, err := notify.Send(ctx, notifyclient.SendInput{
			TenantID:     t.TenantID,
			UserID:       uid,
			TemplateCode: "ticket.sla_warning",
			Type:         "ticket",
			RefType:      "ticket_sla_warn",
			RefID:        strconv.FormatUint(t.ID, 10) + "-" + dayKey,
			Vars: map[string]string{
				"ticket_id":  strconv.FormatUint(t.ID, 10),
				"ticket_no":  t.TicketNo,
				"title":      t.Title,
				"hours_left": strconv.Itoa(hoursLeft),
			},
		})
		if err != nil {
			failed++
			log.Printf("ticket sla-warn id=%d: %v", t.ID, err)
			continue
		}
		if res != nil {
			created += res.Created
			skipped += res.Skipped
		}
	}
	if created > 0 || failed > 0 {
		log.Printf("ticket sla-warn: scanned=%d created=%d skipped=%d failed=%d",
			len(list), created, skipped, failed)
	}
}
