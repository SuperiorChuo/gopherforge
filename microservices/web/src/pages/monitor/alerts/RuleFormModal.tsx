import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Alert,
  Button,
  DatePicker,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
} from 'antd'
import dayjs from 'dayjs'
import {
  ALERT_CHANNELS,
  type AlertClient,
  type AlertTarget,
  type AlertMetricDefinition,
  type AlertRulePayload,
  type MonitorAlertRule,
} from '@/api/monitor'
import GlassSegmented from '@/components/common/GlassSegmented'
import { FluidToggle } from '@/components/dinggao'
import { message } from '@/utils/feedback'
import {
  metricUnitLabel,
  gatewayMetricDefaults,
  OPERATOR_LABELS,
  SEVERITY_META,
  type AlertRuleFormValues,
} from './helpers'

interface RuleFormModalProps {
  client: AlertClient
  targets: AlertTarget[]
  targetsFailed: boolean
  onReloadTargets: () => void
  open: boolean
  editingRule: MonitorAlertRule | null
  metrics: AlertMetricDefinition[]
  metricMap: Map<string, AlertMetricDefinition>
  onCancel: () => void
  onSaved: () => Promise<void> | void
}

export default function RuleFormModal({
  client,
  targets,
  targetsFailed,
  onReloadTargets,
  open,
  editingRule,
  metrics,
  metricMap,
  onCancel,
  onSaved,
}: RuleFormModalProps) {
  const { t } = useTranslation()
  const [form] = Form.useForm<AlertRuleFormValues>()
  const [submitting, setSubmitting] = useState(false)
  const defaultMetricRef = useRef<string | undefined>(metrics[0]?.key)
  const selectedMetricKey = Form.useWatch('metric', form)
  const selectedMetric = selectedMetricKey ? metricMap.get(selectedMetricKey) : undefined

  useEffect(() => {
    defaultMetricRef.current = metrics[0]?.key
  }, [metrics])

  useEffect(() => {
    if (!open) return
    form.resetFields()
    if (editingRule) {
      form.setFieldsValue({
        name: editingRule.name,
        metric: editingRule.metric,
        target: editingRule.target ?? '',
        min_requests: editingRule.min_requests ?? 0,
        operator: editingRule.operator,
        threshold: editingRule.threshold,
        duration_seconds: editingRule.duration_seconds,
        severity: editingRule.severity,
        enabled: editingRule.enabled,
        notify_on_resolve: editingRule.notify_on_resolve,
        notify_channels: editingRule.notify_channels ?? [],
        silence_until: editingRule.silence_until ? dayjs(editingRule.silence_until) : null,
      })
      return
    }
    form.setFieldsValue({
      name: '',
      metric: defaultMetricRef.current,
      operator: 'gt',
      ...gatewayMetricDefaults(defaultMetricRef.current ?? ''),
      target: '',
      severity: 'warning',
      enabled: true,
      notify_on_resolve: true,
      notify_channels: [],
      silence_until: null,
    })
  }, [editingRule, form, open])

  const submitRule = async () => {
    const values = await form.validateFields().catch(() => null)
    if (!values) return
    const payload: AlertRulePayload = {
      ...values,
      target: selectedMetric?.requires_target ? values.target : '',
      min_requests: selectedMetric?.requires_samples ? values.min_requests : 0,
      silence_until: values.silence_until ? values.silence_until.toISOString() : null,
    }
    setSubmitting(true)
    try {
      if (editingRule) {
        await client.updateRule(editingRule.id, payload)
        message.success(t('告警规则已更新'))
      } else {
        await client.createRule(payload)
        message.success(t('告警规则已创建'))
      }
      await onSaved()
    } catch {
      message.error(editingRule ? t('更新告警规则失败') : t('创建告警规则失败'))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Modal
      title={editingRule ? t('编辑告警规则') : t('新增告警规则')}
      open={open}
      onOk={submitRule}
      onCancel={onCancel}
      confirmLoading={submitting}
      destroyOnHidden
      width={620}
    >
      <Form form={form} layout="vertical" className="alert-rule-form">
        <Form.Item name="name" label={t('规则名称')} rules={[{ required: true, message: t('请输入规则名称') }, { max: 100 }]}>
          <Input maxLength={100} />
        </Form.Item>
        <div className="alert-form-grid">
          <Form.Item name="metric" label={t('指标')} rules={[{ required: true, message: t('请选择指标') }]}>
            <Select
              showSearch
              optionFilterProp="label"
              options={metrics.map((metric) => ({ value: metric.key, label: metric.title }))}
              onChange={(value) => {
                const metric = metricMap.get(value)
                if (value.startsWith('gateway.')) form.setFieldsValue({ ...gatewayMetricDefaults(value), operator: 'gt' })
                const operator = form.getFieldValue('operator')
                if (metric && !metric.operators.includes(operator)) form.setFieldValue('operator', metric.operators[0])
              }}
            />
          </Form.Item>
          <Form.Item name="operator" label={t('判断条件')} rules={[{ required: true, message: t('请选择判断条件') }]}>
            <Select
              options={(selectedMetric?.operators ?? ['gt', 'gte', 'lt', 'lte']).map((operator) => ({
                value: operator,
                label: t(OPERATOR_LABELS[operator]),
              }))}
            />
          </Form.Item>
          <Form.Item name="threshold" label={t('阈值')} rules={[{ required: true, message: t('请输入阈值') }]}>
            <InputNumber
              style={{ width: '100%' }}
              min={0}
              max={selectedMetric?.unit === 'percent' ? 100 : undefined}
              precision={selectedMetric?.unit === 'count' || selectedMetric?.unit === 'bytes' ? 0 : 2}
              addonAfter={metricUnitLabel(selectedMetric?.unit, t)}
            />
          </Form.Item>
          <Form.Item name="duration_seconds" label={t('持续时间')} rules={[{ required: true, message: t('请输入持续时间') }]}>
            <InputNumber style={{ width: '100%' }} min={0} max={604800} precision={0} addonAfter={t('秒')} />
          </Form.Item>
        </div>
        {selectedMetric?.requires_target && <>
          {targetsFailed && <Alert type="warning" showIcon title={t('服务目标加载失败，已有目标仍可保留')} action={<Button size="small" onClick={onReloadTargets}>{t('重试')}</Button>} />}
          <Form.Item name="target" label={t('服务目标')} rules={[{ required: true, message: t('请选择服务目标') }]} extra={t('使用完整网关服务名，离线判断依据网关后端状态')}>
            <Select showSearch optionFilterProp="label" options={editingRule?.target && !targets.some((item) => item.value === editingRule.target) ? [...targets, { value: editingRule.target, label: editingRule.target }] : targets} />
          </Form.Item>
        </>}
        {selectedMetric?.requires_samples && <Form.Item name="min_requests" label={t('最小请求样本数')} rules={[{ required: true }]} extra={t('近五分钟请求不足时标记样本不足，不触发恢复通知')}>
          <InputNumber min={1} max={1000000} precision={0} style={{ width: '100%' }} />
        </Form.Item>}
        {selectedMetricKey?.startsWith('gateway.') && <Alert type="info" showIcon title={t('启用前请确认通知渠道配置，投递失败会展示原因并自动重试')} />}
        <Form.Item name="severity" label={t('告警级别')} rules={[{ required: true }]}>
          <GlassSegmented
            size="sm"
            block
            aria-label={t('告警级别')}
            options={Object.entries(SEVERITY_META).map(([value, meta]) => ({ value, label: t(meta.label) }))}
          />
        </Form.Item>
        <div className="alert-switch-row">
          <Form.Item name="enabled" label={t('启用规则')} valuePropName="checked">
            <FluidToggle size="md" ariaLabel={t('启用规则')} />
          </Form.Item>
          <Form.Item name="notify_on_resolve" label={t('恢复时通知')} valuePropName="checked">
            <FluidToggle size="md" ariaLabel={t('恢复时通知')} />
          </Form.Item>
        </div>
        <div className="alert-form-grid">
          <Form.Item name="notify_channels" label={t('通知渠道')} extra={t('不选则使用所有已配置渠道')}>
            <Select
              mode="multiple"
              allowClear
              placeholder={t('全部已配置渠道')}
              options={ALERT_CHANNELS}
            />
          </Form.Item>
          <Form.Item name="silence_until" label={t('静默至')} extra={t('维护窗口内不评估、不通知')}>
            <DatePicker showTime style={{ width: '100%' }} placeholder={t('不静默')} />
          </Form.Item>
        </div>
      </Form>
    </Modal>
  )
}
