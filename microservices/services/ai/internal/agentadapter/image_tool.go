package agentadapter

import (
	"context"
	"fmt"
	"strings"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
)

// GeneratedImageItem represents one persisted image returned by generate_image.
type GeneratedImageItem struct {
	URL    string `json:"url"`
	Prompt string `json:"prompt"`
	Model  string `json:"model,omitempty"`
	Size   string `json:"size,omitempty"`
}

// GenerateImageToolInput is passed to the host image generator callback.
type GenerateImageToolInput struct {
	Prompt  string
	Size    string
	N       int
	Model   string
	ModelID uint64
}

// GenerateImageToolResult holds persisted preview URLs and resolved model name.
type GenerateImageToolResult struct {
	Images []GeneratedImageItem
	Model  string
}

// ImageGeneratorFunc abstracts image generation + persistence for generate_image.
type ImageGeneratorFunc func(ctx context.Context, in GenerateImageToolInput) (GenerateImageToolResult, error)

type imageModelOverrideContextKey struct{}

// WithPreferredImageModel attaches a user-selected image model override (from
// Hybrid mode in AI Assistant) so generate_image routes to it automatically.
func WithPreferredImageModel(ctx context.Context, modelID uint64) context.Context {
	if ctx == nil || modelID == 0 {
		return ctx
	}
	return context.WithValue(ctx, imageModelOverrideContextKey{}, modelID)
}

// PreferredImageModelFromContext returns the preferred image model ID if set.
func PreferredImageModelFromContext(ctx context.Context) uint64 {
	if ctx == nil {
		return 0
	}
	id, _ := ctx.Value(imageModelOverrideContextKey{}).(uint64)
	return id
}

type chatConversationMetaKey struct{}

// ChatConversationMeta passes user/conversation identifiers into tool execution.
type ChatConversationMeta struct {
	UserID         uint
	ConversationID uint
}

// WithChatConversationMeta attaches user and conversation IDs to ctx.
func WithChatConversationMeta(ctx context.Context, meta ChatConversationMeta) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, chatConversationMetaKey{}, meta)
}

// ChatConversationMetaFromContext reads user and conversation IDs from ctx.
func ChatConversationMetaFromContext(ctx context.Context) ChatConversationMeta {
	if ctx == nil {
		return ChatConversationMeta{}
	}
	meta, _ := ctx.Value(chatConversationMetaKey{}).(ChatConversationMeta)
	return meta
}

type generateImageArgs struct {
	Prompt string `json:"prompt"`
	Size   string `json:"size,omitempty"`
	N      int    `json:"n,omitempty"`
	Model  string `json:"model,omitempty"`
}

// RegisterGenerateImage registers a read-only image generation tool so both AI
// Assistant chat and Agents can generate and preview real images via configured
// image-capable models.
func RegisterGenerateImage(registry *agentcore.ToolRegistry, generate ImageGeneratorFunc) error {
	if registry == nil || generate == nil {
		return fmt.Errorf("generate_image adapter is not configured")
	}
	return registry.Register(agentcore.ToolDefinition{
		Schema:      agentcore.ToolSpecSchema,
		Name:        "generate_image",
		Description: "根据详细的画面描述提示词调用图像生成模型生成图片，返回可直接预览的图片地址（Markdown 图片链接）。当用户要求画图、生成图片、插画、海报或配图时优先调用此工具。",
		ReadOnly:    true,
		TimeoutMS:   60_000,
		InputSchema: agentcore.MustJSONValue(map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"prompt"},
			"properties": map[string]any{
				"prompt": map[string]any{
					"type":        "string",
					"minLength":   1,
					"maxLength":   4000,
					"description": "详细的图像生成提示词，描述主体、构图、风格、光影与细节",
				},
				"size": map[string]any{
					"type":        "string",
					"enum":        []string{"1024x1024", "1792x1024", "1024x1792", "512x512", "1024x1536", "1536x1024"},
					"description": "图片分辨率，默认 1024x1024",
				},
				"n": map[string]any{
					"type":        "integer",
					"minimum":     1,
					"maximum":     4,
					"description": "生成张数，默认 1",
				},
				"model": map[string]any{
					"type":        "string",
					"maxLength":   100,
					"description": "可选：指定生图模型标识，留空则自动路由已启用的生图模型",
				},
			},
		}),
	}, func(ctx context.Context, arguments agentcore.JSONValue) (agentcore.JSONValue, error) {
		var in generateImageArgs
		if err := decodeStrictToolArgs(arguments, "generate_image", &in); err != nil {
			return nil, err
		}
		prompt := strings.TrimSpace(in.Prompt)
		if prompt == "" {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", "prompt is required")
		}
		size := strings.TrimSpace(in.Size)
		if size == "" {
			size = "1024x1024"
		}
		n := in.N
		if n <= 0 {
			n = 1
		}
		if n > 4 {
			n = 4
		}

		var preferredModelID uint64
		if strings.TrimSpace(in.Model) == "" {
			preferredModelID = PreferredImageModelFromContext(ctx)
		}

		res, err := generate(ctx, GenerateImageToolInput{
			Prompt:  prompt,
			Size:    size,
			N:       n,
			Model:   strings.TrimSpace(in.Model),
			ModelID: preferredModelID,
		})
		if err != nil {
			return nil, agentcore.NewRecoverableToolError("image_generation_failed", "image generation failed; check AI provider configuration or prompt")
		}
		if len(res.Images) == 0 {
			return nil, agentcore.NewRecoverableToolError("empty_image_result", "image model returned no images")
		}

		var mdLines []string
		for idx, img := range res.Images {
			alt := "生成图片"
			if len(res.Images) > 1 {
				alt = fmt.Sprintf("生成图片 %d", idx+1)
			}
			mdLines = append(mdLines, fmt.Sprintf("![%s](%s)", alt, img.URL))
		}
		return agentcore.NewJSONValue(map[string]any{
			"images":   res.Images,
			"model":    res.Model,
			"markdown": strings.Join(mdLines, "\n\n"),
		})
	})
}
