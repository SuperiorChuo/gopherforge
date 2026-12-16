package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/notify/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openBenchNotifyStore(b *testing.B, totalRows int) *Store {
	b.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		b.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		b.Fatalf("unwrap sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	b.Cleanup(func() { _ = sqlDB.Close() })

	st, err := NewWithDB(db, "inbox")
	if err != nil {
		b.Fatalf("NewWithDB: %v", err)
	}

	now := time.Now().Truncate(time.Second)
	channels := []string{"email", "sms", "inbox", "webhook", ""}
	statuses := []string{"sent", "sent", "sent", "stub", "failed", "skipped"}
	templates := make([]string, 20)
	templates[0] = ""
	for i := 1; i < len(templates); i++ {
		templates[i] = fmt.Sprintf("workflow.event.%02d", i)
	}

	logs := make([]model.DeliveryLog, totalRows)
	for i := range logs {
		tenantID := uint64(1)
		if i%5 == 0 {
			tenantID = 2
		}
		dayOffset := i % 14
		created := now.AddDate(0, 0, -dayOffset).Add(-time.Duration(i%3600) * time.Second)
		logs[i] = model.DeliveryLog{
			TenantID:     tenantID,
			UserID:       uint64(10 + (i % 100)),
			TemplateCode: templates[i%len(templates)],
			Channel:      channels[i%len(channels)],
			Status:       statuses[i%len(statuses)],
			CreatedAt:    created,
		}
	}
	if err := st.DB().CreateInBatches(&logs, 250).Error; err != nil {
		b.Fatalf("seed delivery logs: %v", err)
	}

	outboxJobs := make([]model.OutboxJob, 40)
	for i := range outboxJobs {
		status := "pending"
		if i%4 == 0 {
			status = "dead"
		}
		tenantID := uint64(1)
		if i%5 == 0 {
			tenantID = 2
		}
		outboxJobs[i] = model.OutboxJob{
			TenantID:    tenantID,
			UserID:      uint64(10 + i),
			Channels:    "email,sms",
			PayloadJSON: `{"kind":"bench"}`,
			Status:      status,
			NextAt:      now,
		}
	}
	if err := st.DB().CreateInBatches(&outboxJobs, 40).Error; err != nil {
		b.Fatalf("seed outbox jobs: %v", err)
	}

	return st
}

func BenchmarkNotifyDeliveryAnalyticsSQLPushdown(b *testing.B) {
	for _, totalRows := range []int{500, 5000} {
		b.Run(fmt.Sprintf("rows=%d", totalRows), func(b *testing.B) {
			st := openBenchNotifyStore(b, totalRows)

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				report, err := st.DeliveryAnalytics(1, 14)
				if err != nil {
					b.Fatalf("DeliveryAnalytics: %v", err)
				}
				if report.TotalSent == 0 || len(report.ByTemplate) == 0 {
					b.Fatalf("unexpected empty analytics report: %+v", report)
				}
			}
		})
	}
}
