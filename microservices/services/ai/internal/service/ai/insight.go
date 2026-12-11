package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
)

// defaultInsightDays is the report window when the caller omits days.
const defaultInsightDays = 7

// InsightService turns aggregated audit data into AI-generated reports and
// drafts operator-facing content.
type InsightService struct {
	insights  *aidao.InsightDAO
	providers aiclient.Providers
	router    *ModelRouter
}

// SetModelRouter injects the unified ai_models router + resilience layer.
func (s *InsightService) SetModelRouter(r *ModelRouter) {
	if s != nil {
		s.router = r
	}
}

// NewInsightServiceWithDB builds an InsightService backed by an injected
// database handle and provider set.
func NewInsightServiceWithDB(db *gorm.DB, providers aiclient.Providers) InsightService {
	return InsightService{
		insights:  aidao.NewInsightDAO(db),
		providers: providers,
	}
}

// GenerateLogInsight aggregates login and operation logs over the last days
// days and asks the model for a Chinese markdown security report.
func (s *InsightService) GenerateLogInsight(ctx context.Context, days int) (string, error) {
	report, _, err := s.GenerateLogInsightWithUsage(ctx, days)
	return report, err
}

// GenerateLogInsightWithUsage returns the report together with provider token usage.
func (s *InsightService) GenerateLogInsightWithUsage(ctx context.Context, days int) (string, *aiclient.Usage, error) {
	report, usage, _, err := s.GenerateLogInsightWithModel(ctx, days, 0, "")
	return report, usage, err
}

// GenerateLogInsightWithModel allows selecting a specific model from ai_models.
func (s *InsightService) GenerateLogInsightWithModel(ctx context.Context, days int, modelID uint64, modelName string) (string, *aiclient.Usage, string, error) {
	if days <= 0 {
		days = defaultInsightDays
	}
	since := time.Now().AddDate(0, 0, -days)

	loginStats, err := s.insights.LoginStatsSinceContext(ctx, since)
	if err != nil {
		return "", nil, "", fmt.Errorf("aggregate login logs: %w", err)
	}
	operationStats, err := s.insights.OperationStatsSinceContext(ctx, since)
	if err != nil {
		return "", nil, "", fmt.Errorf("aggregate operation logs: %w", err)
	}

	payload, err := json.Marshal(map[string]any{
		"window_days":    days,
		"login_stats":    loginStats,
		"operation_logs": operationStats,
	})
	if err != nil {
		return "", nil, "", fmt.Errorf("encode insight payload: %w", err)
	}

	msgs := []aiclient.ChatMessage{
		{
			Role: aiclient.RoleSystem,
			Content: "你是企业内部管理系统的安全分析师。根据用户提供的登录日志与操作日志聚合数据,输出一份中文 Markdown 安全分析报告。" +
				"报告需包含:整体概览、登录安全分析(成功率、失败原因、异常 IP 迹象)、操作行为分析(高频模块与操作人)、风险提示与改进建议。" +
				"只依据给出的数据,不要编造数字。",
		},
		{
			Role:    aiclient.RoleUser,
			Content: fmt.Sprintf("请分析最近 %d 天的日志聚合数据并生成报告:\n%s", days, string(payload)),
		},
	}

	return s.completeWithModel(ctx, msgs, modelID, modelName, aiclient.ChatOptions{})
}

// ComposeRequest describes a content-drafting request.
type ComposeRequest struct {
	Kind   string
	Prompt string
	Draft  string
	// Platform 目标社媒平台（wechat/xiaohongshu/zhihu/weibo/douyin），仅当
	// Kind=social_post 时生效，决定文案风格。空=通用图文。
	Platform string
	ModelID  uint64
	Model    string
	Options  aiclient.ChatOptions
}

// platformSystemPrompt 按目标社媒平台返回定制的 system prompt。所有平台都要求
// 输出统一 JSON {title, digest, content}，便于内容中台解析；content 的体裁按平台
// 调整（长图文 / 种草笔记 / 专业长文 / 短博文 / 口播脚本）。
func platformSystemPrompt(platform string) string {
	base := `请严格以 JSON 对象输出,格式为 {"title":"标题","digest":"摘要","content":"正文"}。` +
		"直接输出 JSON,不要添加解释、Markdown 代码块或任何额外说明。"
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "xiaohongshu", "redbook":
		return "你是小红书爆款笔记写手。写一篇口语化、有种草感的小红书笔记:标题带 emoji 和吸引点," +
			"正文分点、多用 emoji、结尾带 3-6 个 #话题# 标签。content 为纯文本(不要 HTML),换行用 \\n。" + base
	case "zhihu":
		return "你是知乎优质答主。写一篇专业、理性、有信息增量的知乎风格文章:逻辑清晰、有小标题、论据充分。" +
			"content 为正文 HTML,小标题用 <h3>,段落用 <p>。" + base
	case "weibo":
		return "你是微博运营。写一条简短有传播力的微博:140 字左右、口语化、结尾带 1-2 个 #话题#。" +
			"content 为纯文本(不要 HTML)。" + base
	case "douyin", "tiktok":
		return "你是短视频编导。为口播短视频写脚本:开头 3 秒钩子、中间要点、结尾引导互动。" +
			"content 为口播脚本纯文本,分镜/段落用 \\n 分隔。" + base
	default: // wechat 或未知 → 微信公众号图文
		return "你是微信公众号内容创作助手。撰写一篇适配公众号的图文:正式、有条理、适合长图文阅读。" +
			"content 为正文 HTML,段落用 <p> 标签。" + base
	}
}

// Compose drafts operator-facing content. The system prompt is customized
// per kind; unknown kinds fall back to a generic writing assistant.
func (s *InsightService) Compose(ctx context.Context, req ComposeRequest) (string, error) {
	content, _, err := s.ComposeWithUsage(ctx, req)
	return content, err
}

// ComposeWithUsage drafts content and returns provider token usage when reported.
func (s *InsightService) ComposeWithUsage(ctx context.Context, req ComposeRequest) (string, *aiclient.Usage, error) {
	content, usage, _, err := s.ComposeWithModel(ctx, req)
	return content, usage, err
}

// ComposeWithModel drafts content using an optional model from ai_models.
func (s *InsightService) ComposeWithModel(ctx context.Context, req ComposeRequest) (string, *aiclient.Usage, string, error) {
	var system string
	switch strings.ToLower(strings.TrimSpace(req.Kind)) {
	case "notice":
		system = "你是企业内部管理系统的公告撰写助手。请根据用户的要求撰写一份正式、简洁、面向企业内部员工的通知公告。" +
			"直接输出公告正文,不要添加解释或额外说明。"
	case "wechat_article":
		// 存量微信图文 kind,保持不变(向后兼容 mp M5 调用)。
		system = "你是微信公众号的内容创作助手。请根据用户的要求撰写一篇适配微信公众号的图文文章," +
			"并严格以 JSON 对象输出,格式为:" +
			`{"title":"标题","digest":"摘要不超过120字","content":"正文HTML,段落用<p>标签,适配微信公众号"}。` +
			"content 字段为正文的 HTML 片段,段落使用 <p> 标签包裹,适配微信公众号排版。" +
			"直接输出 JSON,不要添加解释、Markdown 代码块或任何额外说明。"
	case "social_post":
		// 社媒多平台 kind:按 Platform 切风格。
		system = platformSystemPrompt(req.Platform)
	case "kb_faq":
		// 智能客服未命中问题回流知识库的标准 FAQ 撰写。
		system = "你是企业智能客服知识库专家。请根据访客问题与可选的会话背景，撰写一篇适合 RAG 知识库检索与客户自助阅读的标准问答文档。" +
			"严格以 JSON 对象输出，格式为：" +
			`{"title":"简洁明确的问题标题(不超过40字)","content":"结构化标准答案，包含【适用场景】、【标准答复】、【排查/处理步骤】或【注意事项】，不要编造未提供的价格或内部承诺"}。` +
			"直接输出 JSON，不要添加 Markdown 代码块或任何额外解释。"
	default:
		system = "你是企业内部管理系统的写作助手。请根据用户的要求撰写内容,直接输出正文,不要添加解释。"
	}

	userPrompt := req.Prompt
	if strings.TrimSpace(req.Draft) != "" {
		userPrompt = fmt.Sprintf("%s\n\n以下是现有草稿,请在其基础上修改完善:\n%s", req.Prompt, req.Draft)
	}

	msgs := []aiclient.ChatMessage{
		{Role: aiclient.RoleSystem, Content: system},
		{Role: aiclient.RoleUser, Content: userPrompt},
	}
	return s.completeWithModel(ctx, msgs, req.ModelID, req.Model, req.Options)
}

// GenerateImage produces AI images for prompt via the configured chat
// provider's image endpoint (OpenAI-compatible /v1/images/generations).
func (s *InsightService) GenerateImage(ctx context.Context, prompt string, opts aiclient.ImageOptions) (aiclient.ImageResult, error) {
	res, _, err := s.GenerateImageWithModel(ctx, prompt, opts, 0, "")
	return res, err
}

// GenerateImageWithModel produces AI images using an optional model from ai_models.
func (s *InsightService) GenerateImageWithModel(ctx context.Context, prompt string, opts aiclient.ImageOptions, modelID uint64, modelName string) (aiclient.ImageResult, string, error) {
	provider := s.providers.Chat
	resolvedName := ""
	if s.router != nil {
		resolved, meta, err := s.router.ResolveProvider(ctx, modelID, modelName, localmodel.AIOperationImage)
		if err != nil {
			return aiclient.ImageResult{}, "", err
		}
		provider = resolved
		if meta != nil {
			resolvedName = meta.Name
		}
	}
	res, err := provider.GenerateImage(ctx, prompt, opts)
	return res, resolvedName, err
}

func (s *InsightService) completeWithModel(ctx context.Context, msgs []aiclient.ChatMessage, modelID uint64, modelName string, opts aiclient.ChatOptions) (string, *aiclient.Usage, string, error) {
	provider := s.providers.Chat
	resolvedName := ""
	if s.router != nil {
		resolved, meta, err := s.router.ResolveProvider(ctx, modelID, modelName, localmodel.AIOperationChat)
		if err != nil {
			return "", nil, "", err
		}
		provider = resolved
		if meta != nil {
			resolvedName = meta.Name
		}
	}
	callCtx := aiclient.WithChatOptions(ctx, opts)
	var reply strings.Builder
	var usage *aiclient.Usage
	err := provider.Chat(callCtx, msgs, func(delta aiclient.ChatDelta) error {
		if delta.Usage != nil {
			u := *delta.Usage
			usage = &u
		}
		if !delta.Done {
			reply.WriteString(delta.Content)
		}
		return nil
	})
	if err != nil {
		return "", usage, resolvedName, err
	}
	return reply.String(), usage, resolvedName, nil
}
