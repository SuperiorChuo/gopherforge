package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-admin-kit/services/bpm/internal/flow"
	"github.com/go-admin-kit/services/bpm/internal/form"
	"github.com/go-admin-kit/services/bpm/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/observability"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
	"gorm.io/gorm"
)

var (
	autoTokenSeq          atomic.Uint64
	bpmAIReviewHTTPClient = &http.Client{
		Timeout:   16 * time.Second,
		Transport: observability.WrapHTTPTransport(nil),
	}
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
	err := dbscope.Tenant(e.db, tenantID).Transaction(func(tx *gorm.DB) error {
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
	if err := e.drainPendingAuto(eff); err != nil {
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
	err := dbscope.Tenant(e.db, tenantID).Transaction(func(tx *gorm.DB) error {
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
		if len(vars.Parallel) > 0 || len(vars.PendingAuto) > 0 {
			vars.Parallel = nil
			vars.PendingAuto = nil
			if err := saveVars(tx, inst, vars); err != nil {
				return err
			}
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
	if err := e.drainPendingAuto(eff); err != nil {
		return nil, err
	}
	return eff, nil
}

// Remind 手动催办：发起人或管理员对在途实例的待办审批人发送催办提醒，5 分钟冷却防骚扰。
func (e *Engine) Remind(tenantID, instanceID, userID uint64, isAdmin bool, note string) (*model.ProcessInstance, []model.Task, error) {
	var outInst *model.ProcessInstance
	var pendingTasks []model.Task
	err := dbscope.Tenant(e.db, tenantID).Transaction(func(tx *gorm.DB) error {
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
	err := dbscope.Tenant(e.db, tenantID).Transaction(func(tx *gorm.DB) error {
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
	if err := e.drainPendingAuto(eff); err != nil {
		return nil, err
	}
	return eff, nil
}

type webhookOutcome struct {
	URL        string
	Method     string
	StatusCode int
	Snippet    string
}

type aiReviewOutcome struct {
	Model   string
	Summary string
}

func newAutoNodeToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("auto-%d-%d", time.Now().UnixNano(), autoTokenSeq.Add(1))
}

// enqueuePendingAuto 在当前事务内记录自动化节点待执行凭证并更新游标，
// 让当前事务尽快提交释放连接与 FOR UPDATE 行锁；外部 HTTP/LLM 调用推迟到事务外执行。
func (e *Engine) enqueuePendingAuto(tx *gorm.DB, inst *model.ProcessInstance, node *flow.Node, eff *Effects) error {
	token := newAutoNodeToken()
	vars := parseVars(inst.Variables)
	vars.PendingAuto = append(vars.PendingAuto, pendingAutoNode{
		Token:     token,
		NodeID:    node.ID,
		NodeType:  node.Type,
		ClaimedAt: time.Now(),
	})
	if err := saveVars(tx, inst, vars); err != nil {
		return err
	}
	inst.CurrentNodeID = node.ID
	if err := tx.Model(inst).Update("current_node_id", node.ID).Error; err != nil {
		return err
	}
	snapshotCopy := make(model.JSONB, len(inst.FormSnapshot))
	copy(snapshotCopy, inst.FormSnapshot)
	eff.pendingAuto = append(eff.pendingAuto, pendingAutoWork{
		Token:         token,
		TenantID:      inst.TenantID,
		InstanceID:    inst.ID,
		DefinitionKey: inst.DefinitionKey,
		Title:         inst.Title,
		BizType:       inst.BizType,
		BizID:         inst.BizID,
		FormSnapshot:  snapshotCopy,
		Node:          node,
	})
	return nil
}

// drainPendingAuto 在任何 DB 事务之外依次执行所有已登记的自动化节点外部调用，
// 每次调用完成后开启独立短事务（FOR UPDATE）幂等校验凭证、写日志并继续推进。
func (e *Engine) drainPendingAuto(eff *Effects) error {
	if eff == nil || len(eff.pendingAuto) == 0 {
		return nil
	}
	for steps := 0; len(eff.pendingAuto) > 0; steps++ {
		if steps >= flow.MaxNodes {
			eff.pendingAuto = nil
			return errors.New("自动化节点推进步数超限，疑似定义异常")
		}
		if eff.Instance != nil && eff.Instance.Status != model.InstRunning {
			eff.pendingAuto = nil
			return nil
		}
		work := eff.pendingAuto[0]
		eff.pendingAuto = eff.pendingAuto[1:]

		switch work.Node.Type {
		case flow.TypeWebhook:
			res, callErr := e.invokeWebhook(work)
			if err := e.settleWebhookNode(work, res, callErr, eff); err != nil {
				eff.pendingAuto = nil
				return err
			}
		case flow.TypeAIReview:
			res, callErr := e.invokeAIReview(work)
			if err := e.settleAIReviewNode(work, res, callErr, eff); err != nil {
				eff.pendingAuto = nil
				return err
			}
		default:
			eff.pendingAuto = nil
			return fmt.Errorf("不支持异步执行的自动化节点类型: %s", work.Node.Type)
		}
	}
	return nil
}

func consumePendingAutoToken(vars *instVars, token string) bool {
	for i, item := range vars.PendingAuto {
		if item.Token == token {
			vars.PendingAuto = append(vars.PendingAuto[:i], vars.PendingAuto[i+1:]...)
			return true
		}
	}
	return false
}

func (e *Engine) settleWebhookNode(work pendingAutoWork, res *webhookOutcome, callErr error, eff *Effects) error {
	prevPending := len(eff.pendingAuto)
	err := dbscope.Tenant(e.db, work.TenantID).Transaction(func(tx *gorm.DB) error {
		inst, err := lockInstance(tx, work.InstanceID, work.TenantID)
		if err != nil {
			return err
		}
		eff.Instance = inst
		vars := parseVars(inst.Variables)
		if !consumePendingAutoToken(&vars, work.Token) {
			return nil // 已被其他并发动作清理或幂等落库，避免重复推进
		}
		if inst.Status != model.InstRunning {
			return saveVars(tx, inst, vars)
		}
		sc, node, err := e.loadNode(tx, inst, work.Node.ID)
		if err != nil {
			return err
		}
		if callErr != nil {
			if err := saveVars(tx, inst, vars); err != nil {
				return err
			}
			if node.Webhook != nil && node.Webhook.OnError == "continue" {
				writeLog(tx, inst, node.ID, 0, model.ActionWebhook, 0,
					map[string]any{"status": "error_continued", "error": callErr.Error()})
				return e.advanceFrom(tx, inst, sc, node, eff)
			}
			return e.suspend(tx, inst, node.ID, "Webhook 自动化节点执行失败，实例挂起待处理",
				map[string]any{"error": callErr.Error()})
		}
		if vars.AutoOutputs == nil {
			vars.AutoOutputs = map[string]any{}
		}
		vars.AutoOutputs[node.ID] = map[string]any{
			"status_code": res.StatusCode,
			"response":    res.Snippet,
		}
		if err := saveVars(tx, inst, vars); err != nil {
			return err
		}
		writeLog(tx, inst, node.ID, 0, model.ActionWebhook, 0, map[string]any{
			"url":         res.URL,
			"method":      res.Method,
			"status_code": res.StatusCode,
			"response":    res.Snippet,
		})
		return e.advanceFrom(tx, inst, sc, node, eff)
	})
	if err != nil {
		eff.pendingAuto = eff.pendingAuto[:prevPending]
		return err
	}
	return nil
}

func (e *Engine) settleAIReviewNode(work pendingAutoWork, res *aiReviewOutcome, callErr error, eff *Effects) error {
	prevPending := len(eff.pendingAuto)
	err := dbscope.Tenant(e.db, work.TenantID).Transaction(func(tx *gorm.DB) error {
		inst, err := lockInstance(tx, work.InstanceID, work.TenantID)
		if err != nil {
			return err
		}
		eff.Instance = inst
		vars := parseVars(inst.Variables)
		if !consumePendingAutoToken(&vars, work.Token) {
			return nil // 已被其他并发动作清理或幂等落库
		}
		if inst.Status != model.InstRunning {
			return saveVars(tx, inst, vars)
		}
		sc, node, err := e.loadNode(tx, inst, work.Node.ID)
		if err != nil {
			return err
		}
		if callErr != nil {
			if err := saveVars(tx, inst, vars); err != nil {
				return err
			}
			if node.AIReview != nil && node.AIReview.OnError == "suspend" {
				return e.suspend(tx, inst, node.ID, "AI 审查节点执行失败，实例挂起待处理",
					map[string]any{"error": callErr.Error()})
			}
			writeLog(tx, inst, node.ID, 0, model.ActionAIReview, 0,
				map[string]any{"status": "fallback_continued", "error": callErr.Error()})
			return e.advanceFrom(tx, inst, sc, node, eff)
		}
		if vars.AutoOutputs == nil {
			vars.AutoOutputs = map[string]any{}
		}
		vars.AutoOutputs[node.ID] = map[string]any{
			"model":   res.Model,
			"summary": res.Summary,
		}
		if err := saveVars(tx, inst, vars); err != nil {
			return err
		}
		writeLog(tx, inst, node.ID, 0, model.ActionAIReview, 0, map[string]any{
			"model":   res.Model,
			"summary": res.Summary,
		})
		return e.advanceFrom(tx, inst, sc, node, eff)
	})
	if err != nil {
		eff.pendingAuto = eff.pendingAuto[:prevPending]
		return err
	}
	return nil
}

// invokeWebhook 在 DB 事务之外执行自动化 Webhook 节点（经 webhookx SSRF 防护校验，带严格超时）。
func (e *Engine) invokeWebhook(work pendingAutoWork) (*webhookOutcome, error) {
	node := work.Node
	if node == nil || node.Webhook == nil || strings.TrimSpace(node.Webhook.URL) == "" {
		return nil, fmt.Errorf("webhook url 为空")
	}
	timeout := time.Duration(node.Webhook.TimeoutSec) * time.Second
	if timeout <= 0 || timeout > 30*time.Second {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if _, err := webhookx.ValidateEndpoint(ctx, node.Webhook.URL, e.WebhookPolicy); err != nil {
		return nil, fmt.Errorf("webhook 目标地址被安全策略拦截: %w", err)
	}
	method := strings.ToUpper(strings.TrimSpace(node.Webhook.Method))
	if method == "" {
		method = http.MethodPost
	}

	var bodyReader io.Reader
	if method != http.MethodGet {
		if tpl := strings.TrimSpace(node.Webhook.BodyTemplate); tpl != "" {
			r := strings.NewReplacer(
				"{{instance_id}}", strconv.FormatUint(work.InstanceID, 10),
				"{{title}}", work.Title,
				"{{biz_type}}", work.BizType,
				"{{biz_id}}", work.BizID,
				"{{node_id}}", node.ID,
			)
			bodyReader = strings.NewReader(r.Replace(tpl))
		} else {
			payload, _ := json.Marshal(map[string]any{
				"instance_id":    work.InstanceID,
				"definition_key": work.DefinitionKey,
				"title":          work.Title,
				"biz_type":       work.BizType,
				"biz_id":         work.BizID,
				"node_id":        node.ID,
				"form_snapshot":  json.RawMessage(work.FormSnapshot),
			})
			bodyReader = bytes.NewReader(payload)
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, node.Webhook.URL, bodyReader)
	if err != nil {
		return nil, err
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
		return nil, err
	}
	defer resp.Body.Close()
	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	snippet := strings.TrimSpace(string(rawBody))
	if len(snippet) > 300 {
		snippet = snippet[:300]
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
	}
	return &webhookOutcome{
		URL:        node.Webhook.URL,
		Method:     method,
		StatusCode: resp.StatusCode,
		Snippet:    snippet,
	}, nil
}

// invokeAIReview 在 DB 事务之外执行 AI 审查自动化节点：
// 当 AIAPIBase 指向平台内部 ai-service（未显式指定 /v1 或 /chat/completions 后缀）时，
// 统一走 ai-service 的 /api/v1/ai/internal/bot/complete 走 Model Fabric（多供应商故障转移 + 计量审计）；
// 若显式配置外部 OpenAI 兼容端点（/v1 或 /chat/completions）或内部端点返回 404/405，则回退 /v1/chat/completions。
func (e *Engine) invokeAIReview(work pendingAutoWork) (*aiReviewOutcome, error) {
	node := work.Node
	if node == nil || node.AIReview == nil {
		return &aiReviewOutcome{}, nil
	}
	cfg := node.AIReview
	baseURL := strings.TrimRight(strings.TrimSpace(e.AIAPIBase), "/")
	modelName := strings.TrimSpace(cfg.Model)
	if modelName == "" {
		modelName = strings.TrimSpace(e.AIModel)
	}
	systemPrompt := "你是企业审批流程 AI 初审助手。请简洁输出中文审查建议（不超过 200 字），并明确指出是否存在明显合规/金额/缺失风险。"
	userPrompt := fmt.Sprintf("审批标题：%s\n审查要求：%s\n表单快照：%s", work.Title, cfg.Prompt, string(work.FormSnapshot))

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	lowerBase := strings.ToLower(baseURL)
	explicitOpenAI := strings.HasSuffix(lowerBase, "/chat/completions") || strings.HasSuffix(lowerBase, "/v1")
	if !explicitOpenAI {
		outcome, fallback, err := e.callInternalBotAIReview(ctx, baseURL, work.TenantID, modelName, systemPrompt, userPrompt)
		if err == nil {
			return outcome, nil
		}
		if !fallback {
			return nil, err
		}
	}
	return e.callOpenAICompatAIReview(ctx, baseURL, modelName, systemPrompt, userPrompt)
}

func (e *Engine) callInternalBotAIReview(
	ctx context.Context,
	baseURL string,
	tenantID uint64,
	modelName string,
	systemPrompt string,
	userPrompt string,
) (*aiReviewOutcome, bool, error) {
	endpoint := baseURL
	if !strings.HasSuffix(strings.ToLower(endpoint), "/api/v1/ai/internal/bot/complete") {
		endpoint += "/api/v1/ai/internal/bot/complete"
	}
	temp := 0.1
	payload := map[string]any{
		"tenant_id":   tenantID,
		"model":       modelName,
		"system":      systemPrompt,
		"stream":      false,
		"temperature": temp,
		"messages": []map[string]string{
			{"role": "user", "content": userPrompt},
		},
	}
	reqBody, _ := json.Marshal(payload)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return nil, false, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if tok := strings.TrimSpace(e.AIInternalToken); tok != "" {
		httpReq.Header.Set("X-Internal-Token", tok)
	}
	if tenantID > 0 {
		httpReq.Header.Set("X-Auth-Tenant-ID", strconv.FormatUint(tenantID, 10))
	}
	resp, err := bpmAIReviewHTTPClient.Do(httpReq)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return nil, true, fmt.Errorf("AI internal bot endpoint unavailable: HTTP %d", resp.StatusCode)
	}
	if resp.StatusCode >= 300 {
		return nil, false, fmt.Errorf("AI review HTTP %d", resp.StatusCode)
	}
	return parseAIReviewResponse(raw, modelName)
}

func (e *Engine) callOpenAICompatAIReview(
	ctx context.Context,
	baseURL string,
	modelName string,
	systemPrompt string,
	userPrompt string,
) (*aiReviewOutcome, error) {
	endpoint := baseURL
	if !strings.HasSuffix(strings.ToLower(endpoint), "/chat/completions") {
		if strings.HasSuffix(strings.ToLower(endpoint), "/v1") {
			endpoint += "/chat/completions"
		} else {
			endpoint += "/v1/chat/completions"
		}
	}
	if modelName == "" {
		modelName = "gpt-4o-mini"
	}
	reqBody, _ := json.Marshal(map[string]any{
		"model":       modelName,
		"temperature": 0.1,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
	})
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if tok := strings.TrimSpace(e.AIInternalToken); tok != "" {
		httpReq.Header.Set("Authorization", "Bearer "+tok)
		httpReq.Header.Set("X-Internal-Token", tok)
	}
	resp, err := bpmAIReviewHTTPClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("AI review HTTP %d", resp.StatusCode)
	}
	outcome, _, err := parseAIReviewResponse(raw, modelName)
	return outcome, err
}

func parseAIReviewResponse(raw []byte, fallbackModel string) (*aiReviewOutcome, bool, error) {
	var internalResp struct {
		Code int `json:"code"`
		Data *struct {
			Content string `json:"content"`
			Model   string `json:"model"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &internalResp); err == nil && internalResp.Data != nil && strings.TrimSpace(internalResp.Data.Content) != "" {
		modelUsed := strings.TrimSpace(internalResp.Data.Model)
		if modelUsed == "" {
			modelUsed = fallbackModel
		}
		if modelUsed == "" {
			modelUsed = "default"
		}
		return &aiReviewOutcome{
			Model:   modelUsed,
			Summary: strings.TrimSpace(internalResp.Data.Content),
		}, false, nil
	}
	var oaiResp struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &oaiResp); err == nil && len(oaiResp.Choices) > 0 {
		modelUsed := strings.TrimSpace(oaiResp.Model)
		if modelUsed == "" {
			modelUsed = fallbackModel
		}
		if modelUsed == "" {
			modelUsed = "gpt-4o-mini"
		}
		return &aiReviewOutcome{
			Model:   modelUsed,
			Summary: strings.TrimSpace(oaiResp.Choices[0].Message.Content),
		}, false, nil
	}
	return nil, false, fmt.Errorf("AI review response invalid")
}
