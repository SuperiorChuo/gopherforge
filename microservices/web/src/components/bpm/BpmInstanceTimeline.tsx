import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Descriptions, Skeleton, Space, Tag, Timeline, Typography } from 'antd'
import { ClockCircleOutlined } from '@ant-design/icons'
import {
  BPM_ACTION_META,
  BPM_FORM_FIELD_LABELS,
  formFieldLabels,
  BPM_INSTANCE_STATUS_META,
  collectNodeNames,
  getInstance,
  getInstanceDiagram,
  getInstanceTimeline,
  type BpmDiagram,
  type BpmInstance,
  type BpmTimelineItem,
} from '@/api/bpm'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'
import { formatDateTime } from '@/utils/format'

const { Text } = Typography

/** 宽松取数字（后端 detail JSONB 里的 id 可能是 number 或数字字符串） */
function detailNumber(detail: Record<string, unknown> | undefined, key: string): number | undefined {
  const v = detail?.[key]
  if (typeof v === 'number' && Number.isFinite(v)) return v
  if (typeof v === 'string' && v !== '' && Number.isFinite(Number(v))) return Number(v)
  return undefined
}

function formatFormValue(t: (k: string) => string, key: string, value: unknown, amountKeys?: Set<string>): string {
  if (value === null || value === undefined || value === '') return '-'
  const isAmount = key === 'amount_cents' || amountKeys?.has(key)
  if (isAmount && typeof value === 'number') {
    return `¥${(value / 100).toLocaleString('zh-CN', { minimumFractionDigits: 2 })}`
  }
  if (typeof value === 'boolean') return value ? t('是') : t('否')
  if (typeof value === 'object') return JSON.stringify(value)
  return String(value)
}

interface BpmInstanceTimelineProps {
  /** 已知实例 id 时直接传（bpm 自有页面） */
  instanceId?: number
  /**
   * 业务侧嵌入时按业务对象反查实例（在途优先）。
   * bpm 的 by-biz 仅有 internal 端点，反查须经业务后端代理；
   * 暂无代理端点时直接走 onUnavailable 降级。
   */
  bizType?: string
  bizId?: string | number
  /** 显示实例标题/状态/发起人头部（独立使用时开） */
  showHeader?: boolean
  /** 显示发起表单快照（实例详情页用；业务侧已有自己的表单展示则不开） */
  showForm?: boolean
  /** 实例解析成功回调（业务侧可据此联动展示） */
  onLoaded?: (instance: BpmInstance) => void
  /** BPM 服务不可用 / 查无实例时回调 —— 业务侧据此隐藏审批区块，不破坏现有页面 */
  onUnavailable?: () => void
}

/**
 * 审批实例流转时间线（可复用组件）。
 * 数据源：GET /instances/:id/timeline（流转日志）+ GET /instances/:id/diagram（当前节点标注）。
 * 全部请求 silent，任何失败走 onUnavailable 优雅降级，组件自身渲染为空。
 */
export default function BpmInstanceTimeline({
  instanceId,
  bizType,
  bizId,
  showHeader,
  showForm,
  onLoaded,
  onUnavailable,
}: BpmInstanceTimelineProps) {
  const { t } = useTranslation()
  const [loading, setLoading] = useState(true)
  const [instance, setInstance] = useState<BpmInstance | null>(null)
  const [items, setItems] = useState<BpmTimelineItem[]>([])
  const [diagram, setDiagram] = useState<BpmDiagram | null>(null)
  const [unavailable, setUnavailable] = useState(false)
  const userMap = useUserNameMap()

  // 回调经 ref 透传，避免父组件内联函数触发重复加载
  const onLoadedRef = useRef(onLoaded)
  const onUnavailableRef = useRef(onUnavailable)
  useEffect(() => {
    onLoadedRef.current = onLoaded
    onUnavailableRef.current = onUnavailable
  })

  useEffect(() => {
    let alive = true
    async function run() {
      setLoading(true)
      setUnavailable(false)
      try {
        let inst: BpmInstance | null = null
        if (instanceId) {
          inst = await getInstance(instanceId, true)
        }
        if (!alive) return
        if (!inst) {
          setUnavailable(true)
          onUnavailableRef.current?.()
          return
        }
        setInstance(inst)
        onLoadedRef.current?.(inst)
        const [tl, dg] = await Promise.all([
          getInstanceTimeline(inst.id, true).catch(() => [] as BpmTimelineItem[]),
          getInstanceDiagram(inst.id, true).catch(() => null),
        ])
        if (!alive) return
        setItems(tl)
        setDiagram(dg)
      } catch {
        if (alive) {
          setUnavailable(true)
          onUnavailableRef.current?.()
        }
      } finally {
        if (alive) setLoading(false)
      }
    }
    void run()
    return () => {
      alive = false
    }
  }, [instanceId, bizType, bizId])

  if (unavailable) return null
  if (loading) return <Skeleton active paragraph={{ rows: 3 }} title={false} />
  if (!instance) return null

  const nodeNames = collectNodeNames(diagram?.node_tree)
  const statusMeta = BPM_INSTANCE_STATUS_META[instance.status] ?? {
    label: instance.status,
    color: 'default',
  }

  const timelineItems: { color?: string; children: ReactNode; dot?: ReactNode }[] = items.map((log) => {
    const meta = BPM_ACTION_META[log.action] ?? { label: log.action, color: 'blue' }
    const nodeName = log.node_name || (log.node_id ? nodeNames[log.node_id] : '')
    const comment =
      log.detail && typeof log.detail.comment === 'string' ? log.detail.comment : ''
    const summaryText =
      log.detail && typeof log.detail.summary === 'string' ? log.detail.summary : ''
    const reasonText =
      log.detail && typeof log.detail.reason === 'string' ? log.detail.reason : ''
    const errorText =
      log.detail && typeof log.detail.error === 'string' ? log.detail.error : ''
    const targetNodeName =
      log.detail && typeof log.detail.target_node_name === 'string' ? log.detail.target_node_name : ''
    const webhookUrl =
      log.detail && typeof log.detail.url === 'string' ? log.detail.url : ''
    const webhookCode = detailNumber(log.detail, 'status_code')
    const editedFields =
      log.action === 'form_edit' && Array.isArray(log.detail?.fields)
        ? (log.detail!.fields as unknown[]).map(String)
        : []
    // 转办（M2）/ 委派 / 委派办结（M3+）：detail.target_user_id 为任务去向人，
    // 外出自动代理 / 超时自动升级：detail.from_user_id → detail.to_user_id
    const transferTarget = ['transfer', 'delegate', 'delegate_resolve'].includes(log.action)
      ? detailNumber(log.detail, 'target_user_id')
      : undefined
    const autoRouteFrom = ['auto_delegate', 'timeout_escalate'].includes(log.action)
      ? detailNumber(log.detail, 'from_user_id')
      : undefined
    const autoRouteTo = ['auto_delegate', 'timeout_escalate'].includes(log.action)
      ? detailNumber(log.detail, 'to_user_id')
      : undefined
    // 加签（M3+）：detail.target_user_ids 为新增审批人列表
    const addSignTargets =
      log.action === 'add_sign' && Array.isArray(log.detail?.target_user_ids)
        ? (log.detail!.target_user_ids as unknown[])
            .map((v) => (typeof v === 'number' ? v : Number(v)))
            .filter((v) => Number.isFinite(v))
        : []
    return {
      color: meta.color,
      children: (
        <div>
          <Space size={6} wrap>
            <Text strong>{t(meta.label)}</Text>
            {nodeName ? <Tag>{nodeName}</Tag> : null}
            <Text type="secondary" style={{ fontSize: 12 }}>
              {log.operator_name || displayUserName(userMap, log.operator_id)} ·{' '}
              {formatDateTime(log.created_at)}
            </Text>
          </Space>
          {transferTarget !== undefined ? (
            <div style={{ marginTop: 2 }}>
              <Text type="secondary">
                {displayUserName(userMap, log.operator_id)} → {displayUserName(userMap, transferTarget)}
              </Text>
            </div>
          ) : null}
          {autoRouteFrom !== undefined && autoRouteTo !== undefined ? (
            <div style={{ marginTop: 2 }}>
              <Text type="secondary">
                {displayUserName(userMap, autoRouteFrom)} → {displayUserName(userMap, autoRouteTo)}
              </Text>
            </div>
          ) : null}
          {addSignTargets.length > 0 ? (
            <div style={{ marginTop: 2 }}>
              <Text type="secondary">
                {t('加签给：')}{addSignTargets.map((uid) => displayUserName(userMap, uid)).join('、')}
              </Text>
            </div>
          ) : null}
          {comment ? (
            <div style={{ marginTop: 2 }}>
              <Text type="secondary">{t('意见：')}{comment}</Text>
            </div>
          ) : null}
          {targetNodeName ? (
            <div style={{ marginTop: 2 }}>
              <Text type="secondary">{t('退回目标：')}{targetNodeName}</Text>
            </div>
          ) : null}
          {summaryText ? (
            <div style={{ marginTop: 2 }}>
              <Text type="secondary">{t('AI 建议：')}{summaryText}</Text>
            </div>
          ) : null}
          {webhookUrl ? (
            <div style={{ marginTop: 2 }}>
              <Text type="secondary" className="cell-mono" style={{ fontSize: 12 }}>
                {webhookUrl}{webhookCode ? ` (HTTP ${webhookCode})` : ''}
              </Text>
            </div>
          ) : null}
          {editedFields.length > 0 ? (
            <div style={{ marginTop: 2 }}>
              <Text type="secondary">{t('修改字段：')}{editedFields.join('、')}</Text>
            </div>
          ) : null}
          {reasonText ? (
            <div style={{ marginTop: 2 }}>
              <Text type="warning">{reasonText}</Text>
            </div>
          ) : null}
          {errorText ? (
            <div style={{ marginTop: 2 }}>
              <Text type="danger" style={{ fontSize: 12 }}>{errorText}</Text>
            </div>
          ) : null}
        </div>
      ),
    }
  })

  // 审批中：追加所有“当前进行节点”高亮项（支持并行网关同时多个 doing 节点）
  if (instance.status === 'running') {
    const doingEntries = Object.entries(diagram?.nodes ?? {}).filter(([, rt]) => rt.state === 'doing')
    const list: [string, { state: string; tasks?: { status: string; assignee_name?: string; assignee_id?: number }[] }][] =
      doingEntries.length
        ? doingEntries
        : [[instance.current_node_id || '', { state: 'doing', tasks: [] }]]
    list.forEach(([doingNodeId, rt]) => {
      const doingName =
        (doingNodeId ? nodeNames[doingNodeId] : '') || instance.current_node_name || t('当前节点')
      const pendingNames = (rt.tasks ?? [])
        .filter((t) => t.status === 'pending')
        .map((t) => t.assignee_name || displayUserName(userMap, t.assignee_id))
      timelineItems.push({
        color: 'blue',
        dot: <ClockCircleOutlined style={{ fontSize: 14 }} />,
        children: (
          <div className="bpm-timeline-doing">
            <Space size={6} wrap>
              <Text strong style={{ color: 'var(--c-primary)' }}>
                {t('等待审批')}
              </Text>
              <Tag color="processing">{doingName}</Tag>
              {pendingNames.length > 0 && (
                <Text type="secondary" style={{ fontSize: 12 }}>
                  {t('待 {{names}} 处理', { names: pendingNames.join('、') })}
                </Text>
              )}
            </Space>
          </div>
        ),
      })
    })
  }

  return (
    <div className="bpm-instance-timeline">
      {showHeader && (
        <div style={{ marginBottom: 12 }}>
          <Space size={8} wrap>
            <Text strong>{instance.title}</Text>
            <Tag color={statusMeta.color} variant="filled">
              {statusMeta.label}
            </Tag>
          </Space>
          <div style={{ marginTop: 2 }}>
            <Text type="secondary" style={{ fontSize: 12 }}>
              {instance.initiator_name || displayUserName(userMap, instance.initiator_id)} {t('发起于')}{' '}
              {formatDateTime(instance.created_at)}
              {instance.finished_at ? ` · ${t('完成于')} ${formatDateTime(instance.finished_at)}` : ''}
            </Text>
          </div>
        </div>
      )}
      {showForm && instance.form_snapshot && Object.keys(instance.form_snapshot).length > 0 && (
        <Descriptions
          size="small"
          column={{ xs: 1, sm: 2 }}
          bordered
          style={{ marginBottom: 16 }}
          items={(() => {
            // 流程表单（带 schema）用字段声明取中文名与金额类型；业务表单走静态映射
            const labels = instance.form_schema
              ? formFieldLabels(instance.form_schema)
              : BPM_FORM_FIELD_LABELS
            const amountKeys = new Set(
              (instance.form_schema?.fields ?? [])
                .filter((f) => f.type === 'amount')
                .map((f) => f.key),
            )
            return Object.entries(instance.form_snapshot!).map(([key, value]) => ({
              key,
              label: labels[key] ?? key,
              children: formatFormValue(t, key, value, amountKeys),
            }))
          })()}
        />
      )}
      {timelineItems.length > 0 ? (
        <Timeline items={timelineItems} />
      ) : (
        <Text type="secondary">{t('暂无流转记录')}</Text>
      )}
    </div>
  )
}
