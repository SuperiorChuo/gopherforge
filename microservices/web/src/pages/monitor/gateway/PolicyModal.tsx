import { useEffect, useState } from 'react'
import { Alert, Form, Input, InputNumber, Modal } from 'antd'
import { useTranslation } from 'react-i18next'
import { publishGateway, type GatewayOverview, type GatewayPolicy, type GatewayRoute } from '@/api/monitor/gateway'
import FluidToggle from '@/components/dinggao/FluidToggle'
import { message } from '@/utils/feedback'

interface Values { enabled: boolean; requests_per_second: number; burst: number; allow: string; deny: string; maintenance: boolean; reason: string }
export interface PolicyEdit { route: GatewayRoute; snapshot: GatewayOverview }
const splitCIDRs = (value = '') => [...new Set(value.split(/[\s,，]+/).map((v) => v.trim()).filter(Boolean))]

export default function PolicyModal({ edit, onClose, onPublished }: { edit: PolicyEdit | null; onClose: () => void; onPublished: () => void }) {
  const { t } = useTranslation()
  const [form] = Form.useForm<Values>()
  const [saving, setSaving] = useState(false)
  const rate = Form.useWatch('requests_per_second', form)
  useEffect(() => {
    if (!edit) return
    const p = edit.snapshot.policies.find((item) => item.router === edit.route.router)
    form.setFieldsValue({ enabled: edit.route.protected ? false : p?.enabled ?? true, requests_per_second: p?.requests_per_second ?? 0, burst: p?.burst ?? 0, allow: p?.allow_cidrs?.join('\n') ?? '', deny: p?.deny_cidrs?.join('\n') ?? '', maintenance: p?.maintenance ?? false, reason: '' })
  }, [edit, form])
  const save = async () => {
    if (!edit) return
    let values: Values
    try { values = await form.validateFields() } catch { return }
    const policy: GatewayPolicy = { router: edit.route.router, enabled: values.enabled, requests_per_second: values.requests_per_second, burst: values.requests_per_second > 0 ? values.burst : 0, allow_cidrs: splitCIDRs(values.allow), deny_cidrs: splitCIDRs(values.deny), maintenance: values.maintenance }
    const policies = edit.snapshot.policies.filter((p) => p.router !== policy.router)
    if (policy.enabled) policies.push(policy)
    setSaving(true)
    try {
      await publishGateway({ expected_version: edit.snapshot.state.desired_version, policies, reason: values.reason })
      message.success(t('策略已提交，等待网关确认生效'))
      onPublished()
      onClose()
    } catch { /* The request layer displays errors; preserve the user's form for retry. */ }
    finally { setSaving(false) }
  }
  return <Modal open={!!edit} title={t('配置网关策略')} onCancel={onClose} onOk={() => void save()} confirmLoading={saving} okText={t('发布策略')} width={620} destroyOnHidden>
    <Alert type="info" showIcon title={t('策略覆盖此路由的 HTTP 与 HTTPS 入口，原有鉴权继续生效。')} style={{ marginBottom: 16 }} />
    {edit?.route.protected && <Alert type="warning" showIcon title={t('基础路由已撤销或受保护，仅可移除附加策略。')} style={{ marginBottom: 16 }} />}
    <Form form={form} layout="vertical">
      <Form.Item label={t('目标路由')}><Input value={edit?.route.router} readOnly /></Form.Item>
      <Form.Item name="enabled" label={t('启用策略')} valuePropName="checked"><FluidToggle size="md" disabled={edit?.route.protected} ariaLabel={t('启用策略')} /></Form.Item>
      <div className="gateway-form-pair">
        <Form.Item name="requests_per_second" label={t('每个 IP 每秒请求数')} extra={t('填 0 关闭此项；入口全局限流仍然有效。')} rules={[{ required: true }]}><InputNumber min={0} max={100000} precision={0} style={{ width: '100%' }} /></Form.Item>
        <Form.Item name="burst" label={t('突发容量')} rules={[{ validator: (_, value: number) => rate > 0 && (!value || value < 1) ? Promise.reject(new Error(t('启用限流时突发容量至少为 1'))) : Promise.resolve() }]}><InputNumber min={0} max={100000} precision={0} disabled={!rate} style={{ width: '100%' }} /></Form.Item>
      </div>
      <Form.Item name="allow" label={t('IP 白名单')} extra={t('每行一个 IP 或 CIDR；留空允许所有来源。')}><Input.TextArea rows={3} placeholder="192.0.2.10&#10;2001:db8::/32" /></Form.Item>
      <Form.Item name="deny" label={t('IP 黑名单')} extra={t('黑名单优先于白名单，支持 IPv4 与 IPv6。')}><Input.TextArea rows={3} /></Form.Item>
      <Form.Item name="maintenance" label={t('维护模式')} valuePropName="checked" extra={t('开启后，此路由通过原有鉴权的请求返回 503。')}><FluidToggle size="md" ariaLabel={t('维护模式')} /></Form.Item>
      <Form.Item name="reason" label={t('变更原因')} rules={[{ required: true, min: 3, max: 500, whitespace: true }]}><Input.TextArea rows={2} maxLength={500} showCount /></Form.Item>
    </Form>
  </Modal>
}
