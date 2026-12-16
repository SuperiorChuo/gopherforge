// Package events consumes both business audit and operation logs from JetStream.
package events

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/go-admin-kit/services/audit/internal/dao/system"
	localmodel "github.com/go-admin-kit/services/audit/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/auditevents"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/natsx"
	"gorm.io/gorm"
)

const auditConsumer = "audit-service"
const operationConsumer = "audit-service-ops"

func StartConsumer(ctx context.Context, natsURL string, db *gorm.DB) (func(), error) {
	start := func(name, subject, dlq string) (func(), error) {
		persist := func(ctx context.Context, items []natsx.BatchMsg) error { return consumeLogs(ctx, db, name, items) }
		return natsx.StartConsumer(ctx, natsURL, natsx.ConsumerConfig{
			StreamName: "audit_events", Subject: subject, ConsumerName: name,
			MaxDeliver: 5, AckWait: 30 * time.Second, BatchSize: 100, DLQ: true, DLQSubject: dlq,
			ProcessFunc: func(ctx context.Context, data []byte, meta *natsx.MsgMeta) error {
				return persist(ctx, []natsx.BatchMsg{{Data: data, Meta: meta}})
			},
			BatchProcessFunc: persist,
		})
	}
	cleanup, err := start(auditConsumer, "audit.log.>", "dlq.audit.log")
	if err != nil {
		return nil, err
	}
	opsCleanup, err := start(operationConsumer, "operation.log.>", "dlq.operation.log")
	if err != nil {
		cleanup()
		return nil, err
	}
	return func() { cleanup(); opsCleanup() }, nil
}

// Receipts and the corresponding log rows commit together. A crash before the
// JetStream ACK therefore allows redelivery without creating another log row.
func consumeLogs(ctx context.Context, db *gorm.DB, consumer string, items []natsx.BatchMsg) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if item.Meta == nil || item.Meta.EventID == "" {
			return fmt.Errorf("audit: missing message identity")
		}
		if !seen[item.Meta.EventID] {
			ids = append(ids, item.Meta.EventID)
			seen[item.Meta.EventID] = true
		}
	}
	// Two consumers with overlapping batches acquire unique keys in the same order.
	sort.Strings(ids)
	table := "audit_event_receipts"
	if db.Name() == "postgres" {
		table = "public.audit_event_receipts"
	}
	values := make([]string, len(ids))
	args := make([]any, 0, len(ids)*2)
	for i, id := range ids {
		values[i] = "(?, ?)"
		args = append(args, consumer, id)
	}
	return dbscope.Worker(db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		var fresh []string
		query := "INSERT INTO " + table + " (consumer, event_id) VALUES " + strings.Join(values, ",") +
			" ON CONFLICT (consumer, event_id) DO NOTHING RETURNING event_id"
		if err := tx.Raw(query, args...).Scan(&fresh).Error; err != nil {
			return err
		}
		accepted := make(map[string]bool, len(fresh))
		for _, id := range fresh {
			accepted[id] = true
		}
		var audit []*localmodel.AuditLog
		var ops []*localmodel.OperationLog
		for _, item := range items {
			id := item.Meta.EventID
			if !accepted[id] {
				continue
			}
			delete(accepted, id)
			switch consumer {
			case auditConsumer:
				var ev auditevents.AuditEvent
				if err := json.Unmarshal(item.Data, &ev); err != nil {
					return fmt.Errorf("decode audit %s: %w", id, err)
				}
				if ev.CreatedAt.IsZero() {
					ev.CreatedAt = time.Now()
				}
				audit = append(audit, &localmodel.AuditLog{
					TenantID: ev.TenantID, ActorType: ev.ActorType, ActorID: ev.ActorID, Action: ev.Action,
					TargetType: ev.TargetType, TargetID: ev.TargetID, BeforeJSON: ev.Before,
					AfterJSON: ev.After, Summary: ev.Summary, CreatedAt: ev.CreatedAt,
				})
			case operationConsumer:
				var op localmodel.OperationLog
				if err := json.Unmarshal(item.Data, &op); err != nil {
					return fmt.Errorf("decode operation %s: %w", id, err)
				}
				ops = append(ops, &op)
			default:
				return fmt.Errorf("unknown log consumer %s", consumer)
			}
		}
		if len(audit) > 0 {
			return tx.CreateInBatches(audit, 100).Error
		}
		return system.NewOperationLogDAO(tx).CreateLogsContext(tx.Statement.Context, ops)
	})
}
