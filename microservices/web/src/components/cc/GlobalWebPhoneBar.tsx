import { useEffect } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Button, Space, Tag, Tooltip } from 'antd'
import {
  AudioMutedOutlined,
  AudioOutlined,
  CloseCircleOutlined,
  LockOutlined,
  LogoutOutlined,
  PauseCircleOutlined,
  PhoneFilled,
  PhoneOutlined,
  PlayCircleOutlined,
  UnlockOutlined,
} from '@ant-design/icons'
import { listFsChannels } from '@/api/cc'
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

  // 通话建立后若尚未从 WS/SIP 头拿到 FS 通道 UUID，补拉一次活动通道用于录音隐私控制。
  useEffect(() => {
    if (phone.state !== 'incall' || phone.activeCallId || !phone.ext) return
    let cancelled = false
    void listFsChannels()
      .then((res) => {
        if (cancelled) return
        const matched = (res.list ?? []).find(
          (ch) =>
            ch.cid_num === phone.ext ||
            ch.dest === phone.ext ||
            (phone.peer && (ch.cid_num === phone.peer || ch.dest === phone.peer)),
        )
        if (matched?.uuid) {
          webPhoneStore.setActiveCall(matched.uuid, matched.recording_paused)
        }
      })
      .catch(() => {
        /* 通道查询不可用时保持静默，等待 WS 事件同步 */
      })
    return () => {
      cancelled = true
    }
  }, [phone.state, phone.activeCallId, phone.ext, phone.peer])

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

      {phone.state === 'incall' && phone.recordingPaused && (
        <Tooltip title={t('PCI/PII 隐私保护：当前通话录音已静音遮蔽')}>
          <Tag
            color="warning"
            icon={<LockOutlined />}
            variant="filled"
            style={{ margin: 0, fontWeight: 600 }}
          >
            {t('隐私暂停录音')}
          </Tag>
        </Tooltip>
      )}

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
            {phone.activeCallId && (
              <Tooltip title={phone.recordingPaused ? t('恢复录音') : t('暂停录音（隐私保护）')}>
                <Button
                  size="small"
                  icon={phone.recordingPaused ? <UnlockOutlined /> : <LockOutlined />}
                  type={phone.recordingPaused ? 'primary' : 'default'}
                  danger={phone.recordingPaused}
                  loading={phone.recordingBusy}
                  onClick={() => void webPhoneStore.toggleRecordingPause()}
                >
                  {phone.recordingPaused ? t('恢复录音') : t('暂停录音')}
                </Button>
              </Tooltip>
            )}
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
