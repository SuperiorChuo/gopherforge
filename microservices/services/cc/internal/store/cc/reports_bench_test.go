package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/go-admin-kit/services/internal/testdb"
)

func seedBenchCCReportStore(b *testing.B, totalCalls int) (*Store, time.Time, time.Time) {
	b.Helper()

	db := testdb.Open(b, &Agent{}, &CCRate{}, &Call{}, &CCQcResult{}, &CCAgentStatusLog{})
	start := time.Date(2026, 7, 10, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)

	agents := []string{"1001", "1002", "1003", "1004", "1005", "1006"}
	queues := []string{"sales", "support", "vip", "billing"}
	dispositions := []string{"resolved", "callback", "escalated", "no_action", ""}

	calls := make([]Call, totalCalls)
	for i := range calls {
		callStart := start.Add(time.Duration(i%86000) * time.Second)
		answered := callStart.Add(time.Duration(3+(i%25)) * time.Second)
		dir := "inbound"
		if i%4 == 0 {
			dir = "outbound"
		}
		var answeredPtr *time.Time
		duration := 0
		if i%5 != 0 {
			answeredPtr = &answered
			duration = 30 + (i % 300)
		}
		calls[i] = Call{
			TenantID:    7,
			CallID:      fmt.Sprintf("bench-call-%06d", i+1),
			Direction:   dir,
			CreatedAt:   callStart,
			StartedAt:   &callStart,
			AnsweredAt:  answeredPtr,
			DurationSec: duration,
			AgentExt:    agents[i%len(agents)],
			Queue:       queues[i%len(queues)],
			Disposition: dispositions[i%len(dispositions)],
		}
	}
	if err := db.CreateInBatches(&calls, 200).Error; err != nil {
		b.Fatalf("seed calls: %v", err)
	}

	qcCount := totalCalls / 2
	qcs := make([]CCQcResult, qcCount)
	for i := range qcs {
		score := 85 + (i % 15)
		status := "auto"
		if i%10 == 0 {
			score = 52
			status = "appealed"
		}
		qcs[i] = CCQcResult{
			TenantID:     7,
			CallID:       fmt.Sprintf("bench-call-%06d", i+1),
			Score:        score,
			ReviewStatus: status,
			CreatedAt:    start.Add(time.Duration(i%80000) * time.Second),
		}
	}
	if err := db.CreateInBatches(&qcs, 200).Error; err != nil {
		b.Fatalf("seed qc results: %v", err)
	}

	statusCount := 320
	statusLogs := make([]CCAgentStatusLog, statusCount)
	for i := range statusLogs {
		segStart := start.Add(time.Duration(i*120) * time.Second)
		segEnd := segStart.Add(90 * time.Second)
		st := "available"
		if i%3 == 0 {
			st = "on-break"
		}
		statusLogs[i] = CCAgentStatusLog{
			TenantID:    7,
			AgentExt:    agents[i%len(agents)],
			Status:      st,
			StartedAt:   segStart,
			EndedAt:     &segEnd,
			DurationSec: 90,
		}
	}
	if err := db.CreateInBatches(&statusLogs, 160).Error; err != nil {
		b.Fatalf("seed status logs: %v", err)
	}

	return &Store{db: db}, start, end
}

func BenchmarkCCReportOverviewBoundedStreaming(b *testing.B) {
	for _, totalCalls := range []int{600, 2500} {
		b.Run(fmt.Sprintf("calls=%d", totalCalls), func(b *testing.B) {
			s, start, end := seedBenchCCReportStore(b, totalCalls)
			ctx := context.Background()

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				got, err := s.ReportOverview(ctx, 7, start, end)
				if err != nil {
					b.Fatalf("ReportOverview: %v", err)
				}
				if got.Total != totalCalls {
					b.Fatalf("Total = %d, want %d", got.Total, totalCalls)
				}
			}
		})
	}
}
