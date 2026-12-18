import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import {
  Table, Button, Space, Tag, Input, Select, Form, Badge, Tooltip, Modal, Progress, DatePicker,
} from 'antd'
import dayjs, { type Dayjs } from 'dayjs'
import { message } from '@/utils/feedback'
import {
  SearchOutlined, ReloadOutlined, PhoneOutlined, ApiOutlined, ThunderboltOutlined,
  ArrowDownOutlined, ArrowUpOutlined, PlayCircleOutlined, UserOutlined, AudioOutlined,
  DownloadOutlined, FormOutlined, CloudOutlined, SoundOutlined, WarningOutlined,
} from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import {
  CC_DISPOSITION_META,
  listCcCalls, getCcFsStatus, testCcWebhook, fetchFsRecordingBlob, upsertCcContact, transcribeCall,
  getTranscribeJob, saveCallWrapUp,
  type CcCall, type CcFsStatus, type QcTranscribeResult, type QcHit, HANGUP_CLASS_LABEL,
} from '@/api/cc'
import ListFilterForm from '@/components/common/ListFilterForm'
import ListPageShell from '@/components/common/ListPageShell'
import TableToolbar from '@/components/common/TableToolbar'
import TableRowActions from '@/components/common/TableRowActions'
import GlassEmpty from '@/components/common/GlassEmpty'
import { useTableQuery } from '@/hooks/useTableQuery'
import { useUrlParams } from '@/hooks/useUrlParams'
import { formatDateTime } from '@/utils/format'
import { downloadCsv } from '@/utils/exportCsv'

interface SearchParams {
  status?: string
  disposition?: string
  caller?: string
  agent_ext?: string
  page: number
  page_size: number
}

const STATUS_META: Record<string, { label: string; color: string }> = {
  ringing: { label: '振铃中', color: 'processing' },
  answered: { label: '通话中', color: 'success' },
  hangup: { label: '已挂断', color: 'default' },
  recording_ready: { label: '录音就绪', color: 'purple' },
}

function statusTag(v: string, t: TFunction) {
  const meta = STATUS_META[v]
  if (meta) return <Tag color={meta.color} variant="filled" style={{ marginInlineEnd: 0 }}>{t(meta.label)}</Tag>
  return <Tag variant="filled" style={{ marginInlineEnd: 0 }}>{v || '—'}</Tag>
}

function formatDuration(sec: number, t: TFunction) {
  if (!sec) return '—'
  const m = Math.floor(sec / 60)
  const s = sec % 60
  return m > 0 ? t('{{m}}分{{s}}秒', { m, s }) : t('{{s}}秒', { s })
}

// 质检评分色：≥80 绿 / 60-79 橙 / <60 红
function scoreColor(score: number) {
  if (score >= 80) return 'var(--c-success)'
  if (score >= 60) return 'var(--c-orange)'
  return 'var(--c-error-strong)'
}

// MOS 质量分配色（WCAG-AA 可读：≥4.0 #047857 绿 / 3.5–3.99 #b45309 琥珀 / <3.5 #b91c1c 红）
function mosBadgeStyle(mos: number): React.CSSProperties {
  if (mos >= 4.0) {
    return {
      color: '#047857',
      background: '#ecfdf5',
      border: '1px solid rgba(4, 120, 87, 0.30)',
      fontWeight: 600,
      fontVariantNumeric: 'tabular-nums',
      marginInlineEnd: 0,
    }
  }
  if (mos >= 3.5) {
    return {
      color: '#b45309',
      background: '#fffbeb',
      border: '1px solid rgba(180, 83, 9, 0.32)',
      fontWeight: 600,
      fontVariantNumeric: 'tabular-nums',
      marginInlineEnd: 0,
    }
  }
  return {
    color: '#b91c1c',
    background: '#fef2f2',
    border: '1px solid rgba(185, 28, 28, 0.32)',
    fontWeight: 600,
    fontVariantNumeric: 'tabular-nums',
    marginInlineEnd: 0,
  }
}

function formatHangupDisposition(v: string | undefined, t: TFunction): string {
  switch (v) {
    case 'recv_bye': return t('对端挂断')
    case 'send_bye': return t('本端挂断')
    case 'recv_cancel': return t('主叫取消')
    case 'send_cancel': return t('本端取消')
    case 'recv_refuse': return t('对端拒接')
    case 'send_refuse': return t('本端拒接')
    default: return v || '—'
  }
}

function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '—'
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
  if (bytes >= 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${bytes} B`
}

function formatCompactAmd(
  amd: string,
  t: TFunction,
): { label: string; fullLabel: string; color: string } {
  const norm = amd.trim().toLowerCase()
  switch (norm) {
    case 'human':
      return { label: t('真人'), fullLabel: t('真人接通'), color: 'success' }
    case 'voicemail':
    case 'machine':
      return { label: t('语音信箱'), fullLabel: t('语音信箱'), color: 'warning' }
    case 'empty':
    case 'vacant':
    case 'unallocated':
      return { label: t('空号'), fullLabel: t('空号'), color: 'error' }
    case 'unavailable':
    case 'powered_off':
    case 'suspended':
    case 'shutdown':
      return { label: t('关机/停机'), fullLabel: t('关机/停机'), color: 'error' }
    case 'busy':
      return { label: t('占线'), fullLabel: t('占线'), color: 'orange' }
    default:
      return { label: amd, fullLabel: amd, color: 'default' }
  }
}

// 转写全文里高亮命中词：禁词红底、必说词（命中的）绿底
function highlightText(text: string, hits: QcHit[]) {
  const marks = hits.filter((h) => h.count > 0)
  if (!marks.length) return <span>{text}</span>
  // 按词长倒序，避免短词先切断长词
  const words = marks.slice().sort((a, b) => b.word.length - a.word.length)
  // 半透明语义底色同时适配深浅主题，文字保持足够对比度。
  const styleOf = (w: string): React.CSSProperties => {
    const h = marks.find((m) => m.word === w)
    return h?.type === 'forbidden'
      ? { background: 'rgba(255, 77, 79, 0.14)', border: '1px solid rgba(255, 77, 79, 0.32)', color: 'var(--c-error)' }
      : { background: 'rgba(82, 196, 26, 0.14)', border: '1px solid rgba(82, 196, 26, 0.32)', color: 'var(--c-success-strong)' }
  }
  // 用分隔符切分：转义正则特殊字符
  const escaped = words.map((h) => h.word.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
  const re = new RegExp(`(${escaped.join('|')})`, 'g')
  const parts = text.split(re)
  return (
    <span>
      {parts.map((seg, i) => (words.some((h) => h.word === seg) ? (
        <mark
          key={i}
          style={{ ...styleOf(seg), borderRadius: 3, padding: '0 2px' }}
        >
          {seg}
        </mark>
      ) : (
        <span key={i}>{seg}</span>
      )))}
    </span>
  )
}

// FS 接入状态徽标：未配置 / 已配置不可达 / 可达
function FsBadge({ fs }: { fs: CcFsStatus | null }) {
  const { t } = useTranslation()
  if (!fs) return <Badge status="default" text={t('状态获取中…')} />
  if (!fs.configured) return <Badge status="default" text={t('FreeSWITCH 未接入')} />
  if (!fs.reachable) {
    return (
      <Tooltip title={fs.error}>
        <Badge status="error" text={t('control-api 不可达')} />
      </Tooltip>
    )
  }
  return <Badge status="success" text={t('FreeSWITCH 已连接')} />
}

export default function CcCallsPage() {
  const { t } = useTranslation()
  const [params, setParams] = useUrlParams<SearchParams>({ page: 1, page_size: 10 })
  const [fs, setFs] = useState<CcFsStatus | null>(null)
  const [testing, setTesting] = useState(false)
  const [searchForm] = Form.useForm()
  // 录音播放弹窗：blob URL 关闭时释放
  const [playing, setPlaying] = useState<{ name: string; url: string } | null>(null)
  // 备注姓名弹窗（来显归属：号码 → 客户名，upsert cc_contacts）
  const [contactModal, setContactModal] = useState<{ number: string } | null>(null)
  const [contactSaving, setContactSaving] = useState(false)
  const [contactForm] = Form.useForm<{ name: string; remark?: string }>()
  // 转写质检弹窗
  const [transcribing, setTranscribing] = useState<string | null>(null) // 正在转写的 call_id
  const [qc, setQc] = useState<(QcTranscribeResult & { callId: string }) | null>(null)
  const transcribePollRef = useRef<object | null>(null) // 当前生效的轮询令牌，卸载/换通话即失效
  // 话后小结弹窗
  const [wrapUpModal, setWrapUpModal] = useState<CcCall | null>(null)
  const [wrapUpSaving, setWrapUpSaving] = useState(false)
  const [wrapUpForm] = Form.useForm<{
    disposition: string
    tags?: string[]
    wrap_up_note?: string
    callback_at?: Dayjs | null
  }>()

  const fetchList = useCallback(async (p: SearchParams) => {
    const res = await listCcCalls(p)
    return { list: res.list ?? [], total: res.total ?? 0 }
  }, [])

  const onLoadError = useCallback(() => {
    message.error(t('获取话单失败'))
  }, [t])

  const { list, total, loading, reload } = useTableQuery({
    params,
    fetcher: fetchList,
    onError: onLoadError,
  })

  useEffect(() => {
    let cancelled = false
    getCcFsStatus()
      .then((res) => { if (!cancelled) setFs(res) })
      .catch(() => { if (!cancelled) setFs({ configured: false }) })
    return () => {
      cancelled = true
    }
  }, [])

  // 卸载时中止转写轮询，避免卸载后继续请求与 setState
  useEffect(() => () => { transcribePollRef.current = null }, [])

  const handleWebhookTest = async () => {
    setTesting(true)
    try {
      await testCcWebhook()
      message.success(t('测试事件已发出，稍后可在话单留档中查看'))
    } catch {
      message.error(t('webhook 测试失败，请检查 control-api 配置'))
    } finally {
      setTesting(false)
    }
  }

  const handleSearch = (values: { status?: string; caller?: string; agent_ext?: string }) => {
    setParams({ ...params, page: 1, ...values })
  }

  const handleReset = () => {
    searchForm.resetFields()
    setParams({ page: 1, page_size: 10 })
  }

  // recording 存 FS 容器内路径，播放取 basename 走流式代理
  const handlePlayRecording = async (recordingPath: string) => {
    const name = recordingPath.split('/').pop() || ''
    try {
      const blob = await fetchFsRecordingBlob(name)
      setPlaying({ name, url: URL.createObjectURL(blob) })
    } catch {
      message.error(t('拉取录音失败（文件可能已清理）'))
    }
  }

  const closePlayer = () => {
    if (playing) URL.revokeObjectURL(playing.url)
    setPlaying(null)
  }

  // 备注姓名：把主叫号 → 客户名写入联系人库，下次该号来电弹屏/话机显示名字
  const openContact = (number: string) => {
    contactForm.resetFields()
    setContactModal({ number })
  }

  const handleContactSave = async (values: { name: string; remark?: string }) => {
    if (!contactModal) return
    setContactSaving(true)
    try {
      await upsertCcContact({ number: contactModal.number, name: values.name.trim(), remark: values.remark?.trim() })
      message.success(t('已为 {{number}} 备注「{{name}}」，下次来电即显示', { number: contactModal.number, name: values.name.trim() }))
      setContactModal(null)
    } catch (e) {
      message.error((e as Error)?.message || t('备注失败'))
    } finally {
      setContactSaving(false)
    }
  }

  // 转写质检：入队后后台跑（录音不再进请求内存），前端轮询任务状态。
  // 轮询 2s 一次、上限 5 分钟；组件卸载或换通话时由 transcribePollRef 中止。
  const handleTranscribe = async (callId: string) => {
    setTranscribing(callId)
    const token = {}
    transcribePollRef.current = token
    try {
      const accepted = await transcribeCall(callId)
      if (!accepted.created) message.info(t('该通话已有转写任务在进行，正在等待结果'))

      const deadline = Date.now() + 5 * 60 * 1000
      for (;;) {
        if (transcribePollRef.current !== token) return // 已被后续操作取代
        const res = await getTranscribeJob(accepted.job_id)
        if (res.job.status === 'done') {
          setQc({ ...res, callId })
          return
        }
        if (res.job.status === 'failed') {
          message.error(res.job.error || t('转写失败（ASR 未配置或录音不可用）'))
          return
        }
        if (Date.now() > deadline) {
          message.warning(t('转写仍在进行，稍后可重新点击查看结果'))
          return
        }
        await new Promise((r) => setTimeout(r, 2000))
      }
    } catch (e) {
      message.error((e as Error)?.message || t('转写失败（ASR 未配置或录音不可用）'))
    } finally {
      if (transcribePollRef.current === token) {
        transcribePollRef.current = null
        setTranscribing(null)
      }
    }
  }

  const columns: ColumnsType<CcCall> = [
    { title: 'ID', dataIndex: 'id', width: 56, responsive: ['xxl'] },
    {
      title: t('呼叫'),
      dataIndex: 'direction',
      width: 80,
      render: (v: string) =>
        v === 'outbound' ? (
          <Tag icon={<ArrowUpOutlined />} color="cyan" variant="filled" style={{ marginInlineEnd: 0 }}>{t('呼出')}</Tag>
        ) : (
          <Tag icon={<ArrowDownOutlined />} color="geekblue" variant="filled" style={{ marginInlineEnd: 0 }}>{t('呼入')}</Tag>
        ),
    },
    {
      title: t('主叫'),
      dataIndex: 'caller',
      width: 112,
      ellipsis: true,
      render: (v: string) => <span className="cell-mono">{v || '—'}</span>,
    },
    {
      title: t('被叫'),
      dataIndex: 'callee',
      width: 104,
      ellipsis: true,
      render: (v: string) => <span className="cell-mono">{v || '—'}</span>,
    },
    {
      title: `${t('坐席')} / ${t('队列')}`,
      key: 'agent_queue',
      width: 112,
      ellipsis: true,
      render: (_, row) => {
        if (!row.agent_ext && !row.queue) return <span className="cell-dim">—</span>
        return (
          <div style={{ display: 'flex', alignItems: 'center', gap: 4, minWidth: 0, overflow: 'hidden' }}>
            {row.agent_ext && <span className="cell-mono">{row.agent_ext}</span>}
            {row.queue && (
              <Tooltip title={row.queue}>
                <Tag
                  variant="filled"
                  style={{ marginInlineEnd: 0, maxWidth: '100%', overflow: 'hidden', textOverflow: 'ellipsis' }}
                >
                  {row.queue}
                </Tag>
              </Tooltip>
            )}
          </div>
        )
      },
    },
    {
      title: `${t('状态')} / ${t('原因')}`,
      dataIndex: 'status',
      width: 114,
      render: (v: string, row: CcCall) => {
        const reason = (row.hangup_class ? (HANGUP_CLASS_LABEL[row.hangup_class] ? t(HANGUP_CLASS_LABEL[row.hangup_class]) : row.hangup_class) : '') || row.hangup_cause
        return (
          <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-start', gap: 2, minWidth: 0 }}>
            {statusTag(v, t)}
            {reason && (
              <Tooltip title={row.hangup_cause || reason}>
                <span
                  className="cell-dim"
                  style={{ fontSize: 12, maxWidth: '100%', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}
                >
                  {reason}
                </span>
              </Tooltip>
            )}
          </div>
        )
      },
    },
    {
      title: t('时长'),
      dataIndex: 'duration_sec',
      width: 76,
      render: (v: number, row: CcCall) => (
        <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-start', gap: 2 }}>
          <span>{formatDuration(v, t)}</span>
          {row.collected_digits && (
            <Tooltip title={t('收号')}>
              <span className="cell-mono cell-dim" style={{ fontSize: 12 }}>
                #{row.collected_digits}
              </span>
            </Tooltip>
          )}
        </div>
      ),
    },
    {
      title: t('MOS 质量分'),
      dataIndex: 'mos',
      width: 118,
      render: (v: number | undefined, row: CcCall) => {
        const hasQuality = (typeof v === 'number' && v > 0)
          || row.pdd_ms != null
          || row.jitter_ms != null
          || row.packet_loss_pct != null
          || Boolean(row.gateway_name)
          || Boolean(row.hangup_disposition)
        if (!hasQuality) return <span className="cell-dim">—</span>

        const tooltipContent = (
          <div style={{ fontSize: 12, lineHeight: 1.7 }}>
            {typeof v === 'number' && v > 0 && (
              <div>{t('MOS 质量分')}: {v.toFixed(2)}</div>
            )}
            <div>{t('接续延迟 PDD')}: {row.pdd_ms != null ? `${row.pdd_ms} ms` : '—'}</div>
            <div>{t('网络抖动')}: {row.jitter_ms != null ? `${row.jitter_ms.toFixed(1)} ms` : '—'}</div>
            <div>{t('丢包率')}: {row.packet_loss_pct != null ? `${row.packet_loss_pct.toFixed(2)}%` : '—'}</div>
            <div>{t('中继网关')}: {row.gateway_name || '—'}</div>
            <div>{t('挂断方')}: {formatHangupDisposition(row.hangup_disposition, t)}</div>
          </div>
        )

        return (
          <Tooltip title={tooltipContent}>
            <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-start', gap: 2, minWidth: 0 }}>
              {typeof v === 'number' && v > 0 ? (
                <Tag style={mosBadgeStyle(v)}>
                  {v.toFixed(2)}
                </Tag>
              ) : (
                <span className="cell-dim">—</span>
              )}
              {row.gateway_name && (
                <span
                  className="cell-dim cell-mono"
                  style={{ fontSize: 11, maxWidth: '100%', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}
                >
                  {row.gateway_name}
                </span>
              )}
            </div>
          </Tooltip>
        )
      },
    },
    {
      title: t('AMD / 告警'),
      key: 'amd_alerts',
      width: 124,
      render: (_, row) => {
        const hasAmd = Boolean(row.amd_result)
        const alertCount = row.live_alert_count ?? 0
        if (!hasAmd && alertCount <= 0) return <span className="cell-dim">—</span>
        const amdMeta = row.amd_result ? formatCompactAmd(row.amd_result, t) : null
        return (
          <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-start', gap: 4 }}>
            {amdMeta && (
              <Tooltip
                title={
                  row.amd_latency_ms != null
                    ? t('流式 AMD：{{label}}（{{ms}} ms）', { label: amdMeta.fullLabel, ms: row.amd_latency_ms })
                    : amdMeta.fullLabel
                }
              >
                <Tag
                  color={amdMeta.color}
                  icon={<SoundOutlined />}
                  variant="filled"
                  style={{ marginInlineEnd: 0, fontSize: 11 }}
                >
                  {amdMeta.label}
                </Tag>
              </Tooltip>
            )}
            {alertCount > 0 && (
              <Tooltip title={t('通话期间触发 {{n}} 条实时合规告警', { n: alertCount })}>
                <Tag
                  color="error"
                  icon={<WarningOutlined />}
                  variant="filled"
                  style={{ marginInlineEnd: 0, fontSize: 11, fontVariantNumeric: 'tabular-nums' }}
                >
                  {t('{{n}} 告警', { n: alertCount })}
                </Tag>
              </Tooltip>
            )}
          </div>
        )
      },
    },
    {
      title: t('收号'),
      dataIndex: 'collected_digits',
      width: 76,
      responsive: ['xxl'],
      render: (v: string) =>
        v ? <Tag color="cyan" variant="filled" className="cell-mono" style={{ marginInlineEnd: 0 }}>{v}</Tag> : <span className="cell-dim">—</span>,
    },
    { title: t('开始时间'), dataIndex: 'started_at', width: 172, className: 'cell-time', render: formatDateTime },
    {
      title: t('录音'),
      dataIndex: 'recording',
      width: 112,
      render: (v: string, row: CcCall) =>
        v || row.recording_storage_key ? (
          <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-start', gap: 4 }}>
            {v && (
              <Button size="small" icon={<PlayCircleOutlined />} onClick={() => handlePlayRecording(v)}>{t('播放')}</Button>
            )}
            {row.recording_storage_key && (
              <Tooltip
                title={
                  <div style={{ fontSize: 12, lineHeight: 1.7 }}>
                    <div>{t('对象存储路径')}: {row.recording_storage_key}</div>
                    {row.recording_sha256 && <div>SHA-256: {row.recording_sha256.slice(0, 16)}…</div>}
                    {row.recording_size_bytes ? <div>{t('归档大小')}: {formatBytes(row.recording_size_bytes)}</div> : null}
                    {row.recording_expires_at ? <div>{t('留存到期')}: {formatDateTime(row.recording_expires_at)}</div> : null}
                  </div>
                }
              >
                <Tag color="blue" icon={<CloudOutlined />} variant="filled" style={{ marginInlineEnd: 0, fontSize: 11 }}>
                  {t('MinIO 归档')}
                </Tag>
              </Tooltip>
            )}
          </div>
        ) : (
          <span className="cell-dim">—</span>
        ),
    },
    {
      title: t('转写质检'),
      key: 'transcribe',
      width: 122,
      render: (_, row) =>
        row.recording ? (
          <Button
            size="small"
            icon={<AudioOutlined />}
            loading={transcribing === row.call_id}
            onClick={() => handleTranscribe(row.call_id)}
          >
            {t('转写质检')}
          </Button>
        ) : (
          <span className="cell-dim">—</span>
        ),
    },
    {
      title: t('话后小结'),
      dataIndex: 'disposition',
      width: 150,
      render: (v?: string, row?: CcCall) => {
        if (!v && !row?.wrap_up_note) return <span className="cell-dim">—</span>
        const meta = v ? CC_DISPOSITION_META[v] : undefined
        return (
          <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-start', gap: 2 }}>
            {v ? <Tag color={meta?.color || 'default'} variant="filled" style={{ marginInlineEnd: 0 }}>{meta ? t(meta.label) : v}</Tag> : null}
            {row?.wrap_up_note ? (
              <Tooltip title={row.wrap_up_note}>
                <span className="cell-dim" style={{ fontSize: 12, maxWidth: 130, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                  {row.wrap_up_note}
                </span>
              </Tooltip>
            ) : null}
          </div>
        )
      },
    },
    {
      title: t('操作'),
      key: 'action',
      width: 92,
      fixed: 'right' as const,
      align: 'center' as const,
      render: (_, row) => (
        <TableRowActions
          maxInline={2}
          actions={[
            {
              key: 'wrapup',
              label: t('话后小结'),
              icon: <FormOutlined />,
              onClick: () => {
                let parsedTags: string[] = []
                try {
                  const arr = JSON.parse(row.tags_json || '[]')
                  if (Array.isArray(arr)) parsedTags = arr.map(String)
                } catch {
                  /* ignore */
                }
                wrapUpForm.setFieldsValue({
                  disposition: row.disposition || 'resolved',
                  tags: parsedTags,
                  wrap_up_note: row.wrap_up_note || '',
                  callback_at: row.callback_at ? dayjs(row.callback_at) : null,
                })
                setWrapUpModal(row)
              },
            },
            {
              key: 'note',
              label: t('备注姓名'),
              icon: <UserOutlined />,
              disabled: !row.caller,
              onClick: () => openContact(row.caller),
            },
          ]}
        />
      ),
    },
  ]

  return (
    <ListPageShell
      className="cc-calls-page"
      filter={
        <ListFilterForm
          form={searchForm}
          onFinish={handleSearch}
          initialValues={params}
        >
          <Form.Item name="caller">
            <Input placeholder={t('主叫号码')} prefix={<PhoneOutlined />} allowClear style={{ width: 200 }} />
          </Form.Item>
          <Form.Item name="agent_ext">
            <Input placeholder={t('坐席分机')} allowClear style={{ width: 140 }} />
          </Form.Item>
          <Form.Item name="status">
            <Select placeholder={t('状态')} style={{ width: 130 }} allowClear>
              {Object.entries(STATUS_META).map(([value, meta]) => (
                <Select.Option key={value} value={value}>{t(meta.label)}</Select.Option>
              ))}
            </Select>
          </Form.Item>
          <Form.Item name="disposition">
            <Select placeholder={t('话后小结')} style={{ width: 130 }} allowClear>
              {Object.entries(CC_DISPOSITION_META).map(([value, meta]) => (
                <Select.Option key={value} value={value}>{t(meta.label)}</Select.Option>
              ))}
            </Select>
          </Form.Item>
          <Form.Item className="list-filter-actions">
            <Space>
              <Button type="primary" htmlType="submit" icon={<SearchOutlined />}>{t('查询')}</Button>
              <Button icon={<ReloadOutlined />} onClick={handleReset}>{t('重置')}</Button>
            </Space>
          </Form.Item>
        </ListFilterForm>
      }
      toolbar={
        <TableToolbar
          title="呼叫话单"
          total={total}
          extra={
            <Space size={16} wrap>
              <FsBadge fs={fs} />
              <Button
                icon={<ThunderboltOutlined />}
                loading={testing}
                disabled={!fs?.configured}
                onClick={handleWebhookTest}
              >
                {t('Webhook 测试')}
              </Button>
              <Button icon={<ApiOutlined />} onClick={() => getCcFsStatus().then(setFs)}>
                {t('检测连接')}
              </Button>
              <Button
                icon={<DownloadOutlined />}
                disabled={list.length === 0}
                onClick={() => {
                  downloadCsv(
                    'cc-calls.csv',
                    [
                      { header: 'Call ID', value: (r) => r.call_id },
                      { header: t('方向'), value: (r) => r.direction },
                      { header: t('主叫号码'), value: (r) => r.caller },
                      { header: t('被叫号码'), value: (r) => r.callee },
                      { header: t('坐席分机'), value: (r) => r.agent_ext || '' },
                      { header: t('状态'), value: (r) => t(STATUS_META[r.status]?.label || r.status) },
                      { header: t('通话时长(秒)'), value: (r) => r.duration_sec ?? 0 },
                      { header: t('MOS 质量分'), value: (r) => (r.mos != null && r.mos > 0 ? r.mos.toFixed(2) : '') },
                      { header: t('AMD 结果'), value: (r) => (r.amd_result ? formatCompactAmd(r.amd_result, t).fullLabel : '') },
                      { header: t('实时告警数'), value: (r) => r.live_alert_count ?? 0 },
                      { header: t('接续延迟 PDD'), value: (r) => r.pdd_ms ?? '' },
                      { header: t('中继网关'), value: (r) => r.gateway_name || '' },
                      { header: t('开始时间'), value: (r) => formatDateTime(r.started_at || r.created_at) },
                    ],
                    list,
                  )
                }}
              >
                {t('导出')}
              </Button>
              <Button icon={<ReloadOutlined />} onClick={() => void reload()}>{t('刷新')}</Button>
            </Space>
          }
        />}
      >
        <Table
          rowKey="id"
          className="list-table"
          tableLayout="fixed"
          columns={columns}
          dataSource={list}
          loading={loading}
          scroll={{ x: 1300 }}
          locale={{ emptyText: <GlassEmpty text="暂无话单记录" compact /> }}
          pagination={{
            total,
            current: params.page,
            pageSize: params.page_size,
            showSizeChanger: true,
            showQuickJumper: true,
            showTotal: (n) => t('共 {{n}} 条', { n }),
            onChange: (page, page_size) => setParams({ ...params, page, page_size }),
          }}
        />

      <Modal title={playing?.name} open={!!playing} onCancel={closePlayer} footer={null} destroyOnHidden>
        {playing && (
          // eslint-disable-next-line jsx-a11y/media-has-caption
          <audio controls autoPlay src={playing.url} style={{ width: '100%' }} />
        )}
      </Modal>

      <Modal
        title={t('备注姓名：{{number}}', { number: contactModal?.number ?? '' })}
        open={!!contactModal}
        onCancel={() => setContactModal(null)}
        onOk={() => contactForm.submit()}
        confirmLoading={contactSaving}
        okText={t('保存')}
        destroyOnHidden
      >
        <Form form={contactForm} layout="vertical" onFinish={handleContactSave} style={{ marginTop: 8 }}>
          <Form.Item
            name="name"
            label={t('客户名')}
            rules={[{ required: true, message: t('请输入客户名') }, { max: 128, message: t('最多 128 字') }]}
          >
            <Input placeholder={t('下次该号来电时话机/弹屏显示此名')} prefix={<UserOutlined />} maxLength={128} />
          </Form.Item>
          <Form.Item name="remark" label={t('备注（可选）')} rules={[{ max: 256, message: t('最多 256 字') }]}>
            <Input.TextArea placeholder={t('内部备注，仅记录用')} rows={2} maxLength={256} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={<Space><AudioOutlined />{t('录音转写质检')}</Space>}
        open={!!qc}
        onCancel={() => setQc(null)}
        footer={null}
        destroyOnHidden
        width="min(720px, calc(100vw - 32px))"
      >
        {qc && (
          <Space orientation="vertical" size={16} style={{ width: '100%' }}>
            <Space size={24} align="center" wrap>
              <Progress
                type="circle"
                percent={qc.score ?? 0}
                size={90}
                format={(p) => <span style={{ color: scoreColor(qc.score ?? 0) }}>{p}</span>}
                strokeColor={scoreColor(qc.score ?? 0)}
              />
              <div>
                <div style={{ fontSize: 13, marginBottom: 8 }}>{t('命中关键词')}</div>
                <Space size={6} wrap>
                  {qc.hits?.length ? qc.hits.map((h) => (
                    <Tag
                      key={h.word}
                      color={h.type === 'forbidden' ? 'red' : h.count > 0 ? 'green' : 'default'}
                    >
                      {h.type === 'forbidden' ? t('禁') : t('必')} {h.word}
                      {h.type === 'forbidden' ? ` ×${h.count}` : h.count > 0 ? ' ✓' : t('缺失')}
                    </Tag>
                  )) : <span className="cell-dim">{t('无命中')}</span>}
                </Space>
              </div>
            </Space>
            <div>
              <div style={{ fontSize: 13, marginBottom: 8 }}>{t('转写全文')}</div>
              <div
                style={{
                  maxHeight: 320,
                  overflow: 'auto',
                  padding: 12,
                  borderRadius: 8,
                  background: 'rgba(128,128,160,0.08)',
                  lineHeight: 1.9,
                  whiteSpace: 'pre-wrap',
                }}
              >
                {highlightText(qc.text ?? '', qc.hits ?? [])}
              </div>
            </div>
          </Space>
        )}
      </Modal>
      <Modal
        title={t('话后小结：{{caller}} → {{callee}}', {
          caller: wrapUpModal?.caller || '—',
          callee: wrapUpModal?.callee || '—',
        })}
        open={!!wrapUpModal}
        onCancel={() => setWrapUpModal(null)}
        onOk={() => wrapUpForm.submit()}
        confirmLoading={wrapUpSaving}
        okText={t('保存小结')}
        destroyOnHidden
      >
        <Form
          form={wrapUpForm}
          layout="vertical"
          style={{ marginTop: 8 }}
          onFinish={async (vals) => {
            if (!wrapUpModal) return
            setWrapUpSaving(true)
            try {
              await saveCallWrapUp(wrapUpModal.call_id, {
                disposition: vals.disposition,
                tags: vals.tags ?? [],
                wrap_up_note: vals.wrap_up_note?.trim() || '',
                callback_at: vals.callback_at ? vals.callback_at.toISOString() : undefined,
              })
              message.success(t('话后小结已保存'))
              setWrapUpModal(null)
              void reload()
            } catch {
              message.error(t('保存话后小结失败'))
            } finally {
              setWrapUpSaving(false)
            }
          }}
        >
          <Form.Item
            name="disposition"
            label={t('处理结果分类')}
            rules={[{ required: true, message: t('请选择处理结果') }]}
          >
            <Select
              options={Object.entries(CC_DISPOSITION_META).map(([value, meta]) => ({
                value,
                label: t(meta.label),
              }))}
            />
          </Form.Item>
          <Form.Item name="tags" label={t('通话标签（可自定义输入）')}>
            <Select
              mode="tags"
              placeholder={t('例如：高意向、续费咨询、已转工单')}
              options={[
                { value: 'VIP', label: 'VIP' },
                { value: '续费咨询', label: t('续费咨询') },
                { value: '技术支持', label: t('技术支持') },
                { value: '投诉回访', label: t('投诉回访') },
              ]}
            />
          </Form.Item>
          <Form.Item name="wrap_up_note" label={t('沟通摘要与跟进记录')}>
            <Input.TextArea rows={3} maxLength={2000} placeholder={t('记录客户核心诉求、承诺事项及后续跟进计划')} />
          </Form.Item>
          <Form.Item name="callback_at" label={t('预约回访时间（可选）')}>
            <DatePicker showTime style={{ width: '100%' }} />
          </Form.Item>
        </Form>
      </Modal>
    </ListPageShell>
  )
}
