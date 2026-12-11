import { useEffect, useRef, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Card, Input, Space, Tag, Form, Modal, Tooltip } from 'antd'
import {
  PhoneOutlined, PhoneFilled, CloseCircleOutlined, UserOutlined, LoginOutlined,
  LogoutOutlined, AudioMutedOutlined, AudioOutlined, PauseCircleOutlined, PlayCircleOutlined,
  SwapOutlined, DashboardOutlined, ThunderboltOutlined,
} from '@ant-design/icons'
import {
  GlassActionButton,
  GlassButton,
  GlassButtonGroup,
  GlassButtonGroupItem,
  GlassButtonGroupSeparator,
} from '@/components/liquid-glass'
import GlassSegmented from '@/components/common/GlassSegmented'
import { message } from '@/utils/feedback'
import { useWebPhone, webPhoneStore } from '@/components/cc/webPhoneStore'

// 网页坐席条：底层会话托管在全局 webPhoneStore（跨页面切路由不断线），
// 自动读取 /api/v1/cc/webphone/config 下发的绑定分机与 STUN/TURN 配置。

const DTMF_KEYS = ['1', '2', '3', '4', '5', '6', '7', '8', '9', '*', '0', '#']

export default function WebPhone({ embedded = false }: { embedded?: boolean }) {
  const { t } = useTranslation()
  const phone = useWebPhone()
  const { state, ext, peer, muted, held, dtmfSent, consultActive, consultPeer, config } = phone

  const [form] = Form.useForm<{ ext: string; password: string }>()
  const submitWrapRef = useRef<HTMLDivElement>(null)
  const clickedSubmitRef = useRef(false)

  const [dtmfOpen, setDtmfOpen] = useState(false)
  const [xferOpen, setXferOpen] = useState(false)
  const [xferTo, setXferTo] = useState('')
  const [xferMode, setXferMode] = useState<'blind' | 'attended'>('blind')

  // 自动加载当前坐席绑定的分机凭据与 ICE/WSS 配置；账号切换后 configLoaded 重置会自动重载并清空旧表单值
  useEffect(() => {
    let active = true
    if (!phone.configLoaded) {
      form.resetFields()
      void webPhoneStore.loadConfig().then((cfg) => {
        if (!active) return
        if (cfg?.extension) {
          form.setFieldsValue({
            ext: cfg.extension,
            password: cfg.sip_password || '',
          })
        }
      })
    } else if (config?.extension) {
      form.setFieldsValue({
        ext: config.extension,
        password: config.sip_password || '',
      })
    }
    return () => {
      active = false
    }
  }, [form, phone.configLoaded, config])

  const handleRegisterAction = async () => {
    clickedSubmitRef.current = true
    window.setTimeout(() => {
      clickedSubmitRef.current = false
    }, 0)
    const values = await form.validateFields()
    await webPhoneStore.register(values)
  }

  const handleQuickAutoRegister = async () => {
    const cfg = config || (await webPhoneStore.loadConfig(true))
    if (!cfg?.extension || !cfg?.sip_password) {
      message.warning(t('当前账号尚未绑定分机或未拉取到 SIP 密码，请先在「分机绑定」配置或手动输入'))
      return
    }
    form.setFieldsValue({ ext: cfg.extension, password: cfg.sip_password })
    await webPhoneStore.register({ ext: cfg.extension, password: cfg.sip_password })
  }

  const handleFormSubmitCapture = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    event.stopPropagation()
    if (clickedSubmitRef.current) {
      clickedSubmitRef.current = false
      return
    }
    submitWrapRef.current?.querySelector<HTMLButtonElement>('button[type="submit"]')?.click()
  }

  const submitTransfer = async () => {
    const to = xferTo.trim()
    if (!/^[0-9*#+]{2,32}$/.test(to)) {
      message.error(t('请填写合法的目标号码'))
      return
    }
    setXferOpen(false)
    if (xferMode === 'blind') {
      await webPhoneStore.doBlindTransfer(to)
    } else {
      await webPhoneStore.startConsult(to)
    }
    setXferTo('')
  }

  const stateTag = () => {
    switch (state) {
      case 'unregistered': return <Tag variant="filled">{t('离线')}</Tag>
      case 'registering': return <Tag color="processing" variant="filled">{t('注册中…')}</Tag>
      case 'idle': return <Tag color="success" variant="filled">{t('在线')} · {ext}</Tag>
      case 'ringing': return <Tag color="warning" variant="filled" className="webphone-tag-ringing">{t('来电')} · {peer}</Tag>
      case 'calling': return <Tag color="processing" variant="filled">{t('呼叫 {{peer}}…', { peer })}</Tag>
      case 'incall': return <Tag color={held ? 'warning' : 'success'} variant="filled" className="webphone-tag-incall">{held ? t('保持中') : t('通话中')} · {peer}</Tag>
    }
  }

  const content = (
    <>
      <Space size={16} wrap style={{ width: '100%' }}>
        <Space size={8}>
          <PhoneFilled style={{ color: state === 'unregistered' ? undefined : 'var(--c-success)' }} />
          <b>{t('网页坐席')}</b>
          {stateTag()}
        </Space>

        {(state === 'unregistered' || state === 'registering') && (
          <Form
            form={form}
            layout="inline"
            className="list-filter-form"
            style={{ flex: '1 1 auto', minWidth: 0 }}
            onSubmitCapture={handleFormSubmitCapture}
          >
            {config?.extension && config?.sip_password ? (
              <Form.Item>
                <Tooltip title={t('使用当前账号绑定的分机 {{ext}} 一键免密上线（支持跨页不断线）', { ext: config.extension })}>
                  <Button
                    type="primary"
                    icon={<ThunderboltOutlined />}
                    loading={state === 'registering'}
                    onClick={() => void handleQuickAutoRegister()}
                  >
                    {t('一键上线 ({{ext}})', { ext: config.extension })}
                  </Button>
                </Tooltip>
              </Form.Item>
            ) : null}
            <Form.Item
              name="ext"
              rules={[{ required: true, message: t('分机') }, { pattern: /^\d{2,16}$/, message: t('数字') }]}
            >
              <Input
                placeholder={t('分机号（如 1000）')}
                prefix={<UserOutlined />}
                style={{ width: 176, minWidth: 140 }}
                disabled={state === 'registering'}
              />
            </Form.Item>
            <Form.Item name="password" rules={[{ required: true, message: t('密码') }]}>
              <Input.Password
                placeholder={t('SIP 密码')}
                style={{ width: 146, minWidth: 124 }}
                disabled={state === 'registering'}
              />
            </Form.Item>
            <Form.Item>
              <div ref={submitWrapRef} style={{ display: 'inline-flex' }}>
                <GlassActionButton
                  type="submit"
                  size="sm"
                  material="tinted"
                  className="bg-blue-600 text-white dark:bg-indigo-600"
                  icon={<LoginOutlined />}
                  pendingLabel={t('注册中')}
                  successLabel={t('在线')}
                  onAction={handleRegisterAction}
                >
                  {t('上线')}
                </GlassActionButton>
              </div>
            </Form.Item>
          </Form>
        )}

        {state === 'idle' && (
          <Form
            layout="inline"
            className="list-filter-form"
            style={{ flex: '1 1 auto', minWidth: 0 }}
          >
            <Form.Item style={{ flex: '1 1 280px', maxWidth: 340, minWidth: 0 }}>
              <Input.Search
                placeholder={t('拨号（分机/队列/IVR/9+外线）')}
                enterButton={<><PhoneOutlined /> {t('呼叫')}</>}
                style={{ width: '100%' }}
                onSearch={(v) => v.trim() && void webPhoneStore.dial(v.trim())}
                allowClear
              />
            </Form.Item>
            <Form.Item>
              <Button icon={<LogoutOutlined />} onClick={() => void webPhoneStore.unregister()}>{t('下线')}</Button>
            </Form.Item>
          </Form>
        )}

        {state === 'ringing' && (
          <Space size={8} wrap>
            <GlassButton
              size="sm"
              material="tinted"
              className="bg-emerald-600 text-white dark:bg-emerald-500"
              icon={<PhoneOutlined />}
              iconPosition="start"
              onClick={() => void webPhoneStore.answer()}
            >
              {t('接听')}
            </GlassButton>
            <GlassButton
              size="sm"
              material="tinted"
              className="bg-red-600 text-white dark:bg-rose-600"
              icon={<CloseCircleOutlined />}
              iconPosition="start"
              onClick={() => void webPhoneStore.hangup()}
            >
              {t('拒接')}
            </GlassButton>
          </Space>
        )}

        {(state === 'calling' || state === 'incall') && (
          <Space size={10} wrap align="center">
            {state === 'incall' && (
              <GlassButtonGroup
                size="sm"
                material="tinted"
                aria-label={t('网页坐席')}
                className="bg-white/85 text-slate-800 border border-slate-900/10 dark:bg-[#242942]/88 dark:text-slate-100 dark:border-slate-400/22"
              >
                <GlassButtonGroupItem
                  reveal={muted ? t('取消静音') : t('静音')}
                  title={muted ? t('取消静音') : t('静音')}
                  aria-pressed={muted}
                  className={muted ? 'text-red-600 dark:text-rose-400' : ''}
                  onClick={() => webPhoneStore.toggleMute()}
                >
                  {muted ? <AudioMutedOutlined /> : <AudioOutlined />}
                </GlassButtonGroupItem>
                <GlassButtonGroupItem
                  reveal={held ? t('恢复') : t('保持')}
                  title={held ? t('恢复') : t('保持')}
                  aria-pressed={held}
                  className={held ? 'text-blue-600 dark:text-sky-400' : ''}
                  onClick={() => void webPhoneStore.toggleHold()}
                >
                  {held ? <PlayCircleOutlined /> : <PauseCircleOutlined />}
                </GlassButtonGroupItem>
                <GlassButtonGroupSeparator />
                <GlassButtonGroupItem
                  reveal={t('按键')}
                  title={t('DTMF 拨号盘')}
                  aria-pressed={dtmfOpen}
                  className={dtmfOpen ? 'text-blue-600 dark:text-sky-400' : ''}
                  onClick={() => setDtmfOpen((v) => !v)}
                >
                  <DashboardOutlined />
                </GlassButtonGroupItem>
                <GlassButtonGroupItem
                  reveal={t('转移')}
                  title={t('盲转 / 协商转')}
                  onClick={() => setXferOpen(true)}
                >
                  <SwapOutlined />
                </GlassButtonGroupItem>
              </GlassButtonGroup>
            )}
            <GlassButton
              size="sm"
              material="tinted"
              className="bg-red-600 text-white dark:bg-rose-600"
              icon={<CloseCircleOutlined />}
              iconPosition="start"
              onClick={() => void webPhoneStore.hangup()}
            >
              {t('挂断')}
            </GlassButton>
          </Space>
        )}
      </Space>

      {consultPeer && (
        <Space style={{ marginTop: 10 }} wrap>
          <Tag color={consultActive ? 'success' : 'processing'} variant="filled">
            {consultActive ? t('正在与 {{p}} 通话（协商转）', { p: consultPeer }) : t('正在呼叫咨询 {{p}}…', { p: consultPeer })}
          </Tag>
          {consultActive && (
            <Button size="small" type="primary" onClick={() => void webPhoneStore.completeAttended()}>
              {t('完成转接')}
            </Button>
          )}
          <Button size="small" danger onClick={() => void webPhoneStore.cancelConsult()}>
            {t('取消咨询')}
          </Button>
        </Space>
      )}

      {dtmfOpen && state === 'incall' && (
        <div style={{ marginTop: 12, paddingTop: 10, borderTop: '1px solid var(--c-border-subtle)' }}>
          <Space wrap size={6}>
            {DTMF_KEYS.map((k) => (
              <Button key={k} size="small" style={{ width: 38 }} onClick={() => webPhoneStore.sendDtmf(k)}>
                {k}
              </Button>
            ))}
            {dtmfSent && <Tag className="cell-mono" variant="filled">{t('已拨：{{s}}', { s: dtmfSent })}</Tag>}
          </Space>
        </div>
      )}

      <Modal
        title={t('通话转移')}
        open={xferOpen}
        onCancel={() => setXferOpen(false)}
        onOk={() => void submitTransfer()}
        okText={xferMode === 'blind' ? t('盲转') : t('发起咨询')}
        destroyOnHidden
      >
        <Space direction="vertical" style={{ width: '100%' }} size={12}>
          <GlassSegmented
            value={xferMode}
            onChange={(v) => setXferMode(v as 'blind' | 'attended')}
            options={[
              { value: 'blind', label: t('盲转（直接转走）') },
              { value: 'attended', label: t('协商转（先咨询再转）') },
            ]}
          />
          <Input
            placeholder={t('目标分机或号码（如 1001）')}
            value={xferTo}
            onChange={(e) => setXferTo(e.target.value)}
            onPressEnter={() => void submitTransfer()}
          />
        </Space>
      </Modal>
    </>
  )

  if (embedded) return content
  return (
    <Card className="list-main-card" variant="borderless" style={{ marginBottom: 16 }}>
      {content}
    </Card>
  )
}
