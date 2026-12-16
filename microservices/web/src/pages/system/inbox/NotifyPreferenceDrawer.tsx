import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Alert, Button, Checkbox, Drawer, Form, Input, Space, Switch, Typography } from 'antd'
import { BellOutlined } from '@ant-design/icons'
import { getMyNotifyPreference, saveMyNotifyPreference, type NotifyUserPreference } from '@/api/notify'
import { message } from '@/utils/feedback'

const { Text } = Typography

const TYPE_OPTIONS = [
  { label: '工单通知', value: 'ticket' },
  { label: '智能客服 IM', value: 'im' },
  { label: '审批流转', value: 'bpm' },
  { label: '普通公告', value: 'notice' },
  { label: '系统消息', value: 'system' },
]

const EXTERNAL_CHANNEL_OPTIONS = [
  { label: '邮件 (Email)', value: 'email' },
  { label: '短信 (SMS)', value: 'sms' },
  { label: '语音外呼 (Voice)', value: 'voice' },
]

interface Props {
  open: boolean
  onClose: () => void
}

export default function NotifyPreferenceDrawer({ open, onClose }: Props) {
  const { t } = useTranslation()
  const [prevOpen, setPrevOpen] = useState(open)
  const [loading, setLoading] = useState(open)
  const [saving, setSaving] = useState(false)
  const [form] = Form.useForm<Omit<NotifyUserPreference, 'user_id'>>()
  const dndEnabled = Form.useWatch('dnd_enabled', form)

  if (open !== prevOpen) {
    setPrevOpen(open)
    if (open) setLoading(true)
  }

  useEffect(() => {
    if (!open) return
    let alive = true
    getMyNotifyPreference()
      .then((pref) => {
        if (alive) {
          form.setFieldsValue({
            muted_types: pref.muted_types ?? [],
            disabled_channels: pref.disabled_channels ?? [],
            dnd_enabled: Boolean(pref.dnd_enabled),
            dnd_start: pref.dnd_start || '22:00',
            dnd_end: pref.dnd_end || '08:00',
            dnd_timezone: pref.dnd_timezone || 'Asia/Shanghai',
          })
        }
      })
      .catch(() => {
        if (alive) message.error(t('加载通知偏好失败'))
      })
      .finally(() => {
        if (alive) setLoading(false)
      })
    return () => {
      alive = false
    }
  }, [open, form, t])

  const handleSave = async () => {
    const vals = await form.validateFields().catch(() => null)
    if (!vals) return
    setSaving(true)
    try {
      await saveMyNotifyPreference({
        muted_types: vals.muted_types ?? [],
        disabled_channels: vals.disabled_channels ?? [],
        dnd_enabled: Boolean(vals.dnd_enabled),
        dnd_start: vals.dnd_start || '22:00',
        dnd_end: vals.dnd_end || '08:00',
        dnd_timezone: vals.dnd_timezone || 'Asia/Shanghai',
      })
      message.success(t('通知偏好与免打扰设置已保存'))
      onClose()
    } catch {
      message.error(t('保存通知偏好失败'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Drawer
      title={<Space><BellOutlined /><span>{t('通知偏好与免打扰')}</span></Space>}
      open={open}
      onClose={onClose}
      width={480}
      loading={loading}
      destroyOnHidden
      extra={
        <Button type="primary" loading={saving} onClick={() => void handleSave()}>
          {t('保存偏好')}
        </Button>
      }
    >
      <Space orientation="vertical" size={16} style={{ width: '100%' }}>
        <Alert
          type="info"
          showIcon
          title={t('站内信始终留档')}
          description={t('关闭渠道或开启夜间免打扰仅静默外部打扰渠道（邮件/短信/语音），紧急运维告警（ops_alert）不受免打扰限制。')}
        />

        <Form form={form} layout="vertical">
          <Form.Item name="disabled_channels" label={t('关闭以下外发渠道')}>
            <Checkbox.Group
              options={EXTERNAL_CHANNEL_OPTIONS.map((o) => ({ value: o.value, label: t(o.label) }))}
            />
          </Form.Item>

          <Form.Item name="muted_types" label={t('静默以下消息分类的外发推送')}>
            <Checkbox.Group
              options={TYPE_OPTIONS.map((o) => ({ value: o.value, label: t(o.label) }))}
            />
          </Form.Item>

          <Form.Item name="dnd_enabled" label={t('开启夜间免打扰时段')} valuePropName="checked">
            <Switch />
          </Form.Item>

          {dndEnabled && (
            <Space orientation="vertical" size={12} style={{ width: '100%' }}>
              <Space style={{ width: '100%' }}>
                <Form.Item
                  name="dnd_start"
                  label={t('免打扰开始 (HH:mm)')}
                  rules={[{ pattern: /^\d{2}:\d{2}$/, message: t('格式如 22:00') }]}
                >
                  <Input placeholder="22:00" style={{ width: 140 }} />
                </Form.Item>
                <Form.Item
                  name="dnd_end"
                  label={t('免打扰结束 (HH:mm)')}
                  rules={[{ pattern: /^\d{2}:\d{2}$/, message: t('格式如 08:00') }]}
                >
                  <Input placeholder="08:00" style={{ width: 140 }} />
                </Form.Item>
              </Space>
              <Form.Item name="dnd_timezone" label={t('时区')}>
                <Input placeholder="Asia/Shanghai" />
              </Form.Item>
              <Text type="secondary" style={{ fontSize: 12 }}>
                {t('支持跨天时段（如 22:00 至次日 08:00），期间外发自动记为 skipped 留痕。')}
              </Text>
            </Space>
          )}
        </Form>
      </Space>
    </Drawer>
  )
}
