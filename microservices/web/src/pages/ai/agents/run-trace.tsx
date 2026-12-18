import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { Space, Tag, Tooltip, Typography } from 'antd'
import { BranchesOutlined, FieldTimeOutlined } from '@ant-design/icons'
import type { AgentChildRunSummary, AgentRun, AgentStep, AgentToolCall } from '@/api/ai/agent'

const { Text } = Typography

interface RunTraceWaterfallProps {
  run: AgentRun
  steps: AgentStep[]
  toolCalls: AgentToolCall[]
  totalCost?: number
  childRuns?: AgentChildRunSummary[]
  onSelectRun?: (runId: number) => void
}

function fmtMs(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return '0ms'
  if (ms < 1000) return `${Math.round(ms)}ms`
  return `${(ms / 1000).toFixed(2)}s`
}

export default function RunTraceWaterfall({
  run,
  steps,
  toolCalls,
  totalCost,
  childRuns,
  onSelectRun,
}: RunTraceWaterfallProps) {
  const { t } = useTranslation()

  const trace = useMemo(() => {
    if (!steps.length) return null
    const parseTs = (v?: string) => (v ? new Date(v).getTime() : NaN)
    const starts = steps.map((s) => parseTs(s.started_at)).filter(Number.isFinite)
    const runStart = Number.isFinite(parseTs(run.started_at)) ? parseTs(run.started_at) : Math.min(...starts)
    const ends = steps.map((s) => parseTs(s.finished_at || s.started_at)).filter(Number.isFinite)
    const runEndRaw = Number.isFinite(parseTs(run.finished_at)) ? parseTs(run.finished_at) : Math.max(...ends, runStart + 1)
    const totalMs = Math.max(1, runEndRaw - runStart)

    let modelMs = 0
    let toolMs = 0
    let inputTokens = 0
    let outputTokens = 0

    const spans = steps.map((s) => {
      const st = Number.isFinite(parseTs(s.started_at)) ? parseTs(s.started_at) : runStart
      const en = Number.isFinite(parseTs(s.finished_at)) ? parseTs(s.finished_at) : st
      const dur = Math.max(0, en - st)
      if (s.kind === 'model') modelMs += dur
      else toolMs += dur
      inputTokens += s.input_tokens || 0
      outputTokens += s.output_tokens || 0
      const leftPct = Math.max(0, Math.min(98, ((st - runStart) / totalMs) * 100))
      const widthPct = Math.max(2, Math.min(100 - leftPct, (Math.max(dur, 1) / totalMs) * 100))
      return {
        id: s.id,
        ordinal: s.ordinal,
        kind: s.kind,
        status: s.status,
        label: s.name || (s.kind === 'model' ? 'LLM' : 'Tool'),
        durationMs: dur,
        tokens: (s.input_tokens || 0) + (s.output_tokens || 0),
        leftPct,
        widthPct,
      }
    })

    return {
      totalMs,
      modelMs,
      toolMs,
      inputTokens,
      outputTokens,
      toolCallCount: toolCalls.length,
      spans,
    }
  }, [run, steps, toolCalls])

  if (!trace) return null

  return (
    <div className="agent-trace-box" data-testid="agent-trace-waterfall">
      <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 8 }} wrap>
        <Space size={6}>
          <FieldTimeOutlined style={{ color: 'var(--c-primary)' }} />
          <Text strong style={{ fontSize: 13 }}>{t('执行轨迹瀑布图 (Trace)')}</Text>
        </Space>
        <Space size={4} wrap>
          <Tag color="blue" variant="filled">{t('总耗时')} {fmtMs(trace.totalMs)}</Tag>
          <Tag color="geekblue" variant="filled">{t('模型')} {fmtMs(trace.modelMs)}</Tag>
          <Tag color="green" variant="filled">{t('工具')} {fmtMs(trace.toolMs)} ({trace.toolCallCount})</Tag>
          <Tag color="purple" variant="filled">
            Tokens {trace.inputTokens + trace.outputTokens} ({trace.inputTokens}/{trace.outputTokens})
          </Tag>
          {typeof totalCost === 'number' && totalCost > 0 && (
            <Tag color="gold" variant="filled">
              ${totalCost.toFixed(4)}
            </Tag>
          )}
        </Space>
      </Space>

      <div>
        {trace.spans.map((sp) => {
          const kindColor = sp.status === 'failed'
            ? 'red'
            : sp.kind === 'model'
              ? 'blue'
              : sp.kind === 'compact'
                ? 'purple'
                : sp.kind === 'subagent'
                  ? 'cyan'
                  : 'green'
          const kindLabel = sp.kind === 'model'
            ? t('模型')
            : sp.kind === 'compact'
              ? t('压缩')
              : sp.kind === 'subagent'
                ? t('子Agent')
                : t('工具')
          return (
            <div key={sp.id} className="agent-trace-row">
              <Space size={4} style={{ overflow: 'hidden' }}>
                <Tag color={kindColor} variant="filled" style={{ marginInlineEnd: 0, fontSize: 11 }}>
                  #{sp.ordinal} {kindLabel}
                </Tag>
                <Text ellipsis style={{ fontSize: 12, maxWidth: 96 }} title={sp.label}>
                  {sp.label}
                </Text>
              </Space>
              <Tooltip title={`${sp.label} · ${fmtMs(sp.durationMs)}${sp.tokens > 0 ? ` · ${sp.tokens} tokens` : ''}`}>
                <div className="agent-trace-track">
                  <div
                    className={`agent-trace-span ${sp.status === 'failed' ? 'is-failed' : sp.kind === 'model' ? 'is-model' : 'is-tool'}`}
                    style={{ left: `${sp.leftPct}%`, width: `${sp.widthPct}%` }}
                  />
                </div>
              </Tooltip>
              <Text type="secondary" style={{ textAlign: 'right', fontSize: 11.5 }}>
                {fmtMs(sp.durationMs)}
              </Text>
            </div>
          )
        })}
      </div>

      {childRuns && childRuns.length > 0 && (
        <div style={{ marginTop: 12, paddingTop: 10, borderTop: '1px dashed var(--border-subtle, rgba(148,163,184,0.22))' }}>
          <Space size={6} style={{ marginBottom: 6 }}>
            <BranchesOutlined style={{ color: 'var(--c-primary)' }} />
            <Text strong style={{ fontSize: 12.5 }}>{t('子 Agent 调用树 (Run Tree · {{n}})', { n: childRuns.length })}</Text>
          </Space>
          <Space size={[6, 6]} wrap>
            {childRuns.map((cr) => (
              <Tag
                key={cr.id}
                color={cr.status === 'succeeded' ? 'success' : cr.status === 'failed' ? 'error' : 'processing'}
                style={{ cursor: onSelectRun ? 'pointer' : 'default', marginInlineEnd: 0 }}
                onClick={() => onSelectRun?.(cr.id)}
              >
                Run #{cr.id} (Agent #{cr.agent_definition_id}) · {cr.status}
              </Tag>
            ))}
          </Space>
        </div>
      )}
    </div>
  )
}
