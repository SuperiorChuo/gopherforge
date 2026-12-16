package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openBenchIMStore(b *testing.B, convCount, msgsPerConv int) (*Store, []uint64) {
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

	s, err := NewWithDB(db)
	if err != nil {
		b.Fatalf("NewWithDB: %v", err)
	}

	now := time.Now().Truncate(time.Second)
	visitors := make([]model.Visitor, convCount)
	for i := range visitors {
		visitors[i] = model.Visitor{
			SiteID:      1,
			GuestKey:    fmt.Sprintf("bench-guest-%05d", i+1),
			DisplayName: fmt.Sprintf("Visitor %d", i+1),
			LastSeenAt:  now,
			CreatedAt:   now,
		}
	}
	if err := db.CreateInBatches(&visitors, 200).Error; err != nil {
		b.Fatalf("seed visitors: %v", err)
	}

	convs := make([]model.Conversation, convCount)
	for i := range convs {
		status := "assigned"
		agentID := uint64(10 + (i % 8))
		var agentPtr *uint64
		if i%4 == 0 {
			status = "queued"
		} else {
			agentPtr = &agentID
		}
		convs[i] = model.Conversation{
			PublicID:    uuid.New(),
			TenantID:    1,
			SiteID:      1,
			Channel:     "h5",
			VisitorID:   visitors[i].ID,
			AgentUserID: agentPtr,
			Status:      status,
			LastSeq:     int64(msgsPerConv),
			CreatedAt:   now.Add(-time.Duration(i%24) * time.Hour),
			UpdatedAt:   now,
		}
	}
	if err := db.CreateInBatches(&convs, 200).Error; err != nil {
		b.Fatalf("seed conversations: %v", err)
	}

	convIDs := make([]uint64, convCount)
	msgs := make([]model.Message, 0, convCount*msgsPerConv)
	for i, c := range convs {
		convIDs[i] = c.ID
		waiting := i%2 == 0
		for seq := 1; seq <= msgsPerConv; seq++ {
			sender := "visitor"
			vis := "public"
			msgType := "text"
			if seq == msgsPerConv && !waiting {
				sender = "agent"
			} else if seq%4 == 0 && seq < msgsPerConv {
				sender = "agent"
			} else if seq == msgsPerConv-1 {
				sender = "agent"
				vis = "internal"
			}
			msgs = append(msgs, model.Message{
				ConversationID: c.ID,
				SenderType:     sender,
				MsgType:        msgType,
				Content:        `{"text":"benchmark message payload"}`,
				Visibility:     vis,
				Seq:            int64(seq),
				CreatedAt:      now.Add(-time.Duration(msgsPerConv-seq) * time.Minute),
			})
		}
	}
	if err := db.CreateInBatches(&msgs, 400).Error; err != nil {
		b.Fatalf("seed messages: %v", err)
	}
	return s, convIDs
}

func BenchmarkIMLastVisitorWaitingTimes(b *testing.B) {
	for _, spec := range []struct {
		convs int
		msgs  int
	}{
		{convs: 50, msgs: 20},
		{convs: 200, msgs: 25},
	} {
		name := fmt.Sprintf("convs=%d_msgs=%d", spec.convs, spec.msgs)
		b.Run(name, func(b *testing.B) {
			s, convIDs := openBenchIMStore(b, spec.convs, spec.msgs)
			wantWaiting := (spec.convs + 1) / 2

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				got, err := s.LastVisitorWaitingTimes(convIDs)
				if err != nil {
					b.Fatalf("LastVisitorWaitingTimes: %v", err)
				}
				if len(got) != wantWaiting {
					b.Fatalf("waiting count = %d, want %d", len(got), wantWaiting)
				}
			}
		})
	}
}
