import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { BellOutlined, CheckCircleOutlined, ReloadOutlined, StopOutlined } from '@ant-design/icons'
import { Button, Input, Modal, Space, Tag } from 'antd'
import dayjs from 'dayjs'
import {
  ackAlertEvent,
  getAlertEvents,
  getAlertRules,
  silenceAlertRule,
  type AlertAckStatus,
  type MonitorAlertEvent,
  type MonitorAlertRule,
} from '@/api/monitor'
import GlassSegmented from '@/components/common/GlassSegmented'
import { GlassButton } from '@/components/liquid-glass'
import { usePermission } from '@/hooks/usePermission'
import { message } from '@/utils/feedback'
import { MOBILE_GLASS_SECONDARY } from '../nav'

const ACK_META: Record<string, { label: string; color: string }> = {
  unacked: { label: '待认领', color: 'warning' },
  acked: { label: '处理中', color: 'processing' },
  resolved: { label: '已解决', color: 'success' },
}

export default function MobileAlertsPage() {
  const { t } = useTranslation()
  const { hasPerm } = usePermission()
  const canManage = hasPerm('system:alert:manage')
  const [tab, setTab] = useState<'rules' | 'events'>('rules')
  const [rules, setRules] = useState<MonitorAlertRule[]>([])
  const [events, setEvents] = useState<MonitorAlertEvent[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState(false)
  const [actingId, setActingId] = useState<number | null>(null)
  const [ackModalEvent, setAckModalEvent] = useState<MonitorAlertEvent | null>(null)
  const [ackTargetStatus, setAckTargetStatus] = useState<AlertAckStatus>('acked')
  const [ackNote, setAckNote] = useState('')

  const load = useCallback(async () => {
    setLoading(true)
    setError(false)
    try {
      if (tab === 'rules') {
        const res = await getAlertRules({ page: 1, page_size: 30, state: 'firing' })
        setRules(res.list ?? [])
      } else {
        const res = await getAlertEvents({ page: 1, page_size: 30 })
        setEvents(res.list ?? [])
      }
    } catch {
      setError(true)
    } finally {
      setLoading(false)
    }
  }, [tab])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void load()
    })
    return () => {
      active = false
    }
  }, [load])

  const handleSilence = async (rule: MonitorAlertRule, minutes: number) => {
    setActingId(rule.id)
    try {
      await silenceAlertRule(rule.id, minutes)
      message.success(t('已静默规则「{{name}}」{{hours}} 小时', { name: rule.name, hours: minutes / 60 }))
      await load()
    } catch {
      message.error(t('静默告警规则失败'))
    } finally {
      setActingId(null)
    }
  }

  const openAckModal = (ev: MonitorAlertEvent, nextStatus: AlertAckStatus) => {
    setAckModalEvent(ev)
    setAckTargetStatus(nextStatus)
    setAckNote(ev.ack_note || '')
  }

  const submitAck = async () => {
    if (!ackModalEvent) return
    setActingId(ackModalEvent.id)
    try {
      await ackAlertEvent(ackModalEvent.id, {
        ack_status: ackTargetStatus,
        ack_note: ackNote.trim() || undefined,
      })
      message.success(ackTargetStatus === 'resolved' ? t('告警事件已标记解决') : t('已认领该告警事件'))
      setAckModalEvent(null)
      setAckNote('')
      await load()
    } catch {
      message.error(t('更新告警认领状态失败'))
    } finally {
      setActingId(null)
    }
  }

  return (
    <main className="m-page">
      <div className="m-page-head">
        <div className="m-page-titles">
          <p className="m-page-summary">
            {tab === 'rules'
              ? t('正在告警 {{n}} 条', { n: rules.length })
              : t('最近告警事件 {{n}} 条', { n: events.length })}
          </p>
        </div>
        <GlassButton
          size="sm"
          material="tinted"
          aria-label={t('刷新')}
          className={`!h-10 !w-10 !px-0 ${MOBILE_GLASS_SECONDARY}`}
          onClick={() => void load()}
        >
          <ReloadOutlined />
        </GlassButton>
      </div>

      <div className="m-chip-row items-center">
        <GlassSegmented
          size="md"
          value={tab}
          onChange={(v) => setTab(v as 'rules' | 'events')}
          options={[
            { value: 'rules', label: t('触发中规则') },
            { value: 'events', label: t('值班认领') },
          ]}
        />
      </div>

      {loading ? (
        <div className="m-row is-static"><span className="m-skel" /></div>
      ) : error ? (
        <div className="m-empty">
          <p>{t('暂时不可用')}</p>
          <GlassButton
            size="sm"
            material="tinted"
            className={`mt-2 ${MOBILE_GLASS_SECONDARY}`}
            onClick={() => void load()}
          >
            {t('重试')}
          </GlassButton>
        </div>
      ) : tab === 'rules' ? (
        rules.length === 0 ? (
          <div className="m-empty">{t('当前无告警')}</div>
        ) : (
          <div className="m-list">
            {rules.map((row) => (
              <article key={row.id} className="m-row is-static">
                <div className="m-row-top">
                  <Space size={4}>
                    <span className="m-pill is-bad">{t('告警中')}</span>
                    {row.severity && <Tag color={row.severity === 'critical' ? 'error' : 'warning'} style={{ margin: 0 }}>{row.severity}</Tag>}
                  </Space>
                  <time>{row.firing_since ? dayjs(row.firing_since).format('MM-DD HH:mm') : '--'}</time>
                </div>
                <strong>{row.name}</strong>
                <p>
                  {row.metric} {row.operator} {row.threshold}
                  {row.last_value != null ? ` · ${row.last_value}` : ''}
                </p>
                {canManage && (
                  <Space wrap size={6} style={{ marginTop: 8 }}>
                    <Button
                      size="middle"
                      className="m-touch-btn"
                      icon={<StopOutlined />}
                      loading={actingId === row.id}
                      onClick={() => void handleSilence(row, 60)}
                    >
                      {t('静默 1h')}
                    </Button>
                    <Button
                      size="middle"
                      className="m-touch-btn"
                      loading={actingId === row.id}
                      onClick={() => void handleSilence(row, 240)}
                    >
                      {t('静默 4h')}
                    </Button>
                    <Button
                      size="middle"
                      className="m-touch-btn"
                      loading={actingId === row.id}
                      onClick={() => void handleSilence(row, 1440)}
                    >
                      {t('静默 24h')}
                    </Button>
                  </Space>
                )}
              </article>
            ))}
          </div>
        )
      ) : events.length === 0 ? (
        <div className="m-empty">{t('暂无告警事件')}</div>
      ) : (
        <div className="m-list">
          {events.map((ev) => {
            const ackStatus = ev.ack_status || 'unacked'
            const ackMeta = ACK_META[ackStatus] ?? ACK_META.unacked
            return (
              <article key={ev.id} className="m-row is-static">
                <div className="m-row-top">
                  <Space size={4}>
                    <Tag color={ackMeta.color} variant="filled" style={{ margin: 0 }}>{t(ackMeta.label)}</Tag>
                    {ev.severity && <Tag style={{ margin: 0 }}>{ev.severity}</Tag>}
                  </Space>
                  <time>{ev.created_at ? dayjs(ev.created_at).format('MM-DD HH:mm') : '--'}</time>
                </div>
                <strong>{ev.rule_name || ev.metric}</strong>
                <p>
                  {ev.metric} · {ev.value} ({t('阈值')} {ev.threshold})
                  {ev.ack_by_name ? ` · ${t('认领人')} ${ev.ack_by_name}` : ''}
                </p>
                {ev.ack_note && <p style={{ opacity: 0.8 }}>{ev.ack_note}</p>}
                {canManage && ackStatus !== 'resolved' && (
                  <Space wrap size={6} style={{ marginTop: 8 }}>
                    {ackStatus === 'unacked' && (
                      <Button
                        size="middle"
                        className="m-touch-btn"
                        type="primary"
                        icon={<BellOutlined />}
                        loading={actingId === ev.id}
                        onClick={() => openAckModal(ev, 'acked')}
                      >
                        {t('值班认领')}
                      </Button>
                    )}
                    <Button
                      size="middle"
                      className="m-touch-btn"
                      icon={<CheckCircleOutlined />}
                      loading={actingId === ev.id}
                      onClick={() => openAckModal(ev, 'resolved')}
                    >
                      {t('标记已解决')}
                    </Button>
                  </Space>
                )}
              </article>
            )
          })}
        </div>
      )}

      <Modal
        title={ackTargetStatus === 'resolved' ? t('标记告警已解决') : t('值班认领告警')}
        open={Boolean(ackModalEvent)}
        onOk={() => void submitAck()}
        onCancel={() => setAckModalEvent(null)}
        confirmLoading={actingId !== null}
        destroyOnHidden
      >
        <Space orientation="vertical" size={10} style={{ width: '100%' }}>
          <div style={{ fontSize: 13 }}>{ackModalEvent?.rule_name || ackModalEvent?.metric}</div>
          <Input.TextArea
            rows={3}
            maxLength={300}
            value={ackNote}
            onChange={(e) => setAckNote(e.target.value)}
            placeholder={t('填写排查进展或处置备注（可选）')}
          />
        </Space>
      </Modal>
    </main>
  )
}
