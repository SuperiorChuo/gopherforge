package store

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/go-admin-kit/services/notify/internal/channel"
	"github.com/go-admin-kit/services/notify/internal/model"
	"gorm.io/gorm"
)

// referenceState combines the inbox and per-channel receipts of both existing and new installations.
type referenceState struct {
	messages map[uint64]uint64
	channels map[uint64]map[string]bool
}

func (r *referenceState) record(userID uint64, name string) {
	if r.channels[userID] == nil {
		r.channels[userID] = make(map[string]bool)
	}
	r.channels[userID][name] = true
}

func lookupReference(tx *gorm.DB, in BatchSendInput, ids []uint64, code string, external []string) (*referenceState, error) {
	r := &referenceState{messages: make(map[uint64]uint64), channels: make(map[uint64]map[string]bool)}
	if in.RefType == "" || in.RefID == "" {
		return r, nil
	}
	q := tx.Where("tenant_id = ? AND user_id IN ? AND ref_type = ? AND ref_id = ? AND created_at > ?", in.TenantID, ids, in.RefType, in.RefID, time.Now().Add(-24*time.Hour))
	if code != "" {
		q = q.Where("template_code = ?", code)
	}
	var messages []model.Message
	if err := q.Session(&gorm.Session{}).Select("user_id, MAX(id) AS id").Group("user_id").Limit(len(ids)).Find(&messages).Error; err != nil {
		return nil, err
	}
	for _, msg := range messages {
		r.messages[msg.UserID] = msg.ID
	}
	if len(external) == 0 {
		return r, nil
	}
	// Check outstanding work before final receipts: the delivery worker atomically
	// transitions a job into receipts, so we never miss an in-flight completion.
	var jobs []model.OutboxJob
	err := q.Session(&gorm.Session{}).Select("id, user_id, channels").FindInBatches(&jobs, createBatchSize, func(_ *gorm.DB, _ int) error {
		for _, job := range jobs {
			for _, name := range channel.ParseChannels(job.Channels) {
				r.record(job.UserID, name)
			}
		}
		return nil
	}).Error
	if err != nil {
		return nil, err
	}
	var logs []model.DeliveryLog
	if err := q.Session(&gorm.Session{}).Distinct("user_id", "channel").Where("channel IN ? AND status <> ?", external, "failed").
		Limit(len(ids) * len(external)).Find(&logs).Error; err != nil {
		return nil, err
	}
	for _, log := range logs {
		r.record(log.UserID, log.Channel)
	}
	return r, nil
}

func persistBatch(tx *gorm.DB, in BatchSendInput, ids []uint64, allowed map[uint64]bool, contacts map[uint64]channel.Contact, out *BatchSendResult) error {
	r := out.Rendered
	var external []string
	if in.ExternalAttempts > 0 {
		external = channel.ExternalChannels(r.Channels)
	}
	history, err := lookupReference(tx, in, ids, r.Code, external)
	if err != nil {
		return err
	}
	inbox := channel.Has(r.Channels, "inbox")
	var msgs []model.Message
	for _, id := range ids {
		if !allowed[id] {
			out.Rejected++
			out.RejectedUserIDs = append(out.RejectedUserIDs, id)
			continue
		}
		if inbox && history.messages[id] == 0 {
			msgs = append(msgs, model.Message{
				TenantID: in.TenantID, UserID: id, TemplateCode: r.Code,
				Title: r.Title, Content: r.Content, Link: r.Link, Type: r.Type,
				RefType: in.RefType, RefID: in.RefID,
			})
		}
	}
	if len(msgs) > 0 {
		if err := tx.CreateInBatches(&msgs, createBatchSize).Error; err != nil {
			return err
		}
	}
	newInbox := make(map[uint64]uint64, len(msgs))
	for _, m := range msgs {
		newInbox[m.UserID] = m.ID
	}
	prefs := map[uint64]UserPreferenceDTO{}
	if len(external) > 0 && !strings.EqualFold(r.Code, "ops_alert") {
		var rows []model.UserPreference
		if err := tx.Where("tenant_id = ? AND user_id IN ?", in.TenantID, ids).Limit(len(ids)).Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			prefs[row.UserID] = toPrefDTO(&row)
		}
	}
	var payload []byte
	if len(external) > 0 {
		payload, err = json.Marshal(channel.Payload{
			TenantID: in.TenantID, TemplateCode: r.Code, Params: in.Vars,
			Title: r.Title, Content: r.Content, Link: r.Link,
		})
		if err != nil {
			return err
		}
	}
	now := time.Now()
	var jobs []model.OutboxJob
	var logs []model.DeliveryLog
	for _, id := range ids {
		if !allowed[id] {
			continue
		}
		msgID := newInbox[id]
		if msgID == 0 {
			msgID = history.messages[id]
		}
		var pending []string
		newChannel := false
		for _, name := range external {
			if history.channels[id][name] {
				continue
			}
			newChannel = true
			reason := preferenceSkip(prefs[id], name, r.Type, now)
			if reason != "" {
				logs = append(logs, model.DeliveryLog{
					TenantID: in.TenantID, UserID: id, MessageID: msgID, TemplateCode: r.Code,
					Channel: name, Status: "skipped", Detail: reason, RefType: in.RefType, RefID: in.RefID,
				})
				continue
			}
			pending = append(pending, name)
		}
		contact := contacts[id]
		contact.UserID = id
		if len(pending) > 0 {
			jobs = append(jobs, model.OutboxJob{
				TenantID: in.TenantID, UserID: id, MessageID: msgID, TemplateCode: r.Code,
				RefType: in.RefType, RefID: in.RefID, Channels: strings.Join(pending, ","),
				ContactEmail: contact.Email, ContactPhone: contact.Phone, PayloadJSON: string(payload),
				Status: "pending", MaxAttempts: in.ExternalAttempts, NextAt: now,
			})
			out.Queued++
		}
		if history.messages[id] != 0 || (!inbox && len(external) > 0 && !newChannel) {
			out.Skipped++
			continue
		}
		out.Created++
		out.Recipients = append(out.Recipients, BatchRecipient{UserID: id, MessageID: newInbox[id], Contact: contact})
	}
	if len(logs) > 0 {
		if err := tx.CreateInBatches(&logs, createBatchSize).Error; err != nil {
			return err
		}
	}
	if len(jobs) > 0 {
		return tx.CreateInBatches(&jobs, createBatchSize).Error
	}
	return nil
}

func preferenceSkip(pref UserPreferenceDTO, name, typ string, now time.Time) string {
	switch {
	case slices.Contains(pref.DisabledChannels, name):
		return "user_channel_muted"
	case slices.Contains(pref.MutedTypes, strings.ToLower(strings.TrimSpace(typ))):
		return "user_type_muted"
	case IsInQuietHours(pref, now):
		return "user_dnd_quiet_hours"
	}
	return ""
}
