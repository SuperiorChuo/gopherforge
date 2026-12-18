import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { Button, Space, Spin, Tag, Tooltip, Typography } from 'antd'
import {
  ApiOutlined,
  AudioOutlined,
  BulbOutlined,
  CheckCircleOutlined,
  CheckOutlined,
  CopyOutlined,
  EyeOutlined,
  PauseCircleOutlined,
  PlayCircleOutlined,
  RobotOutlined,
  SoundOutlined,
  WarningOutlined,
} from '@ant-design/icons'
import { message } from '@/utils/feedback'
import StatusPill from '@/components/common/StatusPill'
import { subscribeCcEvents, type CcCallEvent } from '@/utils/ccSocket'
import {
  ackLiveAlert,
  getCallLiveTranscript,
  parseLiveAlertAckEvent,
  parseLiveAlertEvent,
  parseLiveAmdEvent,
  parseLiveAssistEvent,
  parseLiveTranscriptEvent,
  resolveEventCallId,
  startVoiceStream,
  stopVoiceStream,
  type LiveAlert,
  type LiveAssistSuggestion,
  type LiveTranscriptSegment,
} from '@/api/cc'

const { Text } = Typography

const MAX_SEGMENTS = 300
const MAX_SUGGESTIONS = 5

export interface LiveAiCopilotPanelProps {
  callId?: string | null
  onSupervisorAction?: (action: 'listen' | 'whisper' | 'barge', callId: string) => void
  compact?: boolean
}

function formatOffsetMs(ms?: number): string {
  if (typeof ms !== 'number' || !Number.isFinite(ms) || ms < 0) return ''
  const totalSec = Math.floor(ms / 1000)
  const m = Math.floor(totalSec / 60)
  const s = totalSec % 60
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
}

function formatScorePct(score: number): string {
  if (!Number.isFinite(score) || score <= 0) return '0%'
  const pct = score <= 1 ? Math.round(score * 100) : Math.round(score)
  return `${Math.min(100, Math.max(0, pct))}%`
}

function formatAmdBadge(
  amdResult: string,
  t: TFunction,
): { label: string; color: string } {
  const norm = amdResult.trim().toLowerCase()
  switch (norm) {
    case 'human':
      return { label: t('真人接通'), color: 'success' }
    case 'voicemail':
    case 'machine':
      return { label: t('语音信箱'), color: 'warning' }
    case 'empty':
    case 'vacant':
    case 'unallocated':
      return { label: t('空号'), color: 'error' }
    case 'unavailable':
    case 'powered_off':
    case 'suspended':
    case 'shutdown':
      return { label: t('关机/停机'), color: 'error' }
    case 'busy':
      return { label: t('占线'), color: 'orange' }
    default:
      return { label: amdResult, color: 'default' }
  }
}

function formatAlertKind(kind: LiveAlert['kind'], t: TFunction): string {
  switch (kind) {
    case 'compliance':
      return t('合规规则')
    case 'sentiment':
      return t('情绪')
    case 'amd':
      return t('AMD')
    default:
      return kind
  }
}

function formatSpeaker(speaker: string | undefined, t: TFunction): string {
  switch ((speaker || '').toLowerCase()) {
    case 'customer':
      return t('客户')
    case 'agent':
      return t('坐席')
    default:
      return t('未知')
  }
}

function mergeSegment(
  prev: LiveTranscriptSegment[],
  incoming: LiveTranscriptSegment,
): LiveTranscriptSegment[] {
  const bySeq = prev.findIndex((s) => s.seq === incoming.seq)
  if (bySeq >= 0) {
    const next = prev.slice()
    next[bySeq] = { ...next[bySeq], ...incoming }
    return next.slice(-MAX_SEGMENTS)
  }
  if (!incoming.is_final && prev.length > 0) {
    const last = prev[prev.length - 1]
    if (!last.is_final && last.speaker === incoming.speaker) {
      const next = prev.slice()
      next[next.length - 1] = { ...last, ...incoming }
      return next.slice(-MAX_SEGMENTS)
    }
  }
  const next = [...prev, incoming]
  next.sort((a, b) => a.seq - b.seq)
  return next.slice(-MAX_SEGMENTS)
}

function mergeSuggestions(
  prev: LiveAssistSuggestion[],
  incoming: LiveAssistSuggestion[],
): LiveAssistSuggestion[] {
  if (!incoming.length) return prev
  const map = new Map<string, LiveAssistSuggestion>()
  for (const item of incoming) {
    const k = item.document_id > 0 ? `doc:${item.document_id}` : `t:${item.title}`
    map.set(k, item)
  }
  for (const item of prev) {
    const k = item.document_id > 0 ? `doc:${item.document_id}` : `t:${item.title}`
    if (!map.has(k)) map.set(k, item)
  }
  return Array.from(map.values()).slice(0, MAX_SUGGESTIONS)
}

function mergeAlert(prev: LiveAlert[], incoming: LiveAlert): LiveAlert[] {
  const idx = prev.findIndex((a) => a.id === incoming.id)
  if (idx >= 0) {
    const next = prev.slice()
    next[idx] = { ...next[idx], ...incoming }
    return next
  }
  return [incoming, ...prev].slice(0, 50)
}

async function copyTextSafe(text: string): Promise<boolean> {
  try {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    /* fallback below */
  }
  if (typeof document === 'undefined') return false
  try {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    const ok = document.execCommand('copy')
    document.body.removeChild(ta)
    return ok
  } catch {
    return false
  }
}

interface LiveAiCopilotBodyProps {
  callId: string
  onSupervisorAction?: (action: 'listen' | 'whisper' | 'barge', callId: string) => void
  compact?: boolean
}

function LiveAiCopilotBody({ callId, onSupervisorAction, compact }: LiveAiCopilotBodyProps) {
  const { t } = useTranslation()
  const [loading, setLoading] = useState(true)
  const [streaming, setStreaming] = useState(false)
  const [streamBusy, setStreamBusy] = useState(false)
  const [amdResult, setAmdResult] = useState('')
  const [amdLatencyMs, setAmdLatencyMs] = useState<number | undefined>(undefined)
  const [segments, setSegments] = useState<LiveTranscriptSegment[]>([])
  const [suggestions, setSuggestions] = useState<LiveAssistSuggestion[]>([])
  const [alerts, setAlerts] = useState<LiveAlert[]>([])
  const [ackingIds, setAckingIds] = useState<Record<number, boolean>>({})
  const [copiedId, setCopiedId] = useState<number | null>(null)

  const transcriptRef = useRef<HTMLDivElement | null>(null)
  const shouldStickBottomRef = useRef(true)
  const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  useEffect(() => {
    return () => {
      if (copyTimerRef.current) clearTimeout(copyTimerRef.current)
    }
  }, [])

  // 初始拉取当前通话的实时转写快照、流式 AMD 与告警（异步回调中更新状态，零 set-state-in-effect）
  useEffect(() => {
    let alive = true
    void Promise.resolve()
      .then(() => getCallLiveTranscript(callId, { silent: true }))
      .then((res) => {
        if (!alive) return
        setStreaming(Boolean(res.streaming))
        setAmdResult(res.amd_result || '')
        setAmdLatencyMs(typeof res.amd_latency_ms === 'number' ? res.amd_latency_ms : undefined)
        setSegments((res.segments ?? []).slice(-MAX_SEGMENTS))
        setAlerts(res.alerts ?? [])
        if (Array.isArray(res.suggestions) && res.suggestions.length > 0) {
          setSuggestions(res.suggestions.slice(0, MAX_SUGGESTIONS))
        }
        setLoading(false)
      })
      .catch(() => {
        if (!alive) return
        setLoading(false)
      })
    return () => {
      alive = false
    }
  }, [callId])

  // 订阅 Phase 1 实时 WS 事件：双轨转写 / 知识库话术 / 实时合规告警 / AMD / 语音流开关
  useEffect(() => {
    const unsub = subscribeCcEvents((ev: CcCallEvent) => {
      const targetCallId = resolveEventCallId(ev)
      if (ev.type === 'call.alert.acked') {
        const ack = parseLiveAlertAckEvent(ev)
        if (!ack) return
        setAlerts((prev) =>
          prev.map((a) =>
            a.id === ack.id
              ? { ...a, acknowledged: true, acknowledged_by: ack.acknowledged_by ?? a.acknowledged_by }
              : a,
          ),
        )
        return
      }
      if (targetCallId && targetCallId !== callId) return

      switch (ev.type) {
        case 'voice.stream.started':
          setStreaming(true)
          break
        case 'voice.stream.stopped':
          setStreaming(false)
          break
        case 'call.amd': {
          const amd = parseLiveAmdEvent(ev)
          if (amd) {
            setAmdResult(amd.amd_result)
            if (amd.amd_latency_ms != null) setAmdLatencyMs(amd.amd_latency_ms)
          }
          break
        }
        case 'call.transcript': {
          const seg = parseLiveTranscriptEvent(ev)
          if (seg) setSegments((prev) => mergeSegment(prev, seg))
          break
        }
        case 'call.assist': {
          const items = parseLiveAssistEvent(ev)
          if (items.length) setSuggestions((prev) => mergeSuggestions(prev, items))
          break
        }
        case 'call.alert': {
          const al = parseLiveAlertEvent(ev)
          if (al) setAlerts((prev) => mergeAlert(prev, al))
          break
        }
        default:
          break
      }
    })
    return unsub
  }, [callId])

  // 新片段到达时自动滚到底部（用户手动向上翻看时暂停强拉）
  useEffect(() => {
    const el = transcriptRef.current
    if (!el || !shouldStickBottomRef.current) return
    el.scrollTop = el.scrollHeight
  }, [segments])

  const handleTranscriptScroll = () => {
    const el = transcriptRef.current
    if (!el) return
    const distanceFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight
    shouldStickBottomRef.current = distanceFromBottom <= 48
  }

  const handleToggleStream = async () => {
    if (streamBusy) return
    setStreamBusy(true)
    try {
      const res = streaming
        ? await stopVoiceStream(callId)
        : await startVoiceStream(callId)
      const nextState = typeof res?.streaming === 'boolean' ? res.streaming : !streaming
      setStreaming(nextState)
      message.success(nextState ? t('已开启实时 AI 语音分析') : t('已停止实时 AI 语音分析'))
    } catch (e) {
      message.error((e as Error)?.message || t('切换实时 AI 语音失败'))
    } finally {
      setStreamBusy(false)
    }
  }

  const handleAckAlert = async (alertId: number) => {
    if (ackingIds[alertId]) return
    setAckingIds((prev) => ({ ...prev, [alertId]: true }))
    try {
      const res = await ackLiveAlert(alertId)
      setAlerts((prev) =>
        prev.map((a) =>
          a.id === alertId
            ? { ...a, acknowledged: true, acknowledged_by: res?.acknowledged_by ?? a.acknowledged_by }
            : a,
        ),
      )
      message.success(t('已确认实时告警'))
    } catch (e) {
      message.error((e as Error)?.message || t('确认告警失败'))
    } finally {
      setAckingIds((prev) => ({ ...prev, [alertId]: false }))
    }
  }

  const handleCopySuggestion = async (item: LiveAssistSuggestion) => {
    const ok = await copyTextSafe(item.content)
    if (ok) {
      setCopiedId(item.document_id)
      message.success(t('话术已复制到剪贴板'))
      if (copyTimerRef.current) clearTimeout(copyTimerRef.current)
      copyTimerRef.current = setTimeout(() => setCopiedId(null), 1800)
    } else {
      message.error(t('复制失败，请手动复制'))
    }
  }

  const amdMeta = amdResult ? formatAmdBadge(amdResult, t) : null
  const unackedAlerts = alerts.filter((a) => !a.acknowledged)
  const hasInterim = segments.some((s) => !s.is_final)

  return (
    <div
      className="cc-live-copilot-panel"
      style={{
        display: 'flex',
        flexDirection: 'column',
        gap: compact ? 10 : 12,
      }}
    >
      {/* 顶部状态栏：标题 + 流状态胶囊 + 流式 AMD 徽标 + 开关 */}
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 8,
          flexWrap: 'wrap',
          paddingBottom: 10,
          borderBottom: '1px solid var(--border-hairline, rgba(148, 163, 184, 0.14))',
        }}
      >
        <Space size={8} wrap>
          <Space size={6}>
            <RobotOutlined style={{ color: 'var(--c-primary)', fontSize: 15 }} />
            <span style={{ fontWeight: 600, fontSize: 14 }}>{t('AI 实时副驾驶')}</span>
          </Space>
          <StatusPill
            tone={streaming ? 'success' : 'muted'}
            label={streaming ? 'AI 实时语音中' : '未开启'}
            pulse={streaming}
          />
          {amdMeta && (
            <Tooltip
              title={
                amdLatencyMs != null
                  ? t('流式 AMD 判定耗时 {{ms}} ms', { ms: amdLatencyMs })
                  : t('流式 AMD 判定结果')
              }
            >
              <Tag
                color={amdMeta.color}
                variant="filled"
                icon={<SoundOutlined />}
                style={{ marginInlineEnd: 0, fontVariantNumeric: 'tabular-nums' }}
              >
                {amdMeta.label}
                {amdLatencyMs != null ? ` · ${amdLatencyMs}ms` : ''}
              </Tag>
            </Tooltip>
          )}
        </Space>
        <Button
          size="small"
          type={streaming ? 'default' : 'primary'}
          danger={streaming}
          icon={streaming ? <PauseCircleOutlined /> : <PlayCircleOutlined />}
          loading={streamBusy}
          onClick={() => void handleToggleStream()}
        >
          {streaming ? t('停止实时 AI 语音') : t('开启实时 AI 语音')}
        </Button>
      </div>

      {loading ? (
        <div style={{ padding: compact ? 20 : 28, textAlign: 'center' }}>
          <Spin size="small" />
        </div>
      ) : (
        <>
          {/* 实时合规 / 情绪告警条（优先置顶展示） */}
          {alerts.length > 0 && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                <Space size={6}>
                  <WarningOutlined style={{ color: unackedAlerts.length > 0 ? 'var(--c-error)' : 'var(--text-secondary)' }} />
                  <Text strong style={{ fontSize: 12 }}>
                    {t('实时合规告警')}
                  </Text>
                  {unackedAlerts.length > 0 && (
                    <Tag color="error" variant="filled" style={{ marginInlineEnd: 0, fontVariantNumeric: 'tabular-nums' }}>
                      {t('{{n}} 条待确认', { n: unackedAlerts.length })}
                    </Tag>
                  )}
                </Space>
              </div>
              {alerts.map((al) => {
                const isCritical = al.severity === 'critical'
                const isWarn = al.severity === 'warn'
                const borderAccent = isCritical
                  ? 'var(--c-error-strong, #b91c1c)'
                  : isWarn
                    ? 'var(--c-warning, #d97706)'
                    : 'var(--c-primary, #2563eb)'
                const bgTint = al.acknowledged
                  ? 'var(--surface-subtle, rgba(148, 163, 184, 0.05))'
                  : isCritical
                    ? 'rgba(220, 38, 38, 0.09)'
                    : isWarn
                      ? 'rgba(217, 119, 6, 0.10)'
                      : 'rgba(37, 99, 235, 0.08)'
                return (
                  <div
                    key={al.id}
                    role="alert"
                    style={{
                      padding: '8px 10px',
                      borderRadius: 8,
                      border: `1px solid ${al.acknowledged ? 'var(--border-hairline, rgba(148, 163, 184, 0.16))' : borderAccent}`,
                      borderLeftWidth: 3,
                      borderLeftColor: borderAccent,
                      background: bgTint,
                      opacity: al.acknowledged ? 0.72 : 1,
                    }}
                  >
                    <div
                      style={{
                        display: 'flex',
                        alignItems: 'flex-start',
                        justifyContent: 'space-between',
                        gap: 8,
                        flexWrap: 'wrap',
                      }}
                    >
                      <div style={{ minWidth: 0, flex: '1 1 180px' }}>
                        <Space size={6} wrap>
                          <Tag
                            color={isCritical ? 'error' : isWarn ? 'warning' : 'processing'}
                            variant="filled"
                            style={{ marginInlineEnd: 0, fontSize: 11 }}
                          >
                            {isCritical ? t('高危') : isWarn ? t('预警') : t('提示')}
                          </Tag>
                          <Tag variant="filled" style={{ marginInlineEnd: 0, fontSize: 11 }}>
                            {formatAlertKind(al.kind, t)}
                          </Tag>
                          <Text strong style={{ fontSize: 12 }}>
                            {al.rule_name}
                          </Text>
                          {al.speaker && (
                            <Text type="secondary" style={{ fontSize: 11 }}>
                              · {formatSpeaker(al.speaker, t)}
                            </Text>
                          )}
                        </Space>
                        {al.matched_text && (
                          <div
                            style={{
                              marginTop: 4,
                              fontSize: 12,
                              lineHeight: 1.5,
                              wordBreak: 'break-word',
                            }}
                          >
                            「{al.matched_text}」
                          </div>
                        )}
                      </div>
                      <Space size={4} wrap>
                        {onSupervisorAction && (
                          <>
                            <Tooltip title={t('监听')}>
                              <Button
                                size="small"
                                icon={<EyeOutlined />}
                                onClick={() => onSupervisorAction('listen', al.call_id || callId)}
                              >
                                {t('监听')}
                              </Button>
                            </Tooltip>
                            <Tooltip title={t('耳语')}>
                              <Button
                                size="small"
                                icon={<AudioOutlined />}
                                onClick={() => onSupervisorAction('whisper', al.call_id || callId)}
                              >
                                {t('耳语')}
                              </Button>
                            </Tooltip>
                            <Tooltip title={t('强插')}>
                              <Button
                                size="small"
                                danger
                                icon={<ApiOutlined />}
                                onClick={() => onSupervisorAction('barge', al.call_id || callId)}
                              >
                                {t('强插')}
                              </Button>
                            </Tooltip>
                          </>
                        )}
                        {al.acknowledged ? (
                          <Tag color="success" icon={<CheckCircleOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
                            {t('已确认')}
                          </Tag>
                        ) : (
                          <Button
                            size="small"
                            type="primary"
                            ghost
                            loading={!!ackingIds[al.id]}
                            onClick={() => void handleAckAlert(al.id)}
                          >
                            {t('确认告警')}
                          </Button>
                        )}
                      </Space>
                    </div>
                  </div>
                )
              })}
            </div>
          )}

          {/* 双轨实时转写气泡流 */}
          <div className="cc-workbench-inset" style={{ padding: compact ? '10px 10px' : '10px 12px' }}>
            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                marginBottom: 8,
              }}
            >
              <Space size={6}>
                <AudioOutlined style={{ color: 'var(--c-primary)', fontSize: 13 }} />
                <Text strong style={{ fontSize: 12 }}>
                  {t('实时双轨转写')}
                </Text>
                <span className="cell-dim" style={{ fontSize: 11, fontVariantNumeric: 'tabular-nums' }}>
                  ({segments.length})
                </span>
              </Space>
              {hasInterim && (
                <Tag color="processing" variant="filled" style={{ marginInlineEnd: 0, fontSize: 11 }}>
                  {t('实时识别中…')}
                </Tag>
              )}
            </div>

            <div
              ref={transcriptRef}
              onScroll={handleTranscriptScroll}
              style={{
                maxHeight: compact ? 200 : 260,
                minHeight: 96,
                overflowY: 'auto',
                display: 'flex',
                flexDirection: 'column',
                gap: 8,
                paddingRight: 4,
              }}
            >
              {segments.length === 0 ? (
                <div
                  className="cell-dim"
                  style={{
                    padding: '24px 8px',
                    textAlign: 'center',
                    fontSize: 12,
                  }}
                >
                  {streaming
                    ? t('正在监听双轨语音流，等待转写内容…')
                    : t('点击右上角「开启实时 AI 语音」开始双轨转写与话术辅助')}
                </div>
              ) : (
                segments.map((seg) => {
                  const isAgent = seg.speaker === 'agent'
                  const tsLabel = formatOffsetMs(seg.started_ms)
                  return (
                    <div
                      key={`${seg.seq}-${seg.id ?? 'live'}`}
                      style={{
                        display: 'flex',
                        flexDirection: 'column',
                        alignItems: isAgent ? 'flex-end' : 'flex-start',
                      }}
                    >
                      <div
                        style={{
                          display: 'flex',
                          alignItems: 'center',
                          gap: 6,
                          marginBottom: 3,
                          fontSize: 11,
                        }}
                      >
                        <span
                          style={{
                            fontWeight: 600,
                            color: isAgent ? 'var(--c-primary)' : 'var(--text-secondary)',
                          }}
                        >
                          {formatSpeaker(seg.speaker, t)}
                        </span>
                        {tsLabel && (
                          <span className="cell-dim cell-mono" style={{ fontSize: 10 }}>
                            {tsLabel}
                          </span>
                        )}
                        {!seg.is_final && (
                          <span style={{ color: 'var(--c-primary)', fontSize: 10 }}>
                            {t('识别中…')}
                          </span>
                        )}
                      </div>
                      <div
                        style={{
                          maxWidth: '86%',
                          padding: '7px 11px',
                          borderRadius: isAgent ? '12px 12px 3px 12px' : '12px 12px 12px 3px',
                          fontSize: 12.5,
                          lineHeight: 1.55,
                          wordBreak: 'break-word',
                          background: isAgent
                            ? 'rgba(37, 99, 235, 0.12)'
                            : 'var(--surface-elevated, rgba(148, 163, 184, 0.12))',
                          border: seg.is_final
                            ? isAgent
                              ? '1px solid rgba(37, 99, 235, 0.24)'
                              : '1px solid var(--border-hairline, rgba(148, 163, 184, 0.18))'
                            : '1px dashed var(--c-primary, #2563eb)',
                          fontStyle: seg.is_final ? 'normal' : 'italic',
                          opacity: seg.is_final ? 1 : 0.85,
                        }}
                      >
                        {seg.text}
                      </div>
                    </div>
                  )
                })
              )}
            </div>
          </div>

          {/* 实时知识库推荐话术条 */}
          <div className="cc-workbench-inset" style={{ padding: compact ? '10px 10px' : '10px 12px' }}>
            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                marginBottom: 8,
              }}
            >
              <Space size={6}>
                <BulbOutlined style={{ color: 'var(--c-warning)', fontSize: 13 }} />
                <Text strong style={{ fontSize: 12 }}>
                  {t('实时知识库推荐')}
                </Text>
                {suggestions.length > 0 && (
                  <span className="cell-dim" style={{ fontSize: 11, fontVariantNumeric: 'tabular-nums' }}>
                    ({suggestions.length})
                  </span>
                )}
              </Space>
            </div>

            {suggestions.length === 0 ? (
              <div className="cell-dim" style={{ fontSize: 12, padding: '6px 2px' }}>
                {t('通话中将根据客户提问自动推送推荐话术')}
              </div>
            ) : (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                {suggestions.map((item) => {
                  const isCopied = copiedId === item.document_id
                  return (
                    <div
                      key={`${item.document_id}-${item.title}`}
                      style={{
                        padding: '8px 10px',
                        borderRadius: 8,
                        border: '1px solid var(--border-hairline, rgba(148, 163, 184, 0.16))',
                        background: 'var(--surface-subtle, rgba(148, 163, 184, 0.04))',
                      }}
                    >
                      <div
                        style={{
                          display: 'flex',
                          alignItems: 'center',
                          justifyContent: 'space-between',
                          gap: 8,
                          marginBottom: 4,
                        }}
                      >
                        <Space size={6} style={{ minWidth: 0, flex: 1 }}>
                          <Text strong ellipsis style={{ fontSize: 12.5 }}>
                            {item.title}
                          </Text>
                          <Tag
                            color="blue"
                            variant="filled"
                            style={{ marginInlineEnd: 0, fontSize: 11, fontVariantNumeric: 'tabular-nums' }}
                          >
                            {formatScorePct(item.score)}
                          </Tag>
                        </Space>
                        <Button
                          size="small"
                          type={isCopied ? 'primary' : 'default'}
                          icon={isCopied ? <CheckOutlined /> : <CopyOutlined />}
                          onClick={() => void handleCopySuggestion(item)}
                        >
                          {isCopied ? t('已复制') : t('复制话术')}
                        </Button>
                      </div>
                      <div
                        className="cell-dim"
                        style={{
                          fontSize: 12,
                          lineHeight: 1.55,
                          wordBreak: 'break-word',
                        }}
                      >
                        {item.content}
                      </div>
                    </div>
                  )
                })}
              </div>
            )}
          </div>
        </>
      )}
    </div>
  )
}

export default function LiveAiCopilotPanel({
  callId,
  onSupervisorAction,
  compact,
}: LiveAiCopilotPanelProps) {
  const { t } = useTranslation()
  const activeId = (callId || '').trim()

  if (!activeId) {
    return (
      <div
        className="cc-live-copilot-panel"
        style={{
          display: 'flex',
          flexDirection: 'column',
          gap: 10,
        }}
      >
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            gap: 8,
            paddingBottom: 8,
            borderBottom: '1px solid var(--border-hairline, rgba(148, 163, 184, 0.14))',
          }}
        >
          <Space size={8}>
            <RobotOutlined style={{ color: 'var(--c-primary)', fontSize: 15 }} />
            <span style={{ fontWeight: 600, fontSize: 14 }}>{t('AI 实时副驾驶')}</span>
            <StatusPill tone="muted" label="未开启" pulse={false} />
          </Space>
        </div>
        <div
          className="cell-dim"
          style={{
            padding: compact ? '14px 8px' : '22px 10px',
            textAlign: 'center',
            fontSize: 12.5,
          }}
        >
          {t('当前无进行中的通话，接通后自动展示双轨实时转写、知识库话术推荐与合规告警')}
        </div>
      </div>
    )
  }

  return (
    <LiveAiCopilotBody
      key={activeId}
      callId={activeId}
      onSupervisorAction={onSupervisorAction}
      compact={compact}
    />
  )
}
