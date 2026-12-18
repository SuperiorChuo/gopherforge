package agentcore

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const agentCoreTracerName = "go-admin-kit/ai/agentcore"

func agentTracer() trace.Tracer {
	return otel.Tracer(agentCoreTracerName)
}

func startAgentRunSpan(ctx context.Context, run AgentRun, version *AgentVersion) (context.Context, trace.Span) {
	attrs := []attribute.KeyValue{
		attribute.String("gen_ai.operation.name", "invoke_agent"),
		attribute.String("gen_ai.agent.id", fmt.Sprintf("%d", run.AgentDefinitionID)),
		attribute.Int64("gen_ai.agent.version_id", int64(run.AgentVersionID)),
		attribute.Int64("agent.run_id", int64(run.ID)),
		attribute.Int64("agent.tenant_id", int64(run.TenantID)),
		attribute.Int("agent.attempt", run.Attempt),
	}
	if run.ParentRunID != nil && *run.ParentRunID > 0 {
		attrs = append(attrs, attribute.Int64("agent.parent_run_id", int64(*run.ParentRunID)))
	}
	if version != nil {
		attrs = append(attrs, attribute.Int64("gen_ai.request.model_id", int64(version.ModelID)))
	}
	return agentTracer().Start(ctx, "gen_ai.agent.run",
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(attrs...),
	)
}

func startAgentModelSpan(ctx context.Context, run AgentRun, modelID uint64, stepOrdinal int, finalizing bool) (context.Context, trace.Span) {
	return agentTracer().Start(ctx, "gen_ai.chat",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("gen_ai.operation.name", "chat"),
			attribute.String("gen_ai.request.model", fmt.Sprintf("model:%d", modelID)),
			attribute.Int64("agent.run_id", int64(run.ID)),
			attribute.Int64("agent.tenant_id", int64(run.TenantID)),
			attribute.Int("agent.step_ordinal", stepOrdinal),
			attribute.Bool("agent.finalizing", finalizing),
		),
	)
}

func recordAgentModelSpanUsage(span trace.Span, resp ModelResponse) {
	if span == nil {
		return
	}
	attrs := []attribute.KeyValue{
		attribute.Int("gen_ai.usage.input_tokens", resp.Usage.InputTokens),
		attribute.Int("gen_ai.usage.output_tokens", resp.Usage.OutputTokens),
		attribute.Int("gen_ai.response.tool_calls", len(resp.ToolCalls)),
	}
	if resp.Usage.CacheReadTokens > 0 {
		attrs = append(attrs, attribute.Int("gen_ai.usage.cache_read.input_tokens", resp.Usage.CacheReadTokens))
	}
	if resp.Usage.CacheWriteTokens > 0 {
		attrs = append(attrs, attribute.Int("gen_ai.usage.cache_creation.input_tokens", resp.Usage.CacheWriteTokens))
	}
	if resp.Usage.ReasoningTokens > 0 {
		attrs = append(attrs, attribute.Int("gen_ai.usage.reasoning_tokens", resp.Usage.ReasoningTokens))
	}
	if resp.Usage.Cost > 0 {
		attrs = append(attrs, attribute.Float64("gen_ai.usage.cost", resp.Usage.Cost))
	}
	if resp.StopReason != "" {
		attrs = append(attrs, attribute.StringSlice("gen_ai.response.finish_reasons", []string{resp.StopReason}))
	}
	span.SetAttributes(attrs...)
}

func startAgentToolSpan(ctx context.Context, run AgentRun, stepOrdinal int, call ToolCall, parallel bool) (context.Context, trace.Span) {
	return agentTracer().Start(ctx, "gen_ai.execute_tool",
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(
			attribute.String("gen_ai.operation.name", "execute_tool"),
			attribute.String("gen_ai.tool.name", call.Name),
			attribute.String("gen_ai.tool.call.id", call.ID),
			attribute.Bool("gen_ai.tool.parallel", parallel),
			attribute.Int64("agent.run_id", int64(run.ID)),
			attribute.Int64("agent.tenant_id", int64(run.TenantID)),
			attribute.Int("agent.step_ordinal", stepOrdinal),
		),
	)
}

func startAgentCompactSpan(ctx context.Context, run AgentRun, stepOrdinal int) (context.Context, trace.Span) {
	return agentTracer().Start(ctx, "gen_ai.compact",
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(
			attribute.String("gen_ai.operation.name", "compact_context"),
			attribute.Int64("agent.run_id", int64(run.ID)),
			attribute.Int64("agent.tenant_id", int64(run.TenantID)),
			attribute.Int("agent.step_ordinal", stepOrdinal),
		),
	)
}

func startAgentSubAgentSpan(ctx context.Context, run AgentRun, stepOrdinal int, targetAgentID uint64, handoff bool) (context.Context, trace.Span) {
	op := SubAgentDelegateTool
	if handoff {
		op = SubAgentHandoffTool
	}
	return agentTracer().Start(ctx, "gen_ai.subagent",
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(
			attribute.String("gen_ai.operation.name", op),
			attribute.Int64("gen_ai.subagent.id", int64(targetAgentID)),
			attribute.Bool("gen_ai.subagent.handoff", handoff),
			attribute.Int64("agent.run_id", int64(run.ID)),
			attribute.Int64("agent.tenant_id", int64(run.TenantID)),
			attribute.Int("agent.step_ordinal", stepOrdinal),
		),
	)
}

func endSpanWithStatus(span trace.Span, err error) {
	if span == nil {
		return
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	} else {
		span.SetStatus(codes.Ok, "")
	}
	span.End()
}
