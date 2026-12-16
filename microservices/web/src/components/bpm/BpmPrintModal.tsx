import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Modal, Skeleton, Space, Typography } from 'antd'
import { PrinterOutlined } from '@ant-design/icons'
import {
  BPM_ACTION_META,
  BPM_FORM_FIELD_LABELS,
  BPM_INSTANCE_STATUS_META,
  collectNodeNames,
  formFieldLabels,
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

interface BpmPrintModalProps {
  instanceId: number | null
  open: boolean
  onClose: () => void
}

const SEAL_COLORS: Record<string, string> = {
  approved: '#16a34a',
  rejected: '#dc2626',
  running: '#2563eb',
  canceled: '#64748b',
  suspended: '#d97706',
}

function detailNum(detail: Record<string, unknown> | undefined, key: string): number | undefined {
  const v = detail?.[key]
  if (typeof v === 'number' && Number.isFinite(v)) return v
  if (typeof v === 'string' && v !== '' && Number.isFinite(Number(v))) return Number(v)
  return undefined
}

function formatPrintableValue(
  t: (k: string) => string,
  key: string,
  value: unknown,
  amountKeys: Set<string>,
): string {
  if (value === null || value === undefined || value === '') return '-'
  if ((key === 'amount_cents' || amountKeys.has(key)) && typeof value === 'number') {
    return `¥${(value / 100).toLocaleString('zh-CN', { minimumFractionDigits: 2 })}`
  }
  if (typeof value === 'boolean') return value ? t('是') : t('否')
  if (Array.isArray(value)) {
    if (value.length === 0) return '-'
    return value
      .map((item) => (typeof item === 'object' && item !== null ? JSON.stringify(item) : String(item)))
      .join('；')
  }
  if (typeof value === 'object') return JSON.stringify(value)
  return String(value)
}

function formatDurationHours(createdAt: string, finishedAt?: string, fallbackNow?: string): string {
  const start = new Date(createdAt).getTime()
  const end = finishedAt
    ? new Date(finishedAt).getTime()
    : fallbackNow
      ? new Date(fallbackNow).getTime()
      : NaN
  if (!Number.isFinite(start) || !Number.isFinite(end) || end < start) return '-'
  const hours = (end - start) / 3600000
  if (hours < 1) return `${Math.max(1, Math.round(hours * 60))}m`
  return `${hours.toFixed(1)}h`
}

/**
 * 标准化 A4 审批单打印 / PDF 归档弹窗：
 * 含审批单编号、状态电子印章、表单字段快照表、完整审批流转审计明细表；
 * 打印时打开独立纯净 A4 页面调用系统打印（可直接另存为 PDF 归档）。
 */
export default function BpmPrintModal({ instanceId, open, onClose }: BpmPrintModalProps) {
  const { t } = useTranslation()
  const userMap = useUserNameMap()
  const sheetRef = useRef<HTMLDivElement>(null)
  const [prevOpen, setPrevOpen] = useState(open)
  const [prevInstanceId, setPrevInstanceId] = useState(instanceId)
  const [loading, setLoading] = useState(Boolean(open && instanceId))
  const [instance, setInstance] = useState<BpmInstance | null>(null)
  const [items, setItems] = useState<BpmTimelineItem[]>([])
  const [diagram, setDiagram] = useState<BpmDiagram | null>(null)
  const [printedAt, setPrintedAt] = useState('')

  if (open !== prevOpen || instanceId !== prevInstanceId) {
    setPrevOpen(open)
    setPrevInstanceId(instanceId)
    if (open && instanceId) {
      setLoading(true)
    }
  }

  useEffect(() => {
    if (!open || !instanceId) return
    let alive = true
    const snapshotAt = new Date().toISOString()
    Promise.all([
      getInstance(instanceId, true),
      getInstanceTimeline(instanceId, true).catch(() => [] as BpmTimelineItem[]),
      getInstanceDiagram(instanceId, true).catch(() => null),
    ])
      .then(([inst, tl, dg]) => {
        if (!alive) return
        setInstance(inst)
        setItems(tl)
        setDiagram(dg)
        setPrintedAt(snapshotAt)
      })
      .catch(() => {
        if (alive) setInstance(null)
      })
      .finally(() => {
        if (alive) setLoading(false)
      })
    return () => {
      alive = false
    }
  }, [open, instanceId])

  const nodeNames = useMemo(() => collectNodeNames(diagram?.node_tree), [diagram])

  const amountKeys = useMemo(
    () => new Set((instance?.form_schema?.fields ?? []).filter((f) => f.type === 'amount').map((f) => f.key)),
    [instance],
  )

  const fieldLabels = useMemo(() => formFieldLabels(instance?.form_schema), [instance])

  const onPrint = () => {
    const html = sheetRef.current?.innerHTML
    if (!html || !instance) return
    const win = window.open('', '_blank', 'width=900,height=780')
    if (!win) {
      window.print()
      return
    }
    const safeTitle = instance.title.replace(/[<>]/g, '')
    win.document.write(`<!doctype html>
<html>
<head>
  <meta charset="utf-8" />
  <title>${safeTitle} - #${instance.id}</title>
  <style>
    @page { size: A4; margin: 14mm; }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      padding: 0;
      font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", sans-serif;
      color: #0f172a;
      background: #ffffff;
      -webkit-print-color-adjust: exact;
      print-color-adjust: exact;
    }
    table { width: 100%; border-collapse: collapse; margin-top: 8px; }
    th, td { border: 1px solid #cbd5e1; padding: 8px 10px; font-size: 12px; text-align: left; vertical-align: top; }
    th { background: #f8fafc; font-weight: 600; color: #334155; }
  </style>
</head>
<body>${html}</body>
</html>`)
    win.document.close()
    win.focus()
    setTimeout(() => {
      win.print()
    }, 250)
  }

  const statusMeta = instance
    ? BPM_INSTANCE_STATUS_META[instance.status] ?? { label: instance.status, color: 'default' }
    : { label: '-', color: 'default' }
  const sealColor = instance ? (SEAL_COLORS[instance.status] ?? '#475569') : '#475569'
  const formEntries = Object.entries(instance?.form_snapshot ?? {})

  return (
    <Modal
      title={t('审批单归档预览')}
      open={open}
      onCancel={onClose}
      width={840}
      destroyOnHidden
      footer={
        <Space>
          <Button onClick={onClose}>{t('关闭')}</Button>
          <Button type="primary" icon={<PrinterOutlined />} disabled={!instance} onClick={onPrint}>
            {t('打印 / 导出 PDF')}
          </Button>
        </Space>
      }
    >
      {loading ? (
        <Skeleton active paragraph={{ rows: 8 }} />
      ) : !instance ? (
        <Text type="secondary">{t('审批单详情加载失败')}</Text>
      ) : (
        <div
          style={{
            background: '#ffffff',
            color: '#0f172a',
            border: '1px solid #e2e8f0',
            borderRadius: 8,
            padding: 24,
            maxHeight: '68vh',
            overflowY: 'auto',
          }}
        >
          <div ref={sheetRef}>
            {/* 头部标题 + 电子状态印章 */}
            <div
              style={{
                position: 'relative',
                borderBottom: '2px solid #0f172a',
                paddingBottom: 14,
                marginBottom: 16,
                display: 'flex',
                justifyContent: 'space-between',
                alignItems: 'flex-start',
                gap: 16,
              }}
            >
              <div>
                <div style={{ fontSize: 12, color: '#64748b', letterSpacing: 1 }}>
                  {t('企业审批归档凭证')} · {instance.definition_key}
                </div>
                <div style={{ fontSize: 20, fontWeight: 700, marginTop: 4, color: '#0f172a' }}>
                  {instance.title}
                </div>
                <div style={{ fontSize: 12, color: '#475569', marginTop: 6 }}>
                  {t('审批单号：')}#{instance.id} &nbsp;|&nbsp; {t('业务类型：')}
                  {instance.biz_type || '-'} &nbsp;|&nbsp; {t('打印时间：')}
                  {printedAt ? formatDateTime(printedAt) : '-'}
                </div>
              </div>
              <div
                style={{
                  border: `2px solid ${sealColor}`,
                  color: sealColor,
                  borderRadius: 6,
                  padding: '6px 14px',
                  fontSize: 14,
                  fontWeight: 700,
                  letterSpacing: 2,
                  transform: 'rotate(-6deg)',
                  whiteSpace: 'nowrap',
                  flexShrink: 0,
                }}
              >
                {t(statusMeta.label)}
              </div>
            </div>

            {/* 基本信息表 */}
            <div style={{ fontSize: 13, fontWeight: 600, marginBottom: 6, color: '#1e293b' }}>
              {t('一、基本元数据')}
            </div>
            <table style={{ width: '100%', borderCollapse: 'collapse', marginBottom: 16 }}>
              <tbody>
                <tr>
                  <th style={{ width: '18%', border: '1px solid #cbd5e1', background: '#f8fafc', padding: '7px 10px', fontSize: 12 }}>
                    {t('发起人')}
                  </th>
                  <td style={{ width: '32%', border: '1px solid #cbd5e1', padding: '7px 10px', fontSize: 12 }}>
                    {instance.initiator_name || displayUserName(userMap, instance.initiator_id)}
                  </td>
                  <th style={{ width: '18%', border: '1px solid #cbd5e1', background: '#f8fafc', padding: '7px 10px', fontSize: 12 }}>
                    {t('当前状态')}
                  </th>
                  <td style={{ width: '32%', border: '1px solid #cbd5e1', padding: '7px 10px', fontSize: 12 }}>
                    {t(statusMeta.label)}
                  </td>
                </tr>
                <tr>
                  <th style={{ border: '1px solid #cbd5e1', background: '#f8fafc', padding: '7px 10px', fontSize: 12 }}>
                    {t('发起时间')}
                  </th>
                  <td style={{ border: '1px solid #cbd5e1', padding: '7px 10px', fontSize: 12 }}>
                    {formatDateTime(instance.created_at)}
                  </td>
                  <th style={{ border: '1px solid #cbd5e1', background: '#f8fafc', padding: '7px 10px', fontSize: 12 }}>
                    {t('完成时间 / 耗时')}
                  </th>
                  <td style={{ border: '1px solid #cbd5e1', padding: '7px 10px', fontSize: 12 }}>
                    {instance.finished_at ? formatDateTime(instance.finished_at) : t('进行中')}（
                    {formatDurationHours(instance.created_at, instance.finished_at, printedAt)}）
                  </td>
                </tr>
              </tbody>
            </table>

            {/* 表单快照表 */}
            <div style={{ fontSize: 13, fontWeight: 600, marginBottom: 6, color: '#1e293b' }}>
              {t('二、申请表单内容')}
            </div>
            {formEntries.length > 0 ? (
              <table style={{ width: '100%', borderCollapse: 'collapse', marginBottom: 16 }}>
                <tbody>
                  {formEntries.map(([k, v]) => (
                    <tr key={k}>
                      <th
                        style={{
                          width: '28%',
                          border: '1px solid #cbd5e1',
                          background: '#f8fafc',
                          padding: '7px 10px',
                          fontSize: 12,
                          textAlign: 'left',
                        }}
                      >
                        {fieldLabels[k] ?? (BPM_FORM_FIELD_LABELS[k] ? t(BPM_FORM_FIELD_LABELS[k]) : k)}
                      </th>
                      <td
                        style={{
                          border: '1px solid #cbd5e1',
                          padding: '7px 10px',
                          fontSize: 12,
                          whiteSpace: 'pre-wrap',
                          wordBreak: 'break-word',
                        }}
                      >
                        {formatPrintableValue(t, k, v, amountKeys)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            ) : (
              <div style={{ fontSize: 12, color: '#64748b', marginBottom: 16 }}>{t('无表单字段快照')}</div>
            )}

            {/* 审批流转记录表 */}
            <div style={{ fontSize: 13, fontWeight: 600, marginBottom: 6, color: '#1e293b' }}>
              {t('三、审批流转与签字记录')}
            </div>
            <table style={{ width: '100%', borderCollapse: 'collapse', marginBottom: 18 }}>
              <thead>
                <tr>
                  <th style={{ width: 44, border: '1px solid #cbd5e1', background: '#f8fafc', padding: '7px 8px', fontSize: 12 }}>
                    #
                  </th>
                  <th style={{ width: 120, border: '1px solid #cbd5e1', background: '#f8fafc', padding: '7px 8px', fontSize: 12 }}>
                    {t('节点')}
                  </th>
                  <th style={{ width: 100, border: '1px solid #cbd5e1', background: '#f8fafc', padding: '7px 8px', fontSize: 12 }}>
                    {t('动作')}
                  </th>
                  <th style={{ width: 100, border: '1px solid #cbd5e1', background: '#f8fafc', padding: '7px 8px', fontSize: 12 }}>
                    {t('处理人')}
                  </th>
                  <th style={{ border: '1px solid #cbd5e1', background: '#f8fafc', padding: '7px 8px', fontSize: 12 }}>
                    {t('审批意见 / 流转说明')}
                  </th>
                  <th style={{ width: 145, border: '1px solid #cbd5e1', background: '#f8fafc', padding: '7px 8px', fontSize: 12 }}>
                    {t('处理时间')}
                  </th>
                </tr>
              </thead>
              <tbody>
                {items.map((log, idx) => {
                  const meta = BPM_ACTION_META[log.action] ?? { label: log.action, color: 'blue' }
                  const nodeName = log.node_name || (log.node_id ? nodeNames[log.node_id] : '') || '-'
                  const parts: string[] = []
                  const fromUid = detailNum(log.detail, 'from_user_id')
                  const toUid = detailNum(log.detail, 'to_user_id')
                  if (fromUid !== undefined && toUid !== undefined) {
                    parts.push(`${displayUserName(userMap, fromUid)} → ${displayUserName(userMap, toUid)}`)
                  }
                  const targetUid = detailNum(log.detail, 'target_user_id')
                  if (targetUid !== undefined) {
                    parts.push(`${displayUserName(userMap, log.operator_id)} → ${displayUserName(userMap, targetUid)}`)
                  }
                  if (typeof log.detail?.comment === 'string' && log.detail.comment) {
                    parts.push(log.detail.comment)
                  }
                  if (typeof log.detail?.reason === 'string' && log.detail.reason) {
                    parts.push(log.detail.reason)
                  }
                  if (typeof log.detail?.summary === 'string' && log.detail.summary) {
                    parts.push(log.detail.summary)
                  }
                  return (
                    <tr key={log.id ?? idx}>
                      <td style={{ border: '1px solid #cbd5e1', padding: '7px 8px', fontSize: 12 }}>{idx + 1}</td>
                      <td style={{ border: '1px solid #cbd5e1', padding: '7px 8px', fontSize: 12 }}>{nodeName}</td>
                      <td style={{ border: '1px solid #cbd5e1', padding: '7px 8px', fontSize: 12, fontWeight: 600 }}>
                        {t(meta.label)}
                      </td>
                      <td style={{ border: '1px solid #cbd5e1', padding: '7px 8px', fontSize: 12 }}>
                        {log.operator_name || displayUserName(userMap, log.operator_id)}
                      </td>
                      <td style={{ border: '1px solid #cbd5e1', padding: '7px 8px', fontSize: 12 }}>
                        {parts.length ? parts.join('；') : '-'}
                      </td>
                      <td style={{ border: '1px solid #cbd5e1', padding: '7px 8px', fontSize: 12 }}>
                        {formatDateTime(log.created_at)}
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>

            {/* 底部归档声明 */}
            <div
              style={{
                borderTop: '1px dashed #cbd5e1',
                paddingTop: 10,
                display: 'flex',
                justifyContent: 'space-between',
                fontSize: 11,
                color: '#64748b',
              }}
            >
              <span>{t('本审批单由企业审批引擎自动生成，具备全链路审计效力')}</span>
              <span>
                {t('文档校验号：')}BPM-{instance.id}-{items.length}
              </span>
            </div>
          </div>
        </div>
      )}
    </Modal>
  )
}
