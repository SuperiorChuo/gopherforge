import { useLocation, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Button, Space, Tag } from 'antd'
import {
  AudioMutedOutlined,
  AudioOutlined,
  CloseCircleOutlined,
  LogoutOutlined,
  PauseCircleOutlined,
  PhoneFilled,
  PhoneOutlined,
  PlayCircleOutlined,
} from '@ant-design/icons'
import { useWebPhone, webPhoneStore } from './webPhoneStore'

/**
 * 全局持久 WebPhone 浮动条：
 * 当坐席在任意页面切换（工单、IM、客户、仪表盘等）时保持 SIP 注册与通话不中断，
 * 仅在已上线/振铃/通话中且当前不在 `/cc/console` 时浮现。
 */
export default function GlobalWebPhoneBar() {
  const { t } = useTranslation()
  const location = useLocation()
  const navigate = useNavigate()
  const phone = useWebPhone()

  if (phone.state === 'unregistered' || location.pathname === '/cc/console') {
    return null
  }

  return (
    <div
      style={{
        position: 'fixed',
        right: 20,
        bottom: 20,
        zIndex: 1050,
        display: 'flex',
        alignItems: 'center',
        gap: 10,
        padding: '8px 14px',
        borderRadius: 999,
        background: 'var(--c-surface-elevated, rgba(24, 28, 42, 0.92))',
        backdropFilter: 'blur(16px)',
        boxShadow: '0 10px 30px rgba(0, 0, 0, 0.24)',
        border: '1px solid var(--c-border-subtle, rgba(148, 163, 184, 0.28))',
      }}
    >
      <PhoneFilled style={{ color: 'var(--c-success)' }} />
      <Tag color={phone.state === 'ringing' ? 'warning' : phone.state === 'incall' ? 'success' : 'processing'} variant="filled" style={{ margin: 0 }}>
        {phone.state === 'idle' && `${t('软电话在线')} · ${phone.ext}`}
        {phone.state === 'registering' && t('注册中…')}
        {phone.state === 'ringing' && `${t('来电')} · ${phone.peer}`}
        {phone.state === 'calling' && `${t('呼叫中')} · ${phone.peer}`}
        {phone.state === 'incall' && `${phone.held ? t('保持中') : t('通话中')} · ${phone.peer}`}
      </Tag>

      <Space size={6}>
        {phone.state === 'ringing' && (
          <>
            <Button size="small" type="primary" icon={<PhoneOutlined />} onClick={() => void webPhoneStore.answer()}>
              {t('接听')}
            </Button>
            <Button size="small" danger icon={<CloseCircleOutlined />} onClick={() => void webPhoneStore.hangup()}>
              {t('拒接')}
            </Button>
          </>
        )}

        {phone.state === 'incall' && (
          <>
            <Button
              size="small"
              icon={phone.muted ? <AudioMutedOutlined /> : <AudioOutlined />}
              danger={phone.muted}
              onClick={() => webPhoneStore.toggleMute()}
              title={phone.muted ? t('取消静音') : t('静音')}
            />
            <Button
              size="small"
              icon={phone.held ? <PlayCircleOutlined /> : <PauseCircleOutlined />}
              type={phone.held ? 'primary' : 'default'}
              onClick={() => void webPhoneStore.toggleHold()}
              title={phone.held ? t('恢复通话') : t('保持')}
            />
            <Button size="small" danger icon={<CloseCircleOutlined />} onClick={() => void webPhoneStore.hangup()}>
              {t('挂断')}
            </Button>
          </>
        )}

        {phone.state === 'calling' && (
          <Button size="small" danger icon={<CloseCircleOutlined />} onClick={() => void webPhoneStore.hangup()}>
            {t('取消')}
          </Button>
        )}

        {phone.state === 'idle' && (
          <Button size="small" icon={<LogoutOutlined />} onClick={() => void webPhoneStore.unregister()}>
            {t('下线')}
          </Button>
        )}

        <Button size="small" type="link" onClick={() => navigate('/cc/console')}>
          {t('坐席台')}
        </Button>
      </Space>
    </div>
  )
}
