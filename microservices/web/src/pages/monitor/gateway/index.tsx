import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Alert, Badge, Button, Card, Descriptions, Form, Input, Modal, Result, Select, Space, Spin, Table, Tabs, Tag, Typography } from 'antd'
import { ApiOutlined, ArrowRightOutlined, LockOutlined, ReloadOutlined } from '@ant-design/icons'
import { useTranslation } from 'react-i18next'
import { useSearchParams } from 'react-router-dom'
import AlertRulesPage from '../alerts'
import AlertsPanel from './AlertsPanel'
import GatewayDashboard from './Dashboard'
import AlertReplay from './AlertReplay'
const GatewayTopology = lazy(() => import('./GatewayTopology'))
import { replayMetric } from './dashboard-data'
import { gatewayAlertClient } from '@/api/monitor/gateway'
import { useAppSelector } from '@/hooks/store'
import { usePermission } from '@/hooks/usePermission'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'
import { getGatewayOverview, getGatewayHistory, publishGateway, diagnoseGateway, type GatewayDiagnostic, type GatewayOverview, type GatewayRevision, type GatewayRoute } from '@/api/monitor/gateway'
import { getServicesHealth, type MonitorAlertEvent, type ServiceHealthRow } from '@/api/monitor'
import DynamicIslandPill, { type DynamicIslandTone } from '@/components/dinggao/DynamicIslandPill'
import { message } from '@/utils/feedback'
import PolicyModal, { type PolicyEdit } from './PolicyModal'
import './styles.css'

const { Text, Title } = Typography
const number = (value: number | undefined, suffix = '') => value === undefined ? '—' : `${value.toFixed(2)}${suffix}`

export default function GatewayPage() {
  const { t } = useTranslation()
  const platformAdmin = useAppSelector((s) => s.auth.userInfo?.is_platform_admin)
  if (!platformAdmin) return <Result status="403" title={t('仅平台管理员可访问')} />
  return <GatewayConsole />
}

function GatewayConsole() {
  const { t } = useTranslation()
  const userMap = useUserNameMap()
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab = searchParams.get('tab') || 'overview'
  const rawRuleID = Number(searchParams.get('rule_id'))
  const ruleID = Number.isSafeInteger(rawRuleID) && rawRuleID > 0 ? rawRuleID : undefined
  const initialView = ruleID || searchParams.get('view') === 'events' ? 'events' : 'rules'
  const [replayEvent, setReplayEvent] = useState<MonitorAlertEvent | null>(null)
  const { hasPerm } = usePermission()
  const [data, setData] = useState<GatewayOverview | null>(null)
  const [health, setHealth] = useState<ServiceHealthRow[]>([])
  const [healthFailed, setHealthFailed] = useState(false)
  const [history, setHistory] = useState<GatewayRevision[]>([])
  const [loading, setLoading] = useState(true)
  const [failed, setFailed] = useState(false)
  const [refreshKey, setRefreshKey] = useState(0)
  const [historyFailed, setHistoryFailed] = useState(false)
  const [query, setQuery] = useState('')
  const [edit, setEdit] = useState<PolicyEdit | null>(null)
  const [rollback, setRollback] = useState<{ revision: number; expected: number } | null>(null)
  const [reason, setReason] = useState('')
  const [publishing, setPublishing] = useState(false)
  const [diagnostic, setDiagnostic] = useState<GatewayDiagnostic | null>(null)
  const [diagnosing, setDiagnosing] = useState(false)
  const inFlight = useRef(false)
  const active = useRef(true)

  const refresh = useCallback(async () => {
    if (inFlight.current) return
    inFlight.current = true
    setLoading(true)
    const results = await Promise.allSettled([getGatewayOverview(), getGatewayHistory(), getServicesHealth()])
    if (active.current) {
      const [overview, revisions, services] = results
      if (overview.status === 'fulfilled' && overview.value && typeof overview.value === 'object' && overview.value.state) {
        setData({
          ...overview.value,
          routes: Array.isArray(overview.value.routes) ? overview.value.routes : [],
          policies: Array.isArray(overview.value.policies) ? overview.value.policies : [],
          warnings: Array.isArray(overview.value.warnings) ? overview.value.warnings : [],
          metrics: overview.value.metrics ?? {},
        })
        setFailed(false)
      } else {
        setFailed(true)
      }
      if (revisions.status === 'fulfilled') {
        const revList = Array.isArray(revisions.value?.list) ? revisions.value.list : []
        setHistory((items) => [...new Map([...items, ...revList].map((item) => [item.id, item])).values()].sort((a, b) => b.id - a.id))
        setHistoryFailed(false)
      } else setHistoryFailed(true)
      if (services.status === 'fulfilled') { setHealth(Array.isArray(services.value?.list) ? services.value.list : []); setHealthFailed(false) } else setHealthFailed(true)
      setLoading(false)
    }
    inFlight.current = false
  }, [])
  useEffect(() => {
    active.current = true
    const initial = window.setTimeout(() => void refresh(), 0)
    const timer = window.setInterval(() => { if (!document.hidden) void refresh() }, 10000)
    return () => { active.current = false; window.clearTimeout(initial); window.clearInterval(timer) }
  }, [refresh])

  const warnings = useMemo(() => (Array.isArray(data?.warnings) ? data.warnings : []), [data])
  const policies = useMemo(() => (Array.isArray(data?.policies) ? data.policies : []), [data])
  const rawRoutes = useMemo(() => (Array.isArray(data?.routes) ? data.routes : []), [data])
  const routes = useMemo(() => {
    const base = rawRoutes.filter((r) => !r.managed)
    if (data && !warnings.includes('Traefik is unavailable')) {
      for (const policy of policies) {
        if (!base.some((r) => r.router === policy.router)) base.push({ router: policy.router, rule: '', service: '', entrypoints: [], middlewares: [], priority: 0, status: 'missing', managed: false, protected: true, instances: 0, healthy_instances: 0 })
      }
    }
    return base.filter((r) => `${r.router} ${r.rule} ${r.service}`.toLowerCase().includes(query.toLowerCase()))
  }, [data, policies, query, rawRoutes, warnings])
  const canPublish = !!data?.writable && hasPerm('system:gateway:publish') && data.state?.status !== 'pending' && !failed
  const gatewayIslandTone: DynamicIslandTone = failed || data?.state?.error
    ? 'error'
    : !data
      ? 'loading'
      : data.state?.status === 'pending' || warnings.length > 0 || healthFailed
        ? 'warning'
        : 'live'
  const triggerRefresh = () => {
    setRefreshKey((k) => k + 1)
    void refresh()
  }
  const statusText = (status: string) => status === 'applied' ? t('已生效') : status === 'pending' ? t('等待网关确认') : status === 'failed' ? t('发布失败') : status === 'missing' ? t('基础路由已撤销') : status
  const statusBadge = (status: string) => <Badge status={status === 'applied' || status === 'enabled' ? 'success' : status === 'pending' ? 'processing' : 'error'} text={status === 'enabled' ? t('已启用') : statusText(status)} />

  const publishRollback = async () => {
    if (!rollback || reason.trim().length < 3) return
    setPublishing(true)
    try {
      await publishGateway({ expected_version: rollback.expected, rollback_version: rollback.revision, reason })
      message.success(t('回滚已提交，等待网关确认生效'))
      setRollback(null)
      void refresh()
    } catch { /* Request layer reports the failure. */ }
    finally { setPublishing(false) }
  }
  const diagnose = async (values: { url: string; method: string }) => {
    setDiagnosing(true)
    setDiagnostic(null)
    try { setDiagnostic(await diagnoseGateway(values.url, values.method)) }
    catch { /* Keep an empty result on failure rather than an old diagnosis. */ }
    finally { setDiagnosing(false) }
  }

  function renderEventAction(event: MonitorAlertEvent) {
    if (!replayMetric(event.metric)) return null
    return <Button type="link" size="small" aria-haspopup="dialog" onClick={() => setReplayEvent(event)}>{t('查看现场')} <ArrowRightOutlined aria-hidden="true" /></Button>
  }

  const routeColumns = [
    { title: t('路由 / 服务'), key: 'route', width: 220, render: (_: unknown, r: GatewayRoute) => <Space orientation="vertical" size={2}><Text strong>{r.router}</Text><Text type="secondary">{r.service}</Text><Space size={4}>{r.entrypoints.map((ep) => <Tag key={ep}>{ep}</Tag>)}{r.protected && <Tag icon={<LockOutlined />}>{t('受保护')}</Tag>}</Space></Space> },
    { title: t('运行状态'), key: 'state', width: 155, render: (_: unknown, r: GatewayRoute) => { const probe = health.find((h) => h.name === r.service.split('@')[0]); return <Space orientation="vertical" size={4}>{statusBadge(r.status)}<Text type="secondary">{t('网关后端')} {r.healthy_instances}/{r.instances}</Text>{probe && !healthFailed && <Badge status={probe.ok ? 'success' : 'error'} text={probe.ok ? t('探活正常') : t('探活异常')} />}</Space> } },
    { title: 'QPS', key: 'qps', width: 90, render: (_: unknown, r: GatewayRoute) => number(data?.metrics?.[r.service]?.qps) },
    { title: t('5xx 比例'), key: 'errors', width: 100, render: (_: unknown, r: GatewayRoute) => { const v = data?.metrics?.[r.service]?.error_rate; return number(v === undefined ? undefined : v * 100, '%') } },
    { title: 'P99 (ms)', key: 'p99', width: 110, render: (_: unknown, r: GatewayRoute) => number(data?.metrics?.[r.service]?.p99_ms) },
    { title: t('当前策略'), key: 'policy', width: 195, render: (_: unknown, r: GatewayRoute) => { const p = policies.find((item) => item.router === r.router); return !p?.enabled ? <Text type="secondary">{t('无附加策略')}</Text> : <Space wrap size={4}>{p.maintenance && <Tag>{t('维护模式')}</Tag>}{p.requests_per_second > 0 && <Tag>{p.requests_per_second} req/s</Tag>}{!!p.allow_cidrs?.length && <Tag>{t('白名单')} {p.allow_cidrs.length}</Tag>}{!!p.deny_cidrs?.length && <Tag>{t('黑名单')} {p.deny_cidrs.length}</Tag>}</Space> } },
    { title: t('操作'), key: 'actions', width: 90, render: (_: unknown, r: GatewayRoute) => <Button type="link" disabled={!canPublish || (r.protected && !policies.some((p) => p.router === r.router))} onClick={() => data && setEdit({ route: r, snapshot: data })}>{t('配置')}</Button> },
  ]

  return <div className="gateway-page">
    <div className="gateway-heading">
      <div className="gateway-heading-main">
        <DynamicIslandPill
          tone={gatewayIslandTone}
          active={loading}
          onClick={triggerRefresh}
          ariaLabel={t('刷新')}
          title={t('刷新')}
        />
        <div className="gateway-heading-copy">
          <div className="gateway-heading-title-row">
            <Title level={3}><ApiOutlined /> {t('网关管理')}</Title>
            {data?.state && (
              <span className="gateway-version-chip">
                v{data.state.applied_version} · {new Date(data.checked_at).toLocaleTimeString()}
              </span>
            )}
          </div>
          {activeTab !== 'overview' && <Text type="secondary">{t('统一查看流量与服务状态，按路由发布访问策略。')}</Text>}
        </div>
      </div>
      <Button icon={<ReloadOutlined />} loading={loading} onClick={triggerRefresh}>{t('刷新')}</Button>
    </div>
    {failed && <Alert type="error" showIcon title={t('读取网关状态失败，当前显示上次成功的数据。')} action={<Button onClick={() => void refresh()}>{t('重试')}</Button>} />}
    {warnings.map((warning) => <Alert key={warning} type="warning" showIcon title={t('部分监控数据暂不可用')} description={warning} />)}
    {healthFailed && <Alert type="warning" showIcon title={t('服务探活暂不可用')} />}
    {data?.state?.status === 'pending' && <Alert type="info" showIcon title={t('策略正在发布，等待网关确认；页面每 10 秒刷新。')} />}
    {data?.state?.error && <Alert type="error" showIcon title={t('最近一次发布未成功')} description={data.state.error} />}
    {activeTab !== 'overview' && <div className="gateway-summary">
      <div><Text type="secondary">{t('基础路由')}</Text><strong>{data ? rawRoutes.filter((r) => !r.managed).length : '—'}</strong></div>
      <div><Text type="secondary">{t('启用的策略')}</Text><strong>{data ? policies.filter((p) => p.enabled).length : '—'}</strong></div>
      <div><Text type="secondary">{t('生效版本')}</Text><strong>{data?.state ? `v${data.state.applied_version}` : '—'}</strong></div>
      <div><Text type="secondary">{t('最后采集')}</Text><strong className="gateway-timestamp">{data?.checked_at ? new Date(data.checked_at).toLocaleTimeString() : '—'}</strong></div>
    </div>}
    <Tabs className="page-tabs" activeKey={activeTab} destroyOnHidden onChange={(tab) => setSearchParams({ tab })} items={[
      { key: 'overview', label: t('监控总览'), children: <GatewayDashboard refreshKey={refreshKey} overview={data} overviewFailed={failed} health={health} healthFailed={healthFailed} renderEventAction={renderEventAction} /> },
      { key: 'alerts', label: t('网关告警'), children: <div className="gateway-page"><AlertsPanel /><AlertRulesPage key={`${initialView}-${ruleID ?? 'all'}`} client={gatewayAlertClient} ruleID={ruleID} initialView={initialView} renderEventAction={renderEventAction} /></div> },
      { key: 'routes', label: t('路由与微服务'), children: <Card className="list-main-card" variant="borderless">
        <div className="gateway-toolbar"><Input.Search allowClear value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t('搜索路由、服务或路径')} style={{ maxWidth: 380 }} /><Text type="secondary">{t('流量指标为近 5 分钟；无采样显示 —。')}</Text></div>
        <Table rowKey="router" dataSource={routes} columns={routeColumns} loading={loading && !data} scroll={{ x: 1040 }} pagination={{ pageSize: 10, showSizeChanger: true }} expandable={{ expandedRowRender: (r) => <Descriptions column={1} size="small" items={[{ key: 'rule', label: t('匹配规则'), children: <Text code className="gateway-rule">{r.rule}</Text> }, { key: 'middlewares', label: t('中间件链'), children: r.middlewares?.join(' → ') || '—' }, { key: 'priority', label: t('优先级'), children: r.priority }]} /> }} />
        <Text type="secondary">{t('登录、鉴权、系统管理与监管入口受保护。网关后端数不等同于业务健康副本数。')}</Text>
      </Card> },
      { key: 'topology', label: t('路由拓扑'), children: (
        <Suspense fallback={<div style={{ display: 'flex', justifyContent: 'center', padding: 64 }}><Spin /></div>}>
          <GatewayTopology
            overview={data}
            routes={routes}
            health={health}
            healthFailed={healthFailed}
            loading={loading && !data}
            canConfigure={canPublish}
            onConfigureRoute={(route) => data && setEdit({ route, snapshot: data })}
          />
        </Suspense>
      ) },
      { key: 'diagnose', label: t('路由诊断'), children: <Card className="list-main-card" variant="borderless">
        <Form layout="vertical" initialValues={{ method: 'GET' }} onFinish={(v) => void diagnose(v)}><div className="gateway-diagnostic-form"><Form.Item name="method" label={t('请求方法')}><Select options={['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS'].map((v) => ({ value: v }))} /></Form.Item><Form.Item name="url" label={t('请求地址')} rules={[{ required: true, type: 'url' }]}><Input placeholder="https://example.com/api/v1/files" /></Form.Item><Button type="primary" htmlType="submit" loading={diagnosing}>{t('分析路由')}</Button></div></Form>
        <Text type="secondary">{t('根据当前路由规则分析，不发送业务请求；未支持的匹配条件会明确标记。')}</Text>
        {diagnostic && <><Alert style={{ marginBlock: 16 }} showIcon type={diagnostic.ambiguous ? 'warning' : 'info'} title={diagnostic.ambiguous ? t('存在未支持条件或优先级冲突，请核对候选路由。') : diagnostic.matches.length ? t('已按优先级排列匹配路由') : t('未匹配到路由')} description={diagnostic.unsupported.join(', ')} /><Table rowKey="router" dataSource={diagnostic.matches} pagination={false} scroll={{ x: 600 }} columns={[{ title: t('路由'), dataIndex: 'router' }, { title: t('服务'), dataIndex: 'service' }, { title: t('优先级'), dataIndex: 'priority' }]} /></>}
      </Card> },
      { key: 'history', label: t('发布与回滚'), children: <Card className="list-main-card" variant="borderless">
        {historyFailed && <Alert type="error" showIcon title={t('读取发布历史失败')} />}
        <Table rowKey="id" dataSource={history} scroll={{ x: 740 }} pagination={{ pageSize: 10 }} columns={[
          { title: t('版本'), dataIndex: 'id', render: (id: number) => `v${id}` },
          { title: t('状态'), dataIndex: 'status', render: statusBadge },
          { title: t('变更原因'), dataIndex: 'reason' },
          { title: t('操作人'), dataIndex: 'actor_id', render: (id: number) => (id ? displayUserName(userMap, id) : t('系统')) },
          { title: t('发布时间'), dataIndex: 'created_at', render: (v: string) => new Date(v).toLocaleString() },
          { title: t('操作'), key: 'rollback', render: (_: unknown, rev: GatewayRevision) => <Button type="link" disabled={!canPublish || rev.status !== 'applied' || rev.id === data?.state?.applied_version} onClick={() => { if (data?.state) { setRollback({ revision: rev.id, expected: data.state.desired_version }); setReason('') } }}>{t('回滚到此版本')}</Button> },
        ]} />
        <Button disabled={history.length < 50 || loading} onClick={() => { void getGatewayHistory(history.at(-1)?.id).then((result) => setHistory((items) => [...items, ...result.list])).catch(() => setHistoryFailed(true)) }}>{t('加载更早记录')}</Button>
      </Card> },
    ]} />
    {replayEvent && <AlertReplay key={replayEvent.id} event={replayEvent} onClose={() => setReplayEvent(null)} />}
    <PolicyModal edit={edit} onClose={() => setEdit(null)} onPublished={() => void refresh()} />
    <Modal open={!!rollback} title={t('回滚网关策略')} onCancel={() => setRollback(null)} onOk={() => void publishRollback()} confirmLoading={publishing} okButtonProps={{ disabled: reason.trim().length < 3 }} okText={t('提交回滚')}>
      <Alert type="warning" showIcon title={t('回滚会创建新版本，并恢复所选版本的全部路由策略。')} style={{ marginBottom: 16 }} />
      <Text>{t('目标版本')} v{rollback?.revision}</Text>
      <Input.TextArea aria-label={t('变更原因')} value={reason} onChange={(e) => setReason(e.target.value)} placeholder={t('填写至少 3 个字符的变更原因')} rows={3} maxLength={500} style={{ marginTop: 12 }} />
    </Modal>
  </div>
}
