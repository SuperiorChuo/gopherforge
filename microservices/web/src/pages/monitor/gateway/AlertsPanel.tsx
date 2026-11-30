import { useCallback, useEffect, useState } from 'react'
import { Alert, Button, Card, Space, Tag } from 'antd'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { gatewayAlertClient } from '@/api/monitor/gateway'
import type { MonitorAlertRule, MonitorAlertSummary, AlertRuleState } from '@/api/monitor'
import StatusPill from '@/components/common/StatusPill'
import { STATE_META } from '../alerts/helpers'

const states: AlertRuleState[] = ['firing', 'pending', 'no_data', 'error']

export default function AlertsPanel() {
  const { t } = useTranslation()
  const [data, setData] = useState<{ summary: MonitorAlertSummary; rules: MonitorAlertRule[] } | null>(null)
  const [failed, setFailed] = useState(false)
  const [reload, setReload] = useState(0)
  const retry = useCallback(() => setReload((value) => value + 1), [])
  useEffect(() => {
    let active = true
    let busy = false
    const load = async () => {
      if (busy || document.hidden) return
      busy = true
      try {
        const [summary, ...pages] = await Promise.all([
          gatewayAlertClient.getSummary(),
          ...states.map((state) => gatewayAlertClient.getRules({ page: 1, page_size: 5, enabled: true, state })),
        ])
        if (active) { setData({ summary, rules: pages.flatMap((page) => page.list ?? []) }); setFailed(false) }
      } catch { if (active) setFailed(true) }
      finally { busy = false }
    }
    void load()
    const timer = window.setInterval(() => { void load() }, 30000)
    return () => { active = false; window.clearInterval(timer) }
  }, [reload])
  return <Card title={t('当前网关告警')} extra={<Link to="/monitor/gateway?tab=alerts">{t('管理告警规则')}</Link>}>
    {failed && <Alert type="warning" showIcon message={t('告警概览暂不可用')} action={<Button onClick={retry}>{t('重试')}</Button>} />}
    <Space wrap>
      <Tag>{t('告警中')} {data?.summary.firing ?? '—'}</Tag>
      <Tag>{t('等待确认')} {data?.summary.pending ?? '—'}</Tag>
      <Tag>{t('样本不足')} {data?.summary.no_data ?? '—'}</Tag>
      <Tag>{t('采集异常')} {data?.summary.error ?? '—'}</Tag>
    </Space>
    {data?.rules.length ? <ul style={{ paddingInlineStart: 20, marginBottom: 0 }}>
      {data.rules.map((rule) => <li key={rule.id} style={{ marginBlock: 10, overflowWrap: 'anywhere' }}>
        <Space wrap><StatusPill tone={STATE_META[rule.state].tone} label={STATE_META[rule.state].label} pulse={rule.state === 'firing'} />
          <Link to={`/monitor/gateway?tab=alerts&rule_id=${rule.id}`}>{rule.name}</Link>
          {rule.target && <span>{rule.target}</span>}
          {rule.firing_since && rule.state !== 'firing' && <span>{t('告警尚未恢复')}</span>}
        </Space>
      </li>)}
    </ul> : data && <p>{data.summary.enabled ? t('当前没有网关告警') : t('尚未启用网关告警规则')}</p>}
  </Card>
}
