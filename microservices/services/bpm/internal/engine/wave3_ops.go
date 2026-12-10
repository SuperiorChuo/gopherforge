package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-admin-kit/services/bpm/internal/flow"
	"github.com/go-admin-kit/services/bpm/internal/form"
	"github.com/go-admin-kit/services/bpm/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
	"gorm.io/gorm"
)

func saveVars(tx *gorm.DB, inst *model.ProcessInstance, vars instVars) error {
	raw, err := json.Marshal(vars)
	if err != nil {
		return err
	}
	inst.Variables = model.JSONB(raw)
	return tx.Model(inst).Update("variables", inst.Variables).Error
}

// ApproveWithForm 同意并支持按节点 fieldPerms=editable 回写表单快照。
func (e *Engine) ApproveWithForm(tenantID, taskID, userID uint64, comment string, formUpdates map[string]any) (*Effects, error) {
	eff := &Effects{}
	err := e.db.Transaction(func(tx *gorm.DB) error {
		task, inst, err := e.lockTaskAndInstance(tx, tenantID, taskID, userID)
		if err != nil {
			return err
		}
		if task.DelegatedBy != 0 {
			return ErrTaskDelegated
		}
		sc, node, err := e.loadNode(tx, inst, task.NodeID)
		if err != nil {
			return err
		}
		if node.Type == flow.TypeStart {
			return ErrReturnStartTask
		}
		if len(formUpdates) > 0 {
			editableKeys := map[string]bool{}
			for k, p := range node.FieldPerms {
				if p == form.PermEditable {
					editableKeys[k] = true
				}
			}
			var def model.ProcessDefinition
			var fs *form.Schema
			if err := tx.Where("id = ?", inst.DefinitionID).First(&def).Error; err == nil {
				fs, _ = form.Parse(def.FormSchema)
			}
			clean, err := fs.ValidatePartialUpdates(formUpdates, editableKeys)
			if err != nil {
				return err
			}
			snap := map[string]any{}
			if len(inst.FormSnapshot) > 0 {
				_ = json.Unmarshal(inst.FormSnapshot, &snap)
			}
			changedKeys := make([]string, 0, len(clean))
			for k, v := range clean {
				snap[k] = v
				changedKeys = append(changedKeys, k)
			}
			merged, err := json.Marshal(snap)
			if err != nil {
				return err
			}
			inst.FormSnapshot = model.JSONB(merged)
			if err := tx.Model(inst).Update("form_snapshot", inst.FormSnapshot).Error; err != nil {
				return err
			}
			writeLog(tx, inst, task.NodeID, task.ID, model.ActionFormEdit, userID,
				map[string]any{"fields": changedKeys})
		}
		if err := markTask(tx, task.ID, model.TaskApproved, comment); err != nil {
			return err
		}
		eff.Instance = inst
		writeLog(tx, inst, task.NodeID, task.ID, model.ActionApprove, userID,
			map[string]any{"comment": comment})
		return e.settleApproved(tx, inst, sc, node, task, eff)
	})
	if err != nil {
		return nil, err
	}
	return eff, nil
}

// ReturnToNode 退回：支持 start（发起人）、prev（上一审批节点）、node（指定历史已执行节点）。
func (e *Engine) ReturnToNode(tenantID, taskID, userID uint64, to, targetNodeID, comment string) (*Effects, error) {
	if strings.TrimSpace(comment) == "" {
		return nil, ErrReturnComment
	}
	if to == "" && strings.TrimSpace(targetNodeID) != "" {
		to = "node"
	}
	if to != "start" && to != "prev" && to != "node" {
		return nil, ErrReturnTarget
	}
	eff := &Effects{}
	err := e.db.Transaction(func(tx *gorm.DB) error {
		task, inst, err := e.lockTaskAndInstance(tx, tenantID, taskID, userID)
		if err != nil {
			return err
		}
		if task.DelegatedBy != 0 {
			return ErrTaskDelegated
		}
		sc, node, err := e.loadNode(tx, inst, task.NodeID)
		if err != nil {
			return err
		}
		if node.Type == flow.TypeStart {
			return ErrReturnStartTask
		}
		var target *flow.Node
		switch to {
		case "prev":
			if !node.AllowBackPrev {
				return ErrBackPrevNotAllowed
			}
			target, err = prevApprovalNode(tx, inst, sc, node.ID)
			if err != nil {
				return err
			}
		case "node":
			tid := strings.TrimSpace(targetNodeID)
			if tid == "" || tid == node.ID {
				return ErrReturnNodeInvalid
			}
			target = flow.NodeByID(sc, tid)
			if target == nil || target.Type != flow.TypeApproval {
				return ErrReturnNodeInvalid
			}
			// 必须是在本实例中真实执行过的历史审批节点，禁止跳往未命中的分支
			var cnt int64
			if err := tx.Model(&model.Task{}).
				Where("instance_id = ? AND node_id = ?", inst.ID, tid).
				Count(&cnt).Error; err != nil {
				return err
			}
			if cnt == 0 {
				return ErrReturnNodeInvalid
			}
		}

		if err := markTask(tx, task.ID, model.TaskReturned, comment); err != nil {
			return err
		}
		// 退回时把当前实例所有在途 pending 任务（含并行网关兄弟分支）全部置 returned 并清理未汇合并行状态
		if err := tx.Model(&model.Task{}).
			Where("instance_id = ? AND status = ?", inst.ID, model.TaskPending).
			Update("status", model.TaskReturned).Error; err != nil {
			return err
		}
		vars := parseVars(inst.Variables)
		if len(vars.Parallel) > 0 {
			vars.Parallel = nil
			_ = saveVars(tx, inst, vars)
		}

		eff.Instance = inst
		if (to == "prev" || to == "node") && target != nil {
			action := model.ActionReturnPrev
			if to == "node" {
				action = model.ActionReturnNode
			}
			writeLog(tx, inst, task.NodeID, task.ID, action, userID,
				map[string]any{"to": to, "target_node_id": target.ID, "target_node_name": target.Name, "comment": comment})
			return e.runFrom(tx, inst, sc, target, eff)
		}
		action := model.ActionReturnStart
		detail := map[string]any{"to": to, "comment": comment}
		if to == "prev" {
			action = model.ActionReturnPrev
			detail["effective"] = "start"
		}
		writeLog(tx, inst, task.NodeID, task.ID, action, userID, detail)
		return e.createResubmitTask(tx, inst, sc, eff)
	})
	if err != nil {
		return nil, err
	}
	return eff, nil
}

// Remind 手动催办：发起人或管理员对在途实例的待办审批人发送催办提醒，5 分钟冷却防骚扰。
func (e *Engine) Remind(tenantID, instanceID, userID uint64, isAdmin bool, note string) (*model.ProcessInstance, []model.Task, error) {
	var outInst *model.ProcessInstance
	var pendingTasks []model.Task
	err := e.db.Transaction(func(tx *gorm.DB) error {
		inst, err := lockInstance(tx, instanceID, tenantID)
		if err != nil {
			return err
		}
		if !isAdmin && inst.InitiatorID != userID {
			return ErrRemindDenied
		}
		if inst.Status != model.InstRunning {
			return ErrInstanceNotRunning
		}
		vars := parseVars(inst.Variables)
		now := time.Now()
		if vars.LastRemindedAt != nil && now.Sub(*vars.LastRemindedAt) < 5*time.Minute {
			return ErrRemindCooldown
		}
		if err := tx.Where("instance_id = ? AND status = ?", inst.ID, model.TaskPending).
			Find(&pendingTasks).Error; err != nil {
			return err
		}
		vars.LastRemindedAt = &now
		if err := saveVars(tx, inst, vars); err != nil {
			return err
		}
		assignees := make([]uint64, 0, len(pendingTasks))
		for _, t := range pendingTasks {
			assignees = append(assignees, t.AssigneeID)
		}
		writeLog(tx, inst, inst.CurrentNodeID, 0, model.ActionRemind, userID,
			map[string]any{"assignees": dedupe(assignees), "comment": strings.TrimSpace(note)})
		outInst = inst
		return nil
	})
	return outInst, pendingTasks, err
}

// Resume 管理员人工恢复挂起（suspended）的流程实例：支持修补表单快照或指定兜底审批人后重新进入当前节点。
func (e *Engine) Resume(tenantID, instanceID, adminUserID uint64, formPatch map[string]any, overrideAssignees map[string][]uint64, comment string) (*Effects, error) {
	eff := &Effects{}
	err := e.db.Transaction(func(tx *gorm.DB) error {
		inst, err := lockInstance(tx, instanceID, tenantID)
		if err != nil {
			return err
		}
		if inst.Status != model.InstSuspended {
			return ErrNotSuspended
		}
		sc, err := e.loadSchema(tx, inst)
		if err != nil {
			return err
		}
		targetNode := flow.NodeByID(sc, inst.CurrentNodeID)
		if targetNode == nil {
			return fmt.Errorf("挂起节点 %s 不存在于流程定义中", inst.CurrentNodeID)
		}
		if len(formPatch) > 0 {
			snap := map[string]any{}
			if len(inst.FormSnapshot) > 0 {
				_ = json.Unmarshal(inst.FormSnapshot, &snap)
			}
			for k, v := range formPatch {
				snap[k] = v
			}
			if raw, err := json.Marshal(snap); err == nil {
				inst.FormSnapshot = model.JSONB(raw)
			}
		}
		vars := parseVars(inst.Variables)
		for nodeID, uids := range overrideAssignees {
			if clean := dedupe(uids); len(clean) > 0 {
				vars.SelectedAssignees[nodeID] = clean
			}
		}
		if err := saveVars(tx, inst, vars); err != nil {
			return err
		}
		inst.Status = model.InstRunning
		if err := tx.Model(inst).Updates(map[string]any{
			"status":        model.InstRunning,
			"form_snapshot": inst.FormSnapshot,
		}).Error; err != nil {
			return err
		}
		eff.Instance = inst
		writeLog(tx, inst, targetNode.ID, 0, model.ActionResume, adminUserID,
			map[string]any{"comment": strings.TrimSpace(comment), "resumed_node": targetNode.ID})

		// 若管理员显式指定了该挂起审批节点的处理人，直接展开任务避免再次落入空审批人循环
		if targetNode.Type == flow.TypeApproval {
			if override := dedupe(overrideAssignees[targetNode.ID]); len(override) > 0 {
				mode := targetNode.EffectiveMultiMode()
				users := override
				if mode == flow.MultiSeq && len(users) > 1 {
					users = users[:1]
				}
				round, err := nodeNextRound(tx, inst.ID, targetNode.ID)
				if err != nil {
					return err
				}
				timeoutAt := nodeTimeoutAt(targetNode)
				for _, uid := range users {
					t := model.Task{
						TenantID: inst.TenantID, InstanceID: inst.ID,
						NodeID: targetNode.ID, NodeName: targetNode.Name, Round: round,
						AssigneeID: uid, MultiMode: mode, Status: model.TaskPending,
						TimeoutAt: timeoutAt,
					}
					if err := tx.Create(&t).Error; err != nil {
						return err
					}
					eff.NewTasks = append(eff.NewTasks, t)
				}
				return nil
			}
		}
		return e.runFrom(tx, inst, sc, targetNode, eff)
	})
	if err != nil {
		return nil, err
	}
	return eff, nil
}

// execWebhookNode 执行自动化 Webhook 节点（经 webhookx SSRF 防护校验）。
func (e *Engine) execWebhookNode(tx *gorm.DB, inst *model.ProcessInstance, node *flow.Node) error {
	if node.Webhook == nil || strings.TrimSpace(node.Webhook.URL) == "" {
		return fmt.Errorf("webhook url 为空")
	}
	timeout := time.Duration(node.Webhook.TimeoutSec) * time.Second
	if timeout <= 0 || timeout > 30*time.Second {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if _, err := webhookx.ValidateEndpoint(ctx, node.Webhook.URL, e.WebhookPolicy); err != nil {
		return fmt.Errorf("webhook 目标地址被安全策略拦截: %w", err)
	}
	method := strings.ToUpper(strings.TrimSpace(node.Webhook.Method))
	if method == "" {
		method = http.MethodPost
	}

	var bodyReader io.Reader
	if method != http.MethodGet {
		if tpl := strings.TrimSpace(node.Webhook.BodyTemplate); tpl != "" {
			r := strings.NewReplacer(
				"{{instance_id}}", strconv.FormatUint(inst.ID, 10),
				"{{title}}", inst.Title,
				"{{biz_type}}", inst.BizType,
				"{{biz_id}}", inst.BizID,
				"{{node_id}}", node.ID,
			)
			bodyReader = strings.NewReader(r.Replace(tpl))
		} else {
			payload, _ := json.Marshal(map[string]any{
				"instance_id":   inst.ID,
				"definition_key": inst.DefinitionKey,
				"title":         inst.Title,
				"biz_type":      inst.BizType,
				"biz_id":        inst.BizID,
				"node_id":       node.ID,
				"form_snapshot": json.RawMessage(inst.FormSnapshot),
			})
			bodyReader = bytes.NewReader(payload)
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, node.Webhook.URL, bodyReader)
	if err != nil {
		return err
	}
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range node.Webhook.Headers {
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := webhookx.NewClient(e.WebhookPolicy, timeout).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	snippet := strings.TrimSpace(string(rawBody))
	if len(snippet) > 300 {
		snippet = snippet[:300]
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
	}
	vars := parseVars(inst.Variables)
	if vars.AutoOutputs == nil {
		vars.AutoOutputs = map[string]any{}
	}
	vars.AutoOutputs[node.ID] = map[string]any{
		"status_code": resp.StatusCode,
		"response":    snippet,
	}
	_ = saveVars(tx, inst, vars)
	writeLog(tx, inst, node.ID, 0, model.ActionWebhook, 0, map[string]any{
		"url":         node.Webhook.URL,
		"method":      method,
		"status_code": resp.StatusCode,
		"response":    snippet,
	})
	return nil
}

// execAIReviewNode 执行 AI 审查自动化节点：调用配置的 OpenAI 兼容端点对表单快照做风险预审，
// 未配置时平滑降级记档并放行，绝不阻塞审批流。
func (e *Engine) execAIReviewNode(tx *gorm.DB, inst *model.ProcessInstance, node *flow.Node) error {
	cfg := node.AIReview
	if cfg == nil {
		return nil
	}
	baseURL := strings.TrimRight(strings.TrimSpace(e.AIAPIBase), "/")
	if baseURL == "" {
		writeLog(tx, inst, node.ID, 0, model.ActionAIReview, 0, map[string]any{
			"decision": "skipped",
			"summary":  "未配置 AI 服务地址，已自动放行供后续审批人参考",
		})
		return nil
	}
	endpoint := baseURL
	if !strings.HasSuffix(endpoint, "/chat/completions") {
		if strings.HasSuffix(endpoint, "/v1") {
			endpoint += "/chat/completions"
		} else {
			endpoint += "/v1/chat/completions"
		}
	}
	modelName := strings.TrimSpace(cfg.Model)
	if modelName == "" {
		modelName = strings.TrimSpace(e.AIModel)
	}
	if modelName == "" {
		modelName = "gpt-4o-mini"
	}
	reqBody, _ := json.Marshal(map[string]any{
		"model":       modelName,
		"temperature": 0.1,
		"messages": []map[string]string{
			{"role": "system", "content": "你是企业审批流程 AI 初审助手。请简洁输出中文审查建议（不超过 200 字），并明确指出是否存在明显合规/金额/缺失风险。"},
			{"role": "user", "content": fmt.Sprintf("审批标题：%s\n审查要求：%s\n表单快照：%s", inst.Title, cfg.Prompt, string(inst.FormSnapshot))},
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if tok := strings.TrimSpace(e.AIInternalToken); tok != "" {
		httpReq.Header.Set("Authorization", "Bearer "+tok)
		httpReq.Header.Set("X-Internal-Token", tok)
	}
	resp, err := (&http.Client{Timeout: 16 * time.Second}).Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("AI review HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || len(parsed.Choices) == 0 {
		return fmt.Errorf("AI review response invalid")
	}
	summary := strings.TrimSpace(parsed.Choices[0].Message.Content)
	vars := parseVars(inst.Variables)
	if vars.AutoOutputs == nil {
		vars.AutoOutputs = map[string]any{}
	}
	vars.AutoOutputs[node.ID] = map[string]any{
		"model":   modelName,
		"summary": summary,
	}
	_ = saveVars(tx, inst, vars)
	writeLog(tx, inst, node.ID, 0, model.ActionAIReview, 0, map[string]any{
		"model":   modelName,
		"summary": summary,
	})
	return nil
}
