package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/cc/internal/config"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"gorm.io/gorm"
)

// SpeakerTurn 表示按话者分离后的单轮对话片段。
type SpeakerTurn struct {
	Speaker string  `json:"speaker"` // agent | customer
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Text    string  `json:"text"`
}

// SpeakerAnalysis 存 CCQcResult.SpeakerAnalysisJSON 的结构化语义/话者分析结果。
type SpeakerAnalysis struct {
	Sentiment        string        `json:"sentiment"` // positive | neutral | negative
	AgentRatio       int           `json:"agent_ratio"`
	CustomerRatio    int           `json:"customer_ratio"`
	TurnCount        int           `json:"turn_count"`
	ComplianceIssues []string      `json:"compliance_issues,omitempty"`
	Highlights       []string      `json:"highlights,omitempty"`
	Turns            []SpeakerTurn `json:"turns,omitempty"`
}

type asrSegment struct {
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Text    string  `json:"text"`
	Speaker string  `json:"speaker"`
}

// buildDiarizedTurns 从 ASR verbose_json segments 解析话者分离片段：
// 优先使用 ASR 原生 speaker 标签；否则按静音停顿（>=1.2s）与客服开场特征切分坐席/客户轮次。
func buildDiarizedTurns(text, segmentsJSON string) ([]SpeakerTurn, int, int) {
	var segs []asrSegment
	if strings.TrimSpace(segmentsJSON) != "" {
		_ = json.Unmarshal([]byte(segmentsJSON), &segs)
	}
	turns := make([]SpeakerTurn, 0, len(segs))
	if len(segs) > 0 {
		currentSpeaker := "agent"
		var prevEnd float64
		for i, seg := range segs {
			t := strings.TrimSpace(seg.Text)
			if t == "" {
				continue
			}
			spk := strings.ToLower(strings.TrimSpace(seg.Speaker))
			switch {
			case spk == "agent" || spk == "speaker_0" || spk == "spk_0" || spk == "0":
				spk = "agent"
			case spk == "customer" || spk == "speaker_1" || spk == "spk_1" || spk == "1":
				spk = "customer"
			default:
				if i > 0 && seg.Start-prevEnd >= 1.2 {
					if currentSpeaker == "agent" {
						currentSpeaker = "customer"
					} else {
						currentSpeaker = "agent"
					}
				}
				spk = currentSpeaker
			}
			currentSpeaker = spk
			prevEnd = seg.End
			turns = append(turns, SpeakerTurn{
				Speaker: spk,
				Start:   seg.Start,
				End:     seg.End,
				Text:    t,
			})
		}
	} else if trimmed := strings.TrimSpace(text); trimmed != "" {
		// 无分段时间戳时按换行/句号粗分轮次
		parts := strings.FieldsFunc(trimmed, func(r rune) bool { return r == '\n' })
		for i, p := range parts {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			spk := "agent"
			if i%2 == 1 {
				spk = "customer"
			}
			turns = append(turns, SpeakerTurn{Speaker: spk, Text: p})
		}
	}

	var agentChars, custChars int
	for _, tr := range turns {
		n := len([]rune(tr.Text))
		if tr.Speaker == "agent" {
			agentChars += n
		} else {
			custChars += n
		}
	}
	total := agentChars + custChars
	if total == 0 {
		return turns, 50, 50
	}
	agentRatio := agentChars * 100 / total
	return turns, agentRatio, 100 - agentRatio
}

type llmQcResponse struct {
	LLMScore         int      `json:"llm_score"`
	Summary          string   `json:"summary"`
	Sentiment        string   `json:"sentiment"`
	ComplianceIssues []string `json:"compliance_issues"`
	Highlights       []string `json:"highlights"`
}

func (s *Server) resolveQCLLMSettings(ctx context.Context, tenantID uint64) config.QCLLMSettings {
	var cfg config.QCLLMSettings
	if s.QCLLM != nil {
		cfg = s.QCLLM.Settings(ctx, tenantID)
	}
	if u := strings.TrimRight(strings.TrimSpace(s.QCLLMURL), "/"); u != "" {
		cfg.BaseURL = u
		if cfg.Provider == "" {
			cfg.Provider = "openai"
		}
	}
	if k := strings.TrimSpace(s.QCLLMKey); k != "" {
		cfg.APIKey = k
	}
	if m := strings.TrimSpace(s.QCLLMModel); m != "" {
		cfg.Model = m
	}
	return cfg
}

func (s *Server) callSemanticQcLLM(ctx context.Context, tenantID uint64, text string, turns []SpeakerTurn) (*llmQcResponse, error) {
	cfg := s.resolveQCLLMSettings(ctx, tenantID)
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		return nil, nil
	}

	var transcriptBuilder strings.Builder
	if len(turns) > 0 {
		for _, tr := range turns {
			role := "坐席"
			if tr.Speaker == "customer" {
				role = "客户"
			}
			transcriptBuilder.WriteString(fmt.Sprintf("[%s %.1fs-%.1fs] %s\n", role, tr.Start, tr.End, tr.Text))
		}
	} else {
		transcriptBuilder.WriteString(text)
	}
	dialogue := store.TruncateRunes(transcriptBuilder.String(), 6000)

	systemPrompt := "你是企业呼叫中心语义质检专家。请严格只输出一个 JSON 对象，不要包含 markdown 代码块。" +
		"字段：llm_score(0-100整数), summary(中文1-2句总结通话核心诉求与处理结果), " +
		"sentiment(positive|neutral|negative), compliance_issues(字符串数组，礼仪/违规/推诿问题，无则空数组), " +
		"highlights(字符串数组，坐席亮点，最多3条)。"
	userPrompt := "请对以下通话转写进行语义质检评分：\n" + dialogue

	var (
		endpoint string
		rawReq   []byte
	)
	isAnthropic := strings.EqualFold(strings.TrimSpace(cfg.Provider), "anthropic")
	modelName := strings.TrimSpace(cfg.Model)
	if isAnthropic {
		if modelName == "" {
			modelName = "claude-3-5-haiku-latest"
		}
		endpoint = baseURL
		if !strings.HasSuffix(endpoint, "/messages") {
			if strings.HasSuffix(endpoint, "/v1") {
				endpoint += "/messages"
			} else {
				endpoint += "/v1/messages"
			}
		}
		rawReq, _ = json.Marshal(map[string]any{
			"model":       modelName,
			"max_tokens":  1024,
			"temperature": 0.1,
			"system":      systemPrompt,
			"messages": []map[string]string{
				{"role": "user", "content": userPrompt},
			},
		})
	} else {
		if modelName == "" {
			modelName = "gpt-4o-mini"
		}
		endpoint = baseURL
		if !strings.HasSuffix(endpoint, "/chat/completions") {
			if strings.HasSuffix(endpoint, "/v1") {
				endpoint += "/chat/completions"
			} else {
				endpoint += "/v1/chat/completions"
			}
		}
		rawReq, _ = json.Marshal(map[string]any{
			"model":       modelName,
			"temperature": 0.1,
			"messages": []map[string]string{
				{"role": "system", "content": systemPrompt},
				{"role": "user", "content": userPrompt},
			},
		})
	}

	llmCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(llmCtx, http.MethodPost, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(cfg.APIKey); key != "" {
		if isAnthropic {
			httpReq.Header.Set("x-api-key", key)
			httpReq.Header.Set("anthropic-version", "2023-06-01")
		} else {
			httpReq.Header.Set("Authorization", "Bearer "+key)
		}
	}

	resp, err := (&http.Client{Timeout: 22 * time.Second}).Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("qc llm status %d: %s", resp.StatusCode, truncateErr(body))
	}
	var content string
	if isAnthropic {
		var anthropicResp struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if err := json.Unmarshal(body, &anthropicResp); err != nil {
			return nil, fmt.Errorf("qc llm decode failed")
		}
		for _, block := range anthropicResp.Content {
			if block.Type == "text" || block.Type == "" {
				content += block.Text
			}
		}
		if strings.TrimSpace(content) == "" {
			return nil, fmt.Errorf("qc llm decode failed")
		}
	} else {
		var completion struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(body, &completion); err != nil || len(completion.Choices) == 0 {
			return nil, fmt.Errorf("qc llm decode failed")
		}
		content = completion.Choices[0].Message.Content
	}
	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)
	if idx := strings.Index(content, "{"); idx >= 0 {
		if end := strings.LastIndex(content, "}"); end > idx {
			content = content[idx : end+1]
		}
	}
	var parsed llmQcResponse
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		return nil, fmt.Errorf("qc llm parse json: %w", err)
	}
	if parsed.LLMScore < 0 {
		parsed.LLMScore = 0
	}
	if parsed.LLMScore > 100 {
		parsed.LLMScore = 100
	}
	if parsed.Sentiment != "positive" && parsed.Sentiment != "negative" {
		parsed.Sentiment = "neutral"
	}
	return &parsed, nil
}

// runQcWithSegments 结合关键词规则 + 话者分离 + 可选 LLM 语义质检综合打分并入库。
func (s *Server) runQcWithSegments(ctx context.Context, tenantID uint64, callID, text, segmentsJSON string) (int, []QcHit, error) {
	keywords, err := s.Store.ListKeywords(ctx, tenantID)
	if err != nil {
		return 0, nil, err
	}
	kwScore := 100
	hits := make([]QcHit, 0)
	for _, k := range keywords {
		count := strings.Count(text, k.Word)
		switch k.Type {
		case "forbidden":
			if count > 0 {
				kwScore -= 20 * count
				hits = append(hits, QcHit{Word: k.Word, Type: k.Type, Count: count})
			}
		case "required":
			if count == 0 {
				kwScore -= 10
				hits = append(hits, QcHit{Word: k.Word, Type: k.Type, Count: 0})
			} else {
				hits = append(hits, QcHit{Word: k.Word, Type: k.Type, Count: count})
			}
		}
	}
	if kwScore < 0 {
		kwScore = 0
	}

	turns, agentRatio, custRatio := buildDiarizedTurns(text, segmentsJSON)
	analysis := SpeakerAnalysis{
		Sentiment:     "neutral",
		AgentRatio:    agentRatio,
		CustomerRatio: custRatio,
		TurnCount:     len(turns),
		Turns:         turns,
	}

	finalScore := kwScore
	qcMode := "keyword"
	var llmScorePtr *int
	var llmSummary string

	if llmRes, llmErr := s.callSemanticQcLLM(ctx, tenantID, text, turns); llmErr != nil {
		log.Printf("cc qc llm fallback to keyword call=%s: %v", callID, llmErr)
	} else if llmRes != nil {
		sc := llmRes.LLMScore
		llmScorePtr = &sc
		llmSummary = strings.TrimSpace(llmRes.Summary)
		analysis.Sentiment = llmRes.Sentiment
		analysis.ComplianceIssues = llmRes.ComplianceIssues
		analysis.Highlights = llmRes.Highlights
		finalScore = (kwScore + sc) / 2
		qcMode = "llm+keyword"
	}

	hitsJSON, _ := json.Marshal(hits)
	analysisJSON, _ := json.Marshal(analysis)
	if err := s.Store.UpsertQcResult(ctx, &store.CCQcResult{
		TenantID:            tenantID,
		CallID:              callID,
		Score:               finalScore,
		Hits:                string(hitsJSON),
		QcMode:              qcMode,
		LLMScore:            llmScorePtr,
		LLMSummary:          llmSummary,
		SpeakerAnalysisJSON: string(analysisJSON),
	}); err != nil {
		return 0, nil, err
	}
	return finalScore, hits, nil
}

// QcReEvaluate handles POST /api/v1/cc/qc/results/:call_id/re-evaluate —
// 基于已有转写文本重新执行关键词 + LLM 语义质检（无需重跑 ASR）。
func (s *Server) QcReEvaluate(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	callID := c.Param("call_id")
	if !qcCallIDRe.MatchString(callID) {
		fail(c, http.StatusBadRequest, "invalid call_id")
		return
	}
	tr, err := s.Store.GetTranscript(c.Request.Context(), agent.TenantID, callID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "尚无转写文本，无法重新质检")
			return
		}
		fail(c, http.StatusInternalServerError, "load transcript failed")
		return
	}
	score, hits, err := s.runQcWithSegments(c.Request.Context(), agent.TenantID, callID, tr.Text, tr.Segments)
	if err != nil {
		fail(c, http.StatusInternalServerError, "re-evaluate qc failed")
		return
	}
	res, _ := s.Store.GetQcResult(c.Request.Context(), agent.TenantID, callID)
	ok(c, gin.H{"score": score, "hits": hits, "result": res})
}
