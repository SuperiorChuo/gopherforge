package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/bot"
	"github.com/go-admin-kit/services/im/internal/kbclient"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/storage"
	"github.com/go-admin-kit/services/im/internal/store/im"
	"github.com/go-admin-kit/services/shared/pkg/notifyclient"
	"github.com/google/uuid"
)

const (
	// 2 MiB raw cap (~2.67 MiB base64) to protect 256M containers from OOM under concurrent Vision uploads.
	maxBotVisionImageBytes   = 2 << 20
	maxBotVisionDataURIBytes = (maxBotVisionImageBytes+2)/3*4 + 64
)

type transferHumanReq struct {
	Reason string `json:"reason"`
}

// POST /api/v1/im/conversations/:public_id/transfer_human（转人工）
func (s *Server) TransferHuman(c *gin.Context) {
	guest, ok := s.requireGuest(c)
	if !ok {
		return
	}
	conv, err := s.Store.GetConversationByPublicID(c.Param("public_id"))
	if err != nil {
		Fail(c, http.StatusNotFound, "conversation not found")
		return
	}
	if conv.VisitorID != guest.VisitorID {
		Fail(c, http.StatusForbidden, "not your conversation")
		return
	}
	var req transferHumanReq
	_ = c.ShouldBindJSON(&req)
	reason := req.Reason
	if reason == "" {
		reason = "visitor"
	}
	if err := s.Store.TransferToHuman(conv, reason); err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if refreshed, err := s.Store.GetConversationByPublicID(conv.PublicID.String()); err == nil {
		conv = refreshed
	}
	// 通知访客与坐席（增量 patch + 技能组队列定向推送）
	s.publishConversationPatchToAllParties(conv, true)
	s.publishQueueUpdated(conv.TenantID, conv.SkillGroupID)
	s.pushTransferInbox(conv, reason)
	// 向访客推送一条简短的 bot/系统提示
	note := &model.Message{
		ConversationID: conv.ID,
		SenderType:     "bot",
		MsgType:        "text",
		Content:        store.JSONText(map[string]any{"text": "已为您转接人工客服，请稍候…"}),
	}
	if err := s.writePipeline().PersistMessage(c.Request.Context(), conv, note); err == nil {
		s.edgePublisher().PublishConv(conv.PublicID.String(), gin.H{
			"type": "message.new",
			"payload": gin.H{
				"message":                note,
				"conversation_public_id": conv.PublicID.String(),
			},
		})
	}
	OK(c, conv)
}

// pushTransferInbox 给在线/忙碌坐席写站内信（notify-service）；失败只打日志不挡主流程。
func (s *Server) pushTransferInbox(conv *model.Conversation, reason string) {
	if s.Notify == nil || !s.Notify.Enabled() || conv == nil {
		return
	}
	// 只推给本会话所属租户的坐席（原来是全平台在线坐席）
	agents, err := s.Store.ListPresence(conv.TenantID, "online", "busy")
	if err != nil || len(agents) == 0 {
		return
	}
	ids := make([]uint64, 0, len(agents))
	for _, a := range agents {
		if a.AgentUserID > 0 {
			ids = append(ids, a.AgentUserID)
		}
	}
	if len(ids) == 0 {
		return
	}
	if reason == "" {
		reason = "transfer"
	}
	publicID := conv.PublicID.String()
	sem := s.notifySemaphore()
	if !acquireSem(sem, 0) {
		log.Printf("im transfer notify saturated (cap=%d), dropping notification for conv=%s", cap(sem), publicID)
		return
	}
	go func() {
		defer func() { <-sem }()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := s.Notify.Send(ctx, notifyclient.SendInput{
			TenantID:     conv.TenantID,
			UserIDs:      ids,
			TemplateCode: "im.transfer_human",
			Type:         "im",
			RefType:      "im_conversation",
			RefID:        publicID,
			Vars: map[string]string{
				"public_id": publicID,
				"reason":    reason,
			},
		})
		if err != nil {
			log.Printf("im transfer notify: %v", err)
		}
	}()
}

// POST /api/v1/im/agent/conversations/:public_id/summary（生成会话小结）
func (s *Server) AgentSummary(c *gin.Context) {
	agent, ok := s.requireAgent(c)
	if !ok {
		return
	}
	conv, ok := s.requireAgentConversation(c, agent)
	if !ok {
		return
	}
	summary, err := s.generateSummary(c.Request.Context(), conv)
	if err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.Store.SaveSummary(conv, summary); err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.Store.AppendSystemEvent(conv.ID, "summary", map[string]any{"summary": summary})
	if refreshed, err := s.Store.GetConversationByPublicID(conv.PublicID.String()); err == nil {
		conv = refreshed
	}
	s.PublishConversationPatch(conv, false)
	OK(c, gin.H{"summary": summary, "conversation": conv})
}

func (s *Server) performAutoTransfer(c *model.Conversation, site *model.Site, reason, hintText, textForIntent string) {
	if c == nil {
		return
	}
	publicID := c.PublicID.String()
	// 意图路由：命中站点关键词规则且技能组归属当前租户时，自动路由至对应技能组
	if site != nil && strings.TrimSpace(site.IntentRoutingRules) != "" {
		if matchedSG := bot.MatchIntentSkillGroup(site.IntentRoutingRules, textForIntent); matchedSG != nil && *matchedSG > 0 {
			if sg, err := s.Store.GetSkillGroupForTenant(*matchedSG, c.TenantID); err == nil {
				c.SkillGroupID = &sg.ID
			}
		}
	}
	if err := s.Store.TransferToHuman(c, reason); err != nil {
		return
	}
	if refreshed, err := s.Store.GetConversationByPublicID(publicID); err == nil {
		c = refreshed
	}
	s.publishConversationPatchToAllParties(c, true)
	s.publishQueueUpdated(c.TenantID, c.SkillGroupID)
	s.pushTransferInbox(c, reason)
	if strings.TrimSpace(hintText) == "" {
		hintText = "好的，正在为您转接人工客服，请稍候…"
	}
	note := &model.Message{
		ConversationID: c.ID,
		SenderType:     "bot",
		MsgType:        "text",
		Content:        store.JSONText(map[string]any{"text": hintText, "auto_transfer_reason": reason}),
	}
	if err := s.writePipeline().PersistMessage(context.Background(), c, note); err == nil {
		payload := gin.H{
			"type":    "message.new",
			"payload": gin.H{"message": note, "conversation_public_id": publicID},
		}
		s.publishDirectedConvEvent(c, payload)
	}
}

// utf16Len returns the number of UTF-16 code units in s (matching JavaScript string.length).
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// extractImageURLFromContent 从消息 JSON 中提取图片附件 URL。
func extractImageURLFromContent(content string) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(content), &m); err != nil {
		return ""
	}
	u, _ := m["url"].(string)
	return strings.TrimSpace(u)
}

// readAttachmentDataURI 从本地/MinIO 附件存储读取图片并编码为 data:<mime>;base64,... 供 Vision 模型识别。
func (s *Server) readAttachmentDataURI(ctx context.Context, rawURL string) string {
	const prefix = "/im/uploads/"
	u := strings.TrimSpace(rawURL)
	if strings.HasPrefix(u, "data:image/") {
		if len(u) > maxBotVisionDataURIBytes {
			log.Printf("im bot vision: skipping oversized inline data URI (%d bytes > %d)", len(u), maxBotVisionDataURIBytes)
			return ""
		}
		return u
	}
	if !strings.HasPrefix(u, prefix) {
		return ""
	}
	key, err := storage.CleanKey(strings.TrimPrefix(u, prefix))
	if err != nil {
		return ""
	}
	var data []byte
	var contentType string
	if s.Storage != nil {
		rc, size, ct, openErr := s.Storage.Open(ctx, key)
		if openErr == nil {
			defer rc.Close()
			if size > maxBotVisionImageBytes {
				log.Printf("im bot vision: skipping oversized image key=%s (%d bytes > %d)", key, size, maxBotVisionImageBytes)
				return ""
			}
			b, rerr := io.ReadAll(io.LimitReader(rc, maxBotVisionImageBytes+1))
			if rerr != nil {
				return ""
			}
			if len(b) > maxBotVisionImageBytes {
				log.Printf("im bot vision: skipping oversized image key=%s (> %d bytes)", key, maxBotVisionImageBytes)
				return ""
			}
			data = b
			contentType = ct
		}
	}
	if len(data) == 0 && s.UploadDir != "" {
		p := filepath.Join(s.UploadDir, filepath.FromSlash(key))
		info, statErr := os.Stat(p)
		if statErr == nil && !info.IsDir() {
			if info.Size() > maxBotVisionImageBytes {
				log.Printf("im bot vision: skipping oversized local image key=%s (%d bytes > %d)", key, info.Size(), maxBotVisionImageBytes)
				return ""
			}
			f, openErr := os.Open(p)
			if openErr == nil {
				b, rerr := io.ReadAll(io.LimitReader(f, maxBotVisionImageBytes+1))
				_ = f.Close()
				if rerr == nil && len(b) > 0 {
					if len(b) > maxBotVisionImageBytes {
						log.Printf("im bot vision: skipping oversized local image key=%s (> %d bytes)", key, maxBotVisionImageBytes)
						return ""
					}
					data = b
				}
			}
		}
	}
	if len(data) == 0 {
		return ""
	}
	if contentType == "" || contentType == "application/octet-stream" {
		contentType = mime.TypeByExtension(strings.ToLower(filepath.Ext(key)))
	}
	if !strings.HasPrefix(contentType, "image/") {
		contentType = http.DetectContentType(data)
	}
	if !strings.HasPrefix(contentType, "image/") {
		return ""
	}
	return "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// afterVisitorMessage 执行转人工意图/情绪检查、意图路由、视觉理解与流式 bot 回复（异步）。
func (s *Server) afterVisitorMessage(conv *model.Conversation, msg *model.Message) {
	if conv == nil || conv.Status != "bot_serving" || msg == nil {
		return
	}
	text := bot.ExtractText(msg.Content)
	imageURL := ""
	if msg.MsgType == "image" {
		imageURL = extractImageURLFromContent(msg.Content)
	}
	// 非文本且非图片消息（如普通 zip/pdf 文件）暂不触发机器人
	if strings.TrimSpace(text) == "" && imageURL == "" {
		return
	}
	publicID := conv.PublicID.String()
	convID := conv.ID
	siteID := conv.SiteID

	sem := s.botSemaphore()
	if !acquireSem(sem, s.asyncSemWait()) {
		log.Printf("im bot worker saturated (cap=%d), dropping async reply for conv=%s", cap(sem), publicID)
		return
	}
	runToken := uuid.NewString()
	workerCtx, cancel := context.WithTimeout(context.Background(), s.botWorkerTimeout())
	s.registerBotWorker(convID, runToken, cancel)

	go func() {
		defer func() {
			s.finishBotWorker(convID, runToken, cancel)
			<-sem
		}()
		if workerCtx.Err() != nil {
			return
		}
		c, err := s.Store.GetConversationByPublicID(publicID)
		if err != nil || c.Status != "bot_serving" {
			return
		}
		site, _ := s.Store.GetSite(siteID)

		// 1. 显式要求转人工
		if bot.WantsHuman(text) {
			s.performAutoTransfer(c, site, "keyword", "好的，正在为您转接人工客服，请稍候…", text)
			return
		}
		// 2. 负面情绪/投诉升级：直接转人工并通知坐席
		if bot.HasNegativeSentiment(text) {
			s.performAutoTransfer(c, site, "sentiment", "非常抱歉给您带来不便，已为您优先转接人工客服处理，请稍候…", text)
			return
		}
		if s.Bot == nil && (s.KBVector == nil || !s.KBVector.Enabled()) {
			return
		}

		// 若站点配置了意图路由规则，先给会话预打目标技能组（方便后续转人工）
		if site != nil && strings.TrimSpace(site.IntentRoutingRules) != "" && text != "" {
			if matchedSG := bot.MatchIntentSkillGroup(site.IntentRoutingRules, text); matchedSG != nil && *matchedSG > 0 {
				if sg, sgErr := s.Store.GetSkillGroupForTenant(*matchedSG, c.TenantID); sgErr == nil {
					if c.SkillGroupID == nil || *c.SkillGroupID != sg.ID {
						c.SkillGroupID = &sg.ID
						_ = s.Store.DB().Model(c).Update("skill_group_id", sg.ID).Error
					}
				}
			}
		}

		streamID := uuid.NewString()
		publishTyping := func(typing bool) {
			ev := gin.H{
				"type": "bot.typing",
				"payload": gin.H{
					"conversation_public_id": publicID,
					"stream_id":              streamID,
					"typing":                 typing,
				},
			}
			// 仅发往当前会话订阅者（访客与正在观看该会话的坐席），消除全租户广播风暴。
			s.edgePublisher().PublishConv(publicID, ev)
		}
		publishTyping(true)
		defer publishTyping(false)

		var pending strings.Builder
		emittedUTF16 := 0
		lastEmit := time.Time{}
		emitPending := func() {
			if pending.Len() == 0 {
				return
			}
			chunk := pending.String()
			pending.Reset()
			ev := gin.H{
				"type": "message.delta",
				"payload": gin.H{
					"conversation_public_id": publicID,
					"stream_id":              streamID,
					"offset":                 emittedUTF16,
					"delta":                  chunk,
				},
			}
			emittedUTF16 += utf16Len(chunk)
			// 仅投递给会话订阅者，O(n) 增量传输替代 O(n²) 全量文本重传。
			s.edgePublisher().PublishConv(publicID, ev)
		}
		onDelta := func(delta string) {
			if delta == "" {
				return
			}
			pending.WriteString(delta)
			now := time.Now()
			if !lastEmit.IsZero() && now.Sub(lastEmit) < 60*time.Millisecond {
				return
			}
			lastEmit = now
			emitPending()
		}

		reply, hits, kbMode, usedModel, toolCalls, err := s.botReply(workerCtx, site, c, text, imageURL, onDelta)
		if err == nil && workerCtx.Err() == nil {
			emitPending()
		}
		if err != nil {
			// 被同会话更新的访客消息抢占取消时静默退出，不产生重复错误气泡。
			if errors.Is(err, context.Canceled) && errors.Is(workerCtx.Err(), context.Canceled) {
				return
			}
			log.Printf("im bot reply: %v", err)
			reply = "抱歉，智能助手暂时无法回答。您可以回复「转人工」接入坐席。"
			kbMode = "error"
		}
		if errors.Is(workerCtx.Err(), context.Canceled) {
			return
		}
		// 若模型运行期间访客已转人工则跳过
		if latest, err := s.Store.GetConversationByPublicID(publicID); err != nil || latest.Status != "bot_serving" {
			return
		}
		payload := map[string]any{"text": reply}
		if kbMode != "" {
			payload["kb_mode"] = kbMode
		}
		if usedModel != "" {
			payload["model"] = usedModel
		}
		if len(toolCalls) > 0 {
			payload["tool_calls"] = toolCalls
		}
		if len(hits) > 0 {
			cite := make([]map[string]any, 0, len(hits))
			for _, h := range hits {
				cite = append(cite, map[string]any{
					"document_id": h.DocumentID,
					"title":       h.Title,
					"snippet":     h.Snippet,
					"score":       h.Score,
				})
			}
			payload["kb_hits"] = cite
		}
		botMsg := &model.Message{
			ConversationID: convID,
			SenderType:     "bot",
			MsgType:        "text",
			Content:        store.JSONText(payload),
		}
		if err := s.writePipeline().PersistMessage(workerCtx, c, botMsg); err != nil {
			log.Printf("im bot save: %v", err)
			return
		}
		msgEvent := gin.H{
			"type": "message.new",
			"payload": gin.H{
				"message":                botMsg,
				"conversation_public_id": publicID,
				"stream_id":              streamID,
			},
		}
		s.edgePublisher().PublishConv(publicID, msgEvent)
		if refreshed, err := s.Store.GetConversationByPublicID(publicID); err == nil {
			s.PublishConversationPatch(refreshed, false)
			c = refreshed
		}

		// 3. 连续未命中知识库达到站点阈值 → 自动转人工
		missThreshold := 3
		if site != nil {
			missThreshold = site.AutoTransferMissCount
		}
		if kbMode == "miss" && missThreshold > 0 {
			if misses, cerr := s.Store.CountConsecutiveKBMisses(convID); cerr == nil && misses >= missThreshold {
				s.performAutoTransfer(c, site, "kb_miss_threshold", "您咨询的问题较为复杂，已为您自动转接人工客服继续跟进，请稍候…", text)
			}
		}
	}()
}

// botReply 构建历史，可选检索站点绑定的知识集片段用于 RAG，
// 优先通过 ai-service 统一 ai_models 路由（支持流式/Vision/只读工具/用量计费），
// 未启用 ai-service 内部通道或调用失败时优雅回退到本地 s.Bot。
func (s *Server) botReply(
	ctx context.Context,
	site *model.Site,
	conv *model.Conversation,
	lastVisitorText string,
	lastImageURL string,
	onDelta func(string),
) (string, []store.KBHit, string, string, []kbclient.BotToolCallEvent, error) {
	system := s.BotSystemPrompt
	if site != nil && strings.TrimSpace(site.BotSystemPrompt) != "" {
		system = site.BotSystemPrompt
	}
	kbOn := site == nil || site.BotKBEnabled
	tenantID := uint64(1)
	visitorID := uint64(0)
	siteID := uint64(0)
	convID := uint64(0)
	publicID := ""
	if conv != nil {
		if conv.TenantID > 0 {
			tenantID = conv.TenantID
		}
		visitorID = conv.VisitorID
		siteID = conv.SiteID
		convID = conv.ID
		publicID = conv.PublicID.String()
	}
	var colID *uint64
	if site != nil && site.KBCollectionID != nil && *site.KBCollectionID > 0 {
		colID = site.KBCollectionID
	}

	var hits []store.KBHit
	kbMode := "off"
	if kbOn && strings.TrimSpace(lastVisitorText) != "" {
		vctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		var kbSource string
		var searchErr error
		hits, kbSource, searchErr = s.KBVector.SearchForBot(vctx, tenantID, lastVisitorText, 3, colID)
		cancel()
		if len(hits) > 0 {
			kbMode = "rag"
			system = store.BuildKBSystemPrompt(system, hits)
			s.Store.RecordKBSearch(tenantID, kbSource)
		} else if searchErr != nil {
			kbMode = "error"
			log.Printf("im: knowledge search failed: %v", searchErr)
			s.Store.RecordKBSearch(tenantID, "vector_error")
			system += "\n\n知识库暂时无法查询。涉及具体业务数据时请建议转人工核实。"
		} else {
			kbMode = "miss"
			s.Store.RecordKBSearch(tenantID, "miss")
			_ = s.Store.CreateKBMiss(&model.KBMiss{
				TenantID:             tenantID,
				SiteID:               siteID,
				ConversationPublicID: publicID,
				VisitorID:            visitorID,
				Question:             lastVisitorText,
				Status:               "open",
			})
			if strings.TrimSpace(system) == "" {
				system = "你是企业在线客服助手，回答简洁、礼貌、可用中文。"
			}
			system += "\n\n当前知识库未检索到相关内容。请勿编造具体业务数据；若无法确定请明确说明并建议访客回复「转人工」。"
		}
	}

	msgs, err := s.Store.ListMessagesVisible(convID, 0, 30, false)
	if err != nil {
		return "", hits, kbMode, "", nil, err
	}

	var imageDataURI string
	if lastImageURL != "" {
		vctx, vcancel := context.WithTimeout(ctx, 8*time.Second)
		imageDataURI = s.readAttachmentDataURI(vctx, lastImageURL)
		vcancel()
	}

	aiHistory := make([]kbclient.BotMessage, 0, len(msgs))
	legacyHistory := make([]bot.Message, 0, len(msgs))
	attachedImageToHistory := false

	for i, m := range msgs {
		if m.MsgType == "event" || m.Visibility == "internal" {
			continue
		}
		role := m.SenderType
		switch role {
		case "visitor":
			role = "user"
		case "bot", "agent":
			role = "assistant"
		default:
			continue
		}
		text := bot.ExtractText(m.Content)
		var imgs []string
		if m.MsgType == "image" && role == "user" {
			isLast := i == len(msgs)-1
			if isLast && imageDataURI != "" {
				imgs = []string{imageDataURI}
				attachedImageToHistory = true
				if text == "" {
					text = "请识别我发送的这张图片，并结合客服场景给出排查建议或解答。"
				}
			} else if text == "" {
				text = "[访客发送了一张图片]"
			}
		}
		if text == "" && len(imgs) == 0 {
			continue
		}
		aiHistory = append(aiHistory, kbclient.BotMessage{Role: role, Content: text, Images: imgs})
		legacyHistory = append(legacyHistory, bot.Message{Role: role, Content: text})
	}
	if imageDataURI != "" && !attachedImageToHistory {
		prompt := lastVisitorText
		if strings.TrimSpace(prompt) == "" {
			prompt = "请识别我发送的这张图片，并结合客服场景给出排查建议或解答。"
		}
		aiHistory = append(aiHistory, kbclient.BotMessage{Role: "user", Content: prompt, Images: []string{imageDataURI}})
		legacyHistory = append(legacyHistory, bot.Message{Role: "user", Content: prompt})
	}

	// 优先走 ai-service 统一 ai_models 目录（支持多厂商、流式输出、Vision 视觉、只读工具与用量统计）
	if s.KBVector != nil && s.KBVector.Enabled() {
		var modelID uint64
		var toolsOn bool
		if site != nil {
			if site.BotModelID != nil {
				modelID = *site.BotModelID
			}
			toolsOn = site.BotToolsEnabled
		}
		callCtx, cancel := context.WithTimeout(ctx, 75*time.Second)
		resp, aiErr := s.KBVector.CompleteBot(callCtx, kbclient.BotCompleteReq{
			TenantID:     tenantID,
			ModelID:      modelID,
			System:       system,
			Messages:     aiHistory,
			Stream:       true,
			EnableTools:  toolsOn,
			CollectionID: colID,
		}, func(ev kbclient.BotStreamEvent) {
			if ev.Type == "delta" && onDelta != nil {
				onDelta(ev.Content)
			}
		})
		cancel()
		if aiErr == nil && resp != nil && strings.TrimSpace(resp.Content) != "" {
			return strings.TrimSpace(resp.Content), hits, kbMode, resp.Model, resp.ToolCalls, nil
		}
		if aiErr != nil {
			log.Printf("im bot ai-service fallback: %v", aiErr)
		}
	}

	// 回退到旧版 s.Bot（单元测试 Stub 或未配置 AI_INTERNAL_TOKEN 时）
	if s.Bot == nil {
		return "", hits, kbMode, "", nil, nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	if sb, ok := s.Bot.(interface {
		CompleteStream(ctx context.Context, system string, history []bot.Message, onDelta func(string)) (string, error)
	}); ok && onDelta != nil {
		reply, err := sb.CompleteStream(callCtx, system, legacyHistory, onDelta)
		return reply, hits, kbMode, s.Bot.Name(), nil, err
	}
	reply, err := s.Bot.Complete(callCtx, system, legacyHistory)
	return reply, hits, kbMode, s.Bot.Name(), nil, err
}

func (s *Server) generateSummary(ctx context.Context, conv *model.Conversation) (string, error) {
	msgs, err := s.Store.ListMessagesVisible(conv.ID, 0, 50, true)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("请用中文写一段简短客服会话小结（3～6 句），含：访客诉求、处理过程、结果/待办。\n\n对话：\n")
	for _, m := range msgs {
		if m.MsgType == "event" {
			continue
		}
		text := bot.ExtractText(m.Content)
		if text == "" {
			continue
		}
		prefix := m.SenderType
		if m.Visibility == "internal" {
			prefix = "内部备注"
		}
		b.WriteString(prefix)
		b.WriteString(": ")
		b.WriteString(text)
		b.WriteString("\n")
	}
	sys := "你是客服质检助手，只输出小结正文。"
	if s.KBVector != nil && s.KBVector.Enabled() {
		var modelID uint64
		if site, err := s.Store.GetSite(conv.SiteID); err == nil && site.BotModelID != nil {
			modelID = *site.BotModelID
		}
		callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		resp, aiErr := s.KBVector.CompleteBot(callCtx, kbclient.BotCompleteReq{
			TenantID: conv.TenantID,
			ModelID:  modelID,
			System:   sys,
			Messages: []kbclient.BotMessage{{Role: "user", Content: b.String()}},
			Stream:   false,
		}, nil)
		cancel()
		if aiErr == nil && resp != nil && strings.TrimSpace(resp.Content) != "" {
			return strings.TrimSpace(resp.Content), nil
		}
	}
	if s.Bot == nil {
		return "", nil
	}
	history := []bot.Message{{Role: "user", Content: b.String()}}
	callCtx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	return s.Bot.Complete(callCtx, sys, history)
}

// POST /api/v1/im/agent/conversations/:public_id/suggest-reply
// AI 坐席辅助：基于最近对话上下文与知识库检索，为坐席生成 1~3 条可直接发送的建议回复草稿。
func (s *Server) AgentSuggestReply(c *gin.Context) {
	agent, ok := s.requireAgent(c)
	if !ok {
		return
	}
	conv, ok := s.requireAgentConversation(c, agent)
	if !ok {
		return
	}
	msgs, err := s.Store.ListMessagesVisible(conv.ID, 0, 20, true)
	if err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	lastVisitorMsg := ""
	var dialog strings.Builder
	for _, m := range msgs {
		if m.MsgType == "event" {
			continue
		}
		txt := strings.TrimSpace(bot.ExtractText(m.Content))
		if txt == "" {
			continue
		}
		if m.SenderType == "visitor" {
			lastVisitorMsg = txt
		}
		prefix := m.SenderType
		if m.Visibility == "internal" {
			prefix = "内部备注"
		}
		dialog.WriteString(prefix)
		dialog.WriteString(": ")
		dialog.WriteString(txt)
		dialog.WriteString("\n")
	}

	site, _ := s.Store.GetSite(conv.SiteID)
	var colID *uint64
	var modelID uint64
	if site != nil {
		colID = site.KBCollectionID
		if site.BotModelID != nil {
			modelID = *site.BotModelID
		}
	}

	var hits []store.KBHit
	kbStatus := "off"
	if lastVisitorMsg != "" {
		vctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
		var err error
		hits, kbStatus, err = s.KBVector.SearchForBot(vctx, conv.TenantID, lastVisitorMsg, 3, colID)
		cancel()
		if err != nil {
			kbStatus = "error"
			log.Printf("im: suggestion knowledge search failed: %v", err)
		}
	}

	system := "你是资深人工客服坐席助手。请根据下方对话与知识库资料，输出 3 条风格简洁、礼貌、可直接发送给客户的建议回复。每条独占一行，不要编号前缀，不要解释。"
	if len(hits) > 0 {
		system = store.BuildKBSystemPrompt(system, hits)
	}

	if s.KBVector != nil && s.KBVector.Enabled() {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 35*time.Second)
		resp, aiErr := s.KBVector.CompleteBot(ctx, kbclient.BotCompleteReq{
			TenantID: conv.TenantID,
			ModelID:  modelID,
			System:   system,
			Messages: []kbclient.BotMessage{{Role: "user", Content: dialog.String()}},
			Stream:   false,
		}, nil)
		cancel()
		if aiErr == nil && resp != nil && strings.TrimSpace(resp.Content) != "" {
			suggestions := parseSuggestions(resp.Content)
			if len(suggestions) > 0 {
				src := resp.Model
				if src == "" {
					src = "ai-service"
				}
				OK(c, gin.H{"suggestions": suggestions, "kb_hits": hits, "kb_status": kbStatus, "source": src})
				return
			}
		}
	}

	if s.Bot == nil {
		OK(c, gin.H{"suggestions": fallbackSuggestions(lastVisitorMsg, hits), "kb_hits": hits, "kb_status": kbStatus, "source": "fallback"})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 35*time.Second)
	defer cancel()
	raw, err := s.Bot.Complete(ctx, system, []bot.Message{{Role: "user", Content: dialog.String()}})
	if err != nil {
		OK(c, gin.H{"suggestions": fallbackSuggestions(lastVisitorMsg, hits), "kb_hits": hits, "kb_status": kbStatus, "source": "fallback"})
		return
	}
	suggestions := parseSuggestions(raw)
	if len(suggestions) == 0 {
		suggestions = fallbackSuggestions(lastVisitorMsg, hits)
	}
	OK(c, gin.H{"suggestions": suggestions, "kb_hits": hits, "kb_status": kbStatus, "source": s.Bot.Name()})
}

func parseSuggestions(raw string) []string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	out := make([]string, 0, 3)
	for _, line := range lines {
		s := strings.TrimSpace(line)
		s = strings.TrimLeft(s, "0123456789.-•、)） ")
		s = strings.TrimSpace(s)
		if s == "" || len([]rune(s)) < 2 {
			continue
		}
		out = append(out, s)
		if len(out) >= 3 {
			break
		}
	}
	return out
}

func fallbackSuggestions(lastVisitorMsg string, hits []store.KBHit) []string {
	out := []string{}
	if len(hits) > 0 && strings.TrimSpace(hits[0].Snippet) != "" {
		snippet := []rune(strings.TrimSpace(hits[0].Snippet))
		if len(snippet) > 160 {
			snippet = append(snippet[:160], '…')
		}
		out = append(out, "您好，参考相关说明："+string(snippet))
	}
	out = append(out,
		"您好，已收到您反馈的问题，我正在为您核实处理，请稍等片刻。",
		"感谢您的耐心等待！为了更准确地帮您处理，方便提供一下相关的单号或截图吗？",
	)
	return out
}
