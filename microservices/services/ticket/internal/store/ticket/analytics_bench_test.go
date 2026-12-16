package store

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/ticket/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openBenchTicketStore(b *testing.B, totalRows int) *Store {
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

	st, err := NewWithDB(db)
	if err != nil {
		b.Fatalf("NewWithDB: %v", err)
	}

	now := time.Now().Truncate(time.Second)
	priorities := []string{model.PriorityLow, model.PriorityNormal, model.PriorityHigh, model.PriorityUrgent}
	sources := []string{model.SourceIM, model.SourceCall, model.SourceManual, model.SourceOther}
	categories := []string{"billing", "technical", "account", "onboarding", ""}
	tagCombos := []string{
		model.EncodeTagsJSON([]string{"vip", "billing"}),
		model.EncodeTagsJSON([]string{"vip", "urgent"}),
		model.EncodeTagsJSON([]string{"network", "sla"}),
		model.EncodeTagsJSON([]string{"account"}),
		"[]",
	}
	wideDesc := strings.Repeat("ticket-body-segment ", 24)

	rows := make([]model.Ticket, totalRows)
	for i := range rows {
		tenantID := uint64(1)
		if i%5 == 0 {
			tenantID = 2
		}
		ageHours := time.Duration(i%(28*24)) * time.Hour
		created := now.Add(-ageHours - time.Hour)
		frtDue := created.Add(30 * time.Minute)
		dueAt := created.Add(4 * time.Hour)

		tk := model.Ticket{
			TenantID:           tenantID,
			TicketNo:           fmt.Sprintf("TK-BENCH-%06d", i+1),
			Title:              fmt.Sprintf("Benchmark ticket %d", i+1),
			Description:        wideDesc,
			Priority:           priorities[i%len(priorities)],
			Source:             sources[i%len(sources)],
			Category:           categories[i%len(categories)],
			CreatorUserID:      uint64(1 + (i % 50)),
			AssigneeUserID:     uint64(10 + (i % 12)),
			TagsJSON:           tagCombos[i%len(tagCombos)],
			CreatedAt:          created,
			FirstResponseDueAt: &frtDue,
			DueAt:              &dueAt,
		}

		switch i % 4 {
		case 0:
			tk.Status = model.StatusResolved
			frt := created.Add(time.Duration(10+(i%35)) * time.Minute)
			res := created.Add(time.Duration(45+(i%180)) * time.Minute)
			score := int16(3 + (i % 3))
			tk.FirstResponseAt = &frt
			tk.ResolvedAt = &res
			tk.RatingScore = &score
			tk.RatedAt = &res
		case 1:
			tk.Status = model.StatusClosed
			frt := created.Add(time.Duration(15+(i%45)) * time.Minute)
			res := created.Add(time.Duration(90+(i%240)) * time.Minute)
			closed := res.Add(30 * time.Minute)
			score := int16(1 + (i % 5))
			tk.FirstResponseAt = &frt
			tk.ResolvedAt = &res
			tk.ClosedAt = &closed
			tk.RatingScore = &score
			tk.RatedAt = &closed
			if i%8 == 1 {
				esc := created.Add(2 * time.Hour)
				tk.EscalatedAt = &esc
			}
		case 2:
			tk.Status = model.StatusOpen
			pastDue := now.Add(-15 * time.Minute)
			tk.DueAt = &pastDue
		default:
			tk.Status = model.StatusInProgress
			frt := created.Add(12 * time.Minute)
			tk.FirstResponseAt = &frt
		}
		rows[i] = tk
	}

	if err := st.DB().CreateInBatches(&rows, 200).Error; err != nil {
		b.Fatalf("seed tickets: %v", err)
	}
	return st
}

func BenchmarkTicketAnalyticsSQLPushdown(b *testing.B) {
	for _, totalRows := range []int{200, 2000} {
		b.Run(fmt.Sprintf("rows=%d", totalRows), func(b *testing.B) {
			st := openBenchTicketStore(b, totalRows)

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				an, err := st.Analytics(1, 30)
				if err != nil {
					b.Fatalf("Analytics: %v", err)
				}
				if an.TotalCreated == 0 {
					b.Fatal("expected non-zero TotalCreated")
				}
			}
		})
	}
}
