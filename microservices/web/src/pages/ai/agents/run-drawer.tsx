import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Alert, Button, Collapse, Descriptions, Drawer, Dropdown, Input, Space, Spin, Table, Tag, Tooltip, Typography } from 'antd'
import { CheckOutlined, CloseOutlined, DownloadOutlined, MessageOutlined, ReloadOutlined, SendOutlined, StopOutlined, ToolOutlined } from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import {
  approveAgentRun,
  cancelAgentRun,
  createAgentRun,
  getAgentRun,
  rejectAgentRun,
  watchAgentRunEvents,
  type AgentModelDelta,
  type AgentRunDetails,
  type AgentStep,
  type AgentToolApproval,
  type AgentToolCall,
} from '@/api/ai/agent'
import AiMarkdown from '@/components/common/AiMarkdown'
import GlassEmpty from '@/components/common/GlassEmpty'
import StatusPill from '@/components/common/StatusPill'
import { GlassActionButton, GlassButton } from '@/components/liquid-glass'
import { usePermission } from '@/hooks/usePermission'
import { formatDateTime } from '@/utils/format'
import { message } from '@/utils/feedback'
import { canCancelRun, runStatusMeta, stepStatusMeta } from './_shared'
import AgentCitationsPanel from './citations'
import { extractRunCitations } from './citation-utils'
import RunEvents from './run-events'
import RunTraceWaterfall from './run-trace'
import '@/styles/ai-studio.css'

const ACTIVE_STATUSES = new Set(['queued', 'running', 'cancelling', 'waiting_approval'])

/** 事件流驱动的详情刷新最小间隔：后端单轮可推 200 条事件，逐帧刷新会变成请求风暴。 */
const SSE_REFRESH_MIN_INTERVAL_MS = 1000

const newFollowUpIdempotencyKey = () => `web-followup-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`

function formatJSONBlock(value: unknown): string {
  if (value === undefined || value === null) return '{}'
  if (typeof value === 'string') {
    try {
      return JSON.stringify(JSON.parse(value), null, 2)
    } catch {
      return value
    }
  }
  try {
    return JSON.stringify(value, null, 2)
  } catch {
    return String(value)
  }
}

function durationLabel(startedAt?: string, finishedAt?: string): string | null {
  if (!startedAt || !finishedAt) return null
  const ms = new Date(finishedAt).getTime() - new Date(startedAt).getTime()
  if (!Number.isFinite(ms) || ms < 0) return null
  return ms < 1000 ? `${ms}ms` : `${(ms / 1000).toFixed(2)}s`
}

const approvalStatusColor: Record<AgentToolApproval['status'], string> = {
  pending: 'gold',
  approved: 'success',
  rejected: 'error',
  cancelled: 'default',
}

interface RunDrawerProps {
  runId: number | null
  open: boolean
  onClose: () => void
  onChanged?: () => void
  onSelectRun?: (runId: number) => void
}

/**
 * Run 详情抽屉：基本信息 + HITL 人工审批确认 + 实时流式输出 + 多轮会话上下文/追问 +
 * 工具调用参数/结果观测 + 步骤表 + 事件时间线。
 * 活跃 Run 挂一条 SSE 长流（实时接收 model.delta 增量帧与持久化事件，done 后关流）；
 * 断线不自动重连，回落到手动刷新，避免前端重连风暴。
 */
export default function RunDrawer({ runId, open, onClose, onChanged, onSelectRun }: RunDrawerProps) {
  const { t } = useTranslation()
  const { hasPerm } = usePermission()
  const canRun = hasPerm('ai:agent:run')
  const canApprove = hasPerm('ai:agent:approve')

  const [overrideState, setOverrideState] = useState<{
    baseRunId: number | null
    open: boolean
    id: number
  } | null>(null)
  const overrideRunId =
    overrideState && overrideState.baseRunId === runId && overrideState.open === open
      ? overrideState.id
      : null
  const effectiveRunId = overrideRunId ?? runId
  const currentOpenRunId = open ? effectiveRunId : null

  const [prevOpenRunId, setPrevOpenRunId] = useState<number | null>(currentOpenRunId)
  const [details, setDetails] = useState<AgentRunDetails | null>(null)
  const [loading, setLoading] = useState(currentOpenRunId !== null)
  const [loadError, setLoadError] = useState(false)
  const refreshIDRef = useRef(0)
  const [liveRunId, setLiveRunId] = useState<number | null>(null)
  const live = currentOpenRunId !== null && liveRunId === currentOpenRunId
  const [cancelling, setCancelling] = useState(false)
  const [approvalReason, setApprovalReason] = useState('')
  const [decisionAction, setDecisionAction] = useState<'approve' | 'reject' | null>(null)
  const [streamText, setStreamText] = useState('')
  const streamStepRef = useRef<number | null>(null)
  const [followUpInput, setFollowUpInput] = useState('')
  const [followUpSubmitting, setFollowUpSubmitting] = useState(false)
  const followUpKeyRef = useRef<{ draft: string; key: string } | null>(null)
  const streamRef = useRef<AbortController | null>(null)
  // 事件流刷新节流的计时器与上次刷新时刻（声明在使用它们的 stopStream 之前，避免阅读时误判先后）。
  const refreshTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const lastRefreshAtRef = useRef(0)
  const onChangedRef = useRef(onChanged)
  useLayoutEffect(() => {
    onChangedRef.current = onChanged
  }, [onChanged])

  if (currentOpenRunId !== prevOpenRunId) {
    setPrevOpenRunId(currentOpenRunId)
    setDetails(null)
    setLoading(currentOpenRunId !== null)
    setLoadError(false)
    setStreamText('')
    setFollowUpInput('')
    setApprovalReason('')
    setLiveRunId(null)
  }

  const selectRun = useCallback((nextId: number) => {
    if (onSelectRun) {
      setOverrideState(null)
      onSelectRun(nextId)
    } else {
      setOverrideState({ baseRunId: runId, open, id: nextId })
    }
  }, [onSelectRun, open, runId])

  const abortStream = useCallback(() => {
    streamRef.current?.abort()
    streamRef.current = null
    if (refreshTimerRef.current !== null) {
      clearTimeout(refreshTimerRef.current)
      refreshTimerRef.current = null
    }
  }, [])

  const stopStream = useCallback(() => {
    abortStream()
    setLiveRunId(null)
  }, [abortStream])

  const refresh = useCallback(async (id: number, silent = false) => {
    const requestID = ++refreshIDRef.current
    if (!silent) setLoading(true)
    try {
      const next = await getAgentRun(id)
      if (next.run.id !== id) throw new Error('invalid run details')
      if (requestID === refreshIDRef.current) {
        setDetails(next)
        setLoadError(false)
        if (next.run.output || !ACTIVE_STATUSES.has(next.run.status)) {
          setStreamText('')
          streamStepRef.current = null
        }
      }
      // 迟到详情不能为已关闭或已切换的Run重新打开SSE。
      return requestID === refreshIDRef.current ? next : null
    } catch {
      // Request layer already reports the server message.
      if (requestID === refreshIDRef.current && !silent) setLoadError(true)
      return null
    } finally {
      if (requestID === refreshIDRef.current) setLoading(false)
    }
  }, [])

  // 事件流的刷新节流（前沿+尾沿）。后端单轮可一次推最多 200 条事件，逐帧各拉一次全量详情
  // 会瞬间产生 200 个并发请求且只有最后一个有用；节流后至多每 SSE_REFRESH_MIN_INTERVAL_MS 一次，
  // 尾沿保证最后一条仍会落到界面上。
  const scheduleStreamRefresh = useCallback((id: number) => {
    const elapsed = Date.now() - lastRefreshAtRef.current
    if (elapsed >= SSE_REFRESH_MIN_INTERVAL_MS) {
      lastRefreshAtRef.current = Date.now()
      void refresh(id, true)
      return
    }
    if (refreshTimerRef.current !== null) return
    refreshTimerRef.current = setTimeout(() => {
      refreshTimerRef.current = null
      lastRefreshAtRef.current = Date.now()
      void refresh(id, true)
    }, SSE_REFRESH_MIN_INTERVAL_MS - elapsed)
  }, [refresh])

  const ensureStream = useCallback(
    (runDetails: AgentRunDetails) => {
      if (streamRef.current) return
      if (!ACTIVE_STATUSES.has(runDetails.run.status)) return
      const controller = new AbortController()
      streamRef.current = controller
      setLiveRunId(runDetails.run.id)
      const lastEventId = runDetails.events.length
        ? Math.max(...runDetails.events.map((event) => event.id))
        : undefined
      void watchAgentRunEvents(runDetails.run.id, lastEventId, controller.signal, (frame) => {
        if (streamRef.current !== controller) return
        if (frame.event === 'model.delta') {
          const payload = frame.data as Partial<AgentModelDelta>
          if (typeof payload.delta === 'string' && payload.delta.length > 0) {
            const ordinal = typeof payload.step_ordinal === 'number' ? payload.step_ordinal : null
            if (ordinal !== null && streamStepRef.current !== null && streamStepRef.current !== ordinal) {
              streamStepRef.current = ordinal
              setStreamText(payload.delta)
            } else {
              if (ordinal !== null) streamStepRef.current = ordinal
              setStreamText((prev) => prev + payload.delta)
            }
          }
          return
        }
        if (frame.event === 'error') {
          message?.warning?.(t('事件流中断，可手动刷新查看最新状态'))
          stopStream()
          return
        }
        if (frame.event === 'done') {
          void refresh(runDetails.run.id, true).finally(() => {
            // 用户可能在刷新完成前切换到另一个 Run；不能误停新流。
            if (streamRef.current !== controller) return
            stopStream()
            onChangedRef.current?.()
          })
          return
        }
        scheduleStreamRefresh(runDetails.run.id)
      }).catch(() => {
        // 断线（网络/网关超时）不当作错误弹窗，保留已加载数据并停止 live。
      }).finally(() => {
        // 正常 EOF 也必须收尾：网关/服务端可能在**未发 done 帧**的情况下干净收流，
        // 只挂 .catch 会让界面永远停在"实时跟踪中"，且 ensureStream 不会再重连。
        if (streamRef.current === controller) stopStream()
      })
    },
    [refresh, scheduleStreamRefresh, stopStream, t],
  )

  useEffect(() => {
    streamStepRef.current = null
    followUpKeyRef.current = null
    if (!open || effectiveRunId === null) {
      abortStream()
      refreshIDRef.current += 1
      return
    }
    abortStream()
    const requestID = ++refreshIDRef.current
    void (async () => {
      try {
        const next = await getAgentRun(effectiveRunId)
        if (next.run.id !== effectiveRunId) throw new Error('invalid run details')
        if (requestID !== refreshIDRef.current) return
        setDetails(next)
        setLoadError(false)
        if (next.run.output || !ACTIVE_STATUSES.has(next.run.status)) {
          setStreamText('')
          streamStepRef.current = null
        }
        setLoading(false)
        ensureStream(next)
      } catch {
        if (requestID === refreshIDRef.current) {
          setLoadError(true)
          setLoading(false)
        }
      }
    })()
    return () => {
      refreshIDRef.current += 1
      abortStream()
    }
  }, [open, effectiveRunId, abortStream, ensureStream])

  const handleCancel = async () => {
    if (effectiveRunId === null) return
    setCancelling(true)
    try {
      await cancelAgentRun(effectiveRunId)
      await refresh(effectiveRunId, true)
      onChanged?.()
      message?.success?.(t('已请求取消'))
    } catch {
      // Request layer already reports the server message.
    } finally {
      setCancelling(false)
    }
  }

  const handleApprovalDecision = async (approve: boolean, approvalID: number): Promise<boolean> => {
    if (effectiveRunId === null || decisionAction !== null) return false
    setDecisionAction(approve ? 'approve' : 'reject')
    try {
      const payload = { approval_id: approvalID, reason: approvalReason.trim() || undefined }
      if (approve) {
        await approveAgentRun(effectiveRunId, payload)
      } else {
        await rejectAgentRun(effectiveRunId, payload)
      }
      setApprovalReason('')
      const next = await refresh(effectiveRunId, true)
      if (next) ensureStream(next)
      onChanged?.()
      if (approve) {
        message?.success?.(t('审批已通过，Agent 将继续执行'))
      } else {
        message?.success?.(t('已拒绝本次工具调用'))
      }
      return true
    } catch {
      // Request layer already reports the server message.
      return false
    } finally {
      setDecisionAction(null)
    }
  }

  const handleFollowUp = async () => {
    if (!details || followUpSubmitting) return
    const trimmed = followUpInput.trim()
    if (!trimmed) {
      message?.warning?.(t('请输入追问内容'))
      return
    }
    setFollowUpSubmitting(true)
    try {
      // 同一追问草稿失败重试复用同一幂等键，防止网络超时重试产生双倍扣费。
      let key = followUpKeyRef.current?.draft === trimmed ? followUpKeyRef.current.key : ''
      if (!key) {
        key = newFollowUpIdempotencyKey()
        followUpKeyRef.current = { draft: trimmed, key }
      }
      const options = details.run.session_id
        ? { session_id: details.run.session_id }
        : { parent_run_id: details.run.id, create_session: true }
      const result = await createAgentRun(details.definition.id, trimmed, key, options)
      setFollowUpInput('')
      followUpKeyRef.current = null
      onChanged?.()
      selectRun(result.run.id)
      message?.success?.(result.reused ? t('复用同幂等键的运行') : t('已发起新一轮追问'))
    } catch {
      // Request layer already reports the server message.
    } finally {
      setFollowUpSubmitting(false)
    }
  }

  const exportRun = (format: 'markdown' | 'json') => {
    if (!details) return
    let content = ''
    let mime = 'text/plain;charset=utf-8'
    let ext = 'md'
    if (format === 'json') {
      content = JSON.stringify(details, null, 2)
      mime = 'application/json;charset=utf-8'
      ext = 'json'
    } else {
      const lines: string[] = [
        `# Agent Run #${details.run.id} — ${details.definition.name}`,
        '',
        `- **Status**: ${details.run.status}`,
        `- **Version**: v${details.version.version}`,
        `- **Created**: ${formatDateTime(details.run.created_at)}`,
        details.run.finished_at ? `- **Finished**: ${formatDateTime(details.run.finished_at)}` : '',
        '',
        '## Input',
        '',
        details.run.input,
        '',
        '## Output',
        '',
        details.run.output || details.run.error_message || '(none)',
      ]
      if (details.tool_calls?.length) {
        lines.push('', '## Tool Calls', '')
        for (const tc of details.tool_calls) {
          lines.push(`### ${tc.tool_name} (${tc.status})`, '', '```json', formatJSONBlock(tc.arguments), '```', '', '```json', formatJSONBlock(tc.result), '```', '')
        }
      }
      content = lines.filter((l) => l !== undefined).join('\n')
    }
    const blob = new Blob([content], { type: mime })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `agent-run-${details.run.id}.${ext}`
    a.click()
    URL.revokeObjectURL(url)
  }

  const stepColumns: ColumnsType<AgentStep> = [
    { title: '#', dataIndex: 'ordinal', width: 48 },
    {
      title: t('类型'),
      dataIndex: 'kind',
      width: 80,
      render: (kind: string) => <Tag color={kind === 'model' ? 'geekblue' : 'cyan'}>{kind === 'model' ? t('模型') : t('工具')}</Tag>,
    },
    { title: t('名称'), dataIndex: 'name', ellipsis: true },
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 96,
      render: (status: AgentStep['status']) => {
        const meta = stepStatusMeta[status]
        return meta ? <StatusPill tone={meta.tone} label={meta.label} /> : status
      },
    },
    {
      title: t('耗时'),
      width: 82,
      render: (_, record) => <span className="cell-mono cell-muted">{durationLabel(record.started_at, record.finished_at) ?? '—'}</span>,
    },
    {
      title: 'Tokens',
      width: 110,
      render: (_, record) => (
        <span className="cell-mono cell-muted">
          {record.input_tokens}/{record.output_tokens}
        </span>
      ),
    },
    { title: t('开始'), dataIndex: 'started_at', width: 160, render: (v: string) => formatDateTime(v) },
    {
      title: t('错误'),
      dataIndex: 'error_message',
      ellipsis: true,
      render: (v: string) => (v ? <span style={{ color: 'var(--c-error-strong)' }}>{v}</span> : '—'),
    },
  ]

  const run = details?.run
  const statusMeta = run ? runStatusMeta[run.status as keyof typeof runStatusMeta] : undefined
  const pendingApproval = details?.approvals?.find((item) => item.status === 'pending')
  const toolCalls: AgentToolCall[] = details?.tool_calls ?? []
  const canFollowUp = Boolean(
    run &&
    details &&
    canRun &&
    !ACTIVE_STATUSES.has(run.status) &&
    details.definition?.status === 'active' &&
    (run.session_id || run.status === 'succeeded'),
  )
  const sessionRuns = details?.session_runs ?? []

  return (
    <Drawer
      title={run ? t('Run #{{id}}', { id: run.id }) : t('Run 详情')}
      open={open}
      onClose={onClose}
      size="min(840px, 100vw)"
      extra={
        <Space>
          {run && ACTIVE_STATUSES.has(run.status) && (
            <span className="cell-muted">{live ? t('实时跟踪中…') : t('未连接实时流')}</span>
          )}
          <Button icon={<ReloadOutlined />} onClick={() => effectiveRunId !== null && void refresh(effectiveRunId)} loading={loading} />
          {details && (
            <Dropdown
              menu={{
                items: [
                  { key: 'md', label: t('导出 Markdown 报告'), onClick: () => exportRun('markdown') },
                  { key: 'json', label: t('导出 JSON 轨迹'), onClick: () => exportRun('json') },
                ],
              }}
            >
              <Button icon={<DownloadOutlined />}>{t('导出')}</Button>
            </Dropdown>
          )}
          {run && canCancelRun(run.status) && canRun && (
            <Tooltip title={t('请求取消该 Run')}>
              <Button danger icon={<StopOutlined />} loading={cancelling} onClick={() => void handleCancel()}>
                {t('取消')}
              </Button>
            </Tooltip>
          )}
        </Space>
      }
    >
      {loading && !details && <Spin style={{ display: 'block', margin: '48px auto' }} />}
      {loadError && !details && (
        <Alert
          type="error"
          showIcon
          title={t('运行详情加载失败')}
          action={<Button size="small" onClick={() => effectiveRunId !== null && void refresh(effectiveRunId)}>{t('重试')}</Button>}
        />
      )}
      {loadError && details && (
        <Alert type="warning" showIcon title={t('已保留旧数据，最新状态刷新失败')} style={{ marginBottom: 16 }} />
      )}
      {run && details && (
        <>
          <Space size={12} wrap style={{ marginBottom: 16 }}>
            {statusMeta && <StatusPill tone={statusMeta.tone} label={statusMeta.label} pulse={ACTIVE_STATUSES.has(run.status)} />}
            <Tag>{t('版本 v{{v}}', { v: details.version.version })}</Tag>
            {details.session && (
              <Tag color="purple" icon={<MessageOutlined />}>
                {t('会话 #{{id}} · {{n}} 轮', { id: details.session.id, n: details.session.turn_count })}
              </Tag>
            )}
            {run.attempt > 1 && <Tag color="orange">{t('第 {{n}} 次尝试', { n: run.attempt })}</Tag>}
            {Boolean(run.paused_ms && run.paused_ms > 0) && (
              <Tag color="gold">{t('审批等待 {{s}}s', { s: Math.round((run.paused_ms ?? 0) / 1000) })}</Tag>
            )}
            {run.error_code && <Tag color="red">{run.error_code}</Tag>}
          </Space>
          <Descriptions
            size="small"
            column={2}
            style={{ marginBottom: 16 }}
            items={[
              { key: 'agent', label: t('Agent'), children: details.definition.name },
              { key: 'created', label: t('创建时间'), children: formatDateTime(run.created_at) },
              { key: 'started', label: t('开始'), children: run.started_at ? formatDateTime(run.started_at) : '—' },
              { key: 'finished', label: t('结束'), children: run.finished_at ? formatDateTime(run.finished_at) : '—' },
            ]}
          />

          {sessionRuns.length > 1 && (
            <div style={{ marginBottom: 16 }}>
              <Typography.Text type="secondary" style={{ display: 'block', marginBottom: 8 }}>
                {t('会话轮次（点击切换查看）')}
              </Typography.Text>
              <Space size={[8, 8]} wrap>
                {sessionRuns.map((item, idx) => {
                  const isCurrent = item.id === run.id
                  const itemMeta = runStatusMeta[item.status]
                  return (
                    <Button
                      key={item.id}
                      size="small"
                      type={isCurrent ? 'primary' : 'default'}
                      onClick={() => { if (!isCurrent) selectRun(item.id) }}
                    >
                      {t('第 {{n}} 轮', { n: idx + 1 })}
                      {itemMeta ? ` · ${t(itemMeta.label)}` : ''}
                    </Button>
                  )
                })}
              </Space>
            </div>
          )}

          <Typography.Paragraph copyable style={{ whiteSpace: 'pre-wrap', marginBottom: 16 }} className="cell-muted">
            {run.input}
          </Typography.Paragraph>

          {pendingApproval && (
            <Alert
              type="warning"
              showIcon
              style={{ marginBottom: 16 }}
              title={t('等待人工审批 · {{tool}}', { tool: pendingApproval.tool_name })}
              description={
                <div>
                  <Typography.Text type="secondary" style={{ display: 'block', marginBottom: 6 }}>
                    {t('即将执行的操作参数')}
                  </Typography.Text>
                  <pre
                    style={{
                      margin: '0 0 12px 0',
                      padding: 10,
                      borderRadius: 6,
                      maxHeight: 220,
                      overflow: 'auto',
                      fontSize: 12,
                      background: 'var(--surface-subtle, rgba(148, 163, 184, 0.08))',
                      border: '1px solid var(--border-subtle, rgba(148, 163, 184, 0.14))',
                    }}
                  >
                    {formatJSONBlock(pendingApproval.arguments)}
                  </pre>
                  {canApprove && (
                    <Space orientation="vertical" style={{ width: '100%' }} size={8}>
                      <Input
                        value={approvalReason}
                        onChange={(e) => setApprovalReason(e.target.value)}
                        maxLength={500}
                        disabled={decisionAction !== null}
                        placeholder={t('审批备注或拒绝原因（可选）…')}
                      />
                      <Space wrap className="items-center">
                        <GlassActionButton
                          size="sm"
                          material="tinted"
                          className="bg-blue-600 text-white dark:bg-indigo-600"
                          icon={<CheckOutlined />}
                          pendingLabel={t('处理中')}
                          successLabel={t('已批准')}
                          disabled={decisionAction === 'reject'}
                          onAction={async () => {
                            const ok = await handleApprovalDecision(true, pendingApproval.id)
                            if (!ok) throw new Error('approval failed')
                          }}
                        >
                          {t('批准并继续')}
                        </GlassActionButton>
                        <GlassButton
                          size="sm"
                          material="tinted"
                          className="bg-red-600 text-white dark:bg-rose-600"
                          icon={<CloseOutlined />}
                          iconPosition="start"
                          disabled={decisionAction === 'approve'}
                          onClick={() => handleApprovalDecision(false, pendingApproval.id)}
                        >
                          {t('拒绝调用')}
                        </GlassButton>
                      </Space>
                    </Space>
                  )}
                </div>
              }
            />
          )}

          {Boolean(details.approvals?.length) && !pendingApproval && (
            <Space size={[8, 8]} wrap style={{ marginBottom: 16 }}>
              {details.approvals!.map((item) => (
                <Tag key={item.id} color={approvalStatusColor[item.status]}>
                  {t('审批 #{{id}} {{tool}} · {{status}}', {
                    id: item.id,
                    tool: item.tool_name,
                    status: t(
                      item.status === 'approved' ? '已批准'
                        : item.status === 'rejected' ? '已拒绝'
                          : item.status === 'cancelled' ? '已取消' : '待审批',
                    ),
                  })}
                  {item.decision_reason ? `（${item.decision_reason}）` : ''}
                </Tag>
              ))}
            </Space>
          )}

          {streamText && !run.output && !run.error_message && (
            <Alert
              type="info"
              showIcon
              title={t('实时生成中…')}
              description={<AiMarkdown content={streamText} />}
              style={{ marginBottom: 16 }}
            />
          )}
          {(run.output || run.error_message) && (
            <Alert
              type={run.status === 'failed' ? 'error' : 'success'}
              showIcon
              title={run.status === 'failed' ? t('失败') : t('输出')}
              description={
                run.status === 'failed'
                  ? <div style={{ whiteSpace: 'pre-wrap' }}>{run.output || run.error_message}</div>
                  : <AiMarkdown content={run.output || run.error_message} />
              }
              style={{ marginBottom: 16 }}
            />
          )}

          <AgentCitationsPanel summary={extractRunCitations(details.tool_calls, run.output)} />

          <RunTraceWaterfall
            run={run}
            steps={details.steps}
            toolCalls={details.tool_calls}
            totalCost={details.total_cost}
            childRuns={details.child_runs}
            onSelectRun={selectRun}
          />

          {canFollowUp && (
            <div style={{ marginBottom: 20 }}>
              <Typography.Text strong style={{ display: 'block', marginBottom: 8 }}>
                {t('继续追问（继承当前会话上下文）')}
              </Typography.Text>
              <Space.Compact style={{ width: '100%' }}>
                <Input.TextArea
                  value={followUpInput}
                  onChange={(e) => setFollowUpInput(e.target.value)}
                  onPressEnter={(e) => {
                    if ((e.metaKey || e.ctrlKey) && !followUpSubmitting) {
                      e.preventDefault()
                      void handleFollowUp()
                    }
                  }}
                  autoSize={{ minRows: 2, maxRows: 5 }}
                  maxLength={20000}
                  disabled={followUpSubmitting}
                  placeholder={t('输入下一轮追问（Ctrl/Cmd + Enter 发送）…')}
                />
              </Space.Compact>
              <div style={{ marginTop: 8, display: 'flex', justifyContent: 'flex-end' }}>
                <GlassButton
                  size="md"
                  material="tinted"
                  className="shrink-0 bg-[#2563eb] text-white dark:bg-[#4f46e5]"
                  icon={<SendOutlined />}
                  iconPosition="start"
                  disabled={followUpSubmitting || !followUpInput.trim()}
                  onClick={() => handleFollowUp()}
                >
                  {t('发送追问')}
                </GlassButton>
              </div>
            </div>
          )}

          {toolCalls.length > 0 && (
            <>
              <Typography.Title level={5}>{t('工具调用明细 ({{n}})', { n: toolCalls.length })}</Typography.Title>
              <Collapse
                size="small"
                style={{ marginBottom: 16 }}
                items={toolCalls.map((call, idx) => {
                  const callMeta = stepStatusMeta[call.status]
                  const dur = durationLabel(call.started_at, call.finished_at)
                  return {
                    key: String(call.id),
                    label: (
                      <Space size={8} wrap>
                        <ToolOutlined />
                        <span className="cell-mono">#{idx + 1} {call.tool_name}</span>
                        {callMeta && <StatusPill tone={callMeta.tone} label={callMeta.label} />}
                        {call.attempt > 1 && <Tag color="orange">{t('第 {{n}} 次尝试', { n: call.attempt })}</Tag>}
                        {call.error_code && <Tag color="red">{call.error_code}</Tag>}
                        {dur && <span className="cell-muted">{dur}</span>}
                      </Space>
                    ),
                    children: (
                      <Space orientation="vertical" style={{ width: '100%' }} size={8}>
                        <div>
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{t('调用入参')}</Typography.Text>
                          <pre style={{ margin: '4px 0 0 0', padding: 8, borderRadius: 6, maxHeight: 180, overflow: 'auto', fontSize: 12, background: 'var(--surface-subtle, rgba(148, 163, 184, 0.08))', border: '1px solid var(--border-subtle, rgba(148, 163, 184, 0.14))' }}>
                            {formatJSONBlock(call.arguments)}
                          </pre>
                        </div>
                        <div>
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>{t('返回观测')}</Typography.Text>
                          <pre style={{ margin: '4px 0 0 0', padding: 8, borderRadius: 6, maxHeight: 220, overflow: 'auto', fontSize: 12, background: 'var(--surface-subtle, rgba(148, 163, 184, 0.08))', border: '1px solid var(--border-subtle, rgba(148, 163, 184, 0.14))' }}>
                            {formatJSONBlock(call.result)}
                          </pre>
                        </div>
                      </Space>
                    ),
                  }
                })}
              />
            </>
          )}

          <Typography.Title level={5}>{t('步骤')}</Typography.Title>
          <Table
            rowKey="id"
            size="small"
            columns={stepColumns}
            dataSource={details.steps}
            pagination={false}
            scroll={{ x: 'max-content' }}
            expandable={{
              expandedRowRender: (step) => (
                <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                  {step.request !== undefined && step.request !== null && (
                    <div>
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>{t('步骤入参 (Request)')}</Typography.Text>
                      <pre style={{ margin: '4px 0 0', padding: 8, borderRadius: 6, maxHeight: 180, overflow: 'auto', fontSize: 11, background: 'var(--surface-subtle, rgba(148,163,184,0.08))' }}>
                        {formatJSONBlock(step.request)}
                      </pre>
                    </div>
                  )}
                  {step.response !== undefined && step.response !== null && (
                    <div>
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>{t('步骤响应 (Response)')}</Typography.Text>
                      <pre style={{ margin: '4px 0 0', padding: 8, borderRadius: 6, maxHeight: 200, overflow: 'auto', fontSize: 11, background: 'var(--surface-subtle, rgba(148,163,184,0.08))' }}>
                        {formatJSONBlock(step.response)}
                      </pre>
                    </div>
                  )}
                </Space>
              ),
            }}
            locale={{ emptyText: <GlassEmpty text={t('尚无步骤')} compact /> }}
            style={{ marginBottom: 16 }}
          />

          <Typography.Title level={5}>{t('事件')}</Typography.Title>
          <RunEvents key={run.id} details={details} />
        </>
      )}
    </Drawer>
  )
}
