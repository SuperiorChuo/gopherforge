import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import { Button, Space, Tag, Typography } from 'antd'
import { PhoneOutlined } from '@ant-design/icons'
import { notification } from '@/utils/feedback'
import { useAppSelector } from '@/hooks/store'
import type { MenuItem } from '@/types'
import { subscribeCcEvents, type CcCallEvent } from '@/utils/ccSocket'
import { lookupCcNumber, type CcLookup } from '@/api/cc'
import { webPhoneStore } from './webPhoneStore'

const { Text } = Typography

// 全局来电弹屏：坐席在任意页面都能毫秒级收到 inbound ringing 弹屏，
// 按主叫号码查询本地通讯录备注与近期话单并给出直达工作台快捷动作。
// 挂在 MainLayout 内、鉴权就绪后渲染；仅对有呼叫中心菜单权限的用户建 WS（避免全员空连）。

function hasCcMenu(menus: MenuItem[]): boolean {
  for (const m of menus) {
    const p = m.path || ''
    if (p === 'cc' || p.startsWith('cc/') || p.startsWith('/cc')) return true
    if (m.children?.length && hasCcMenu(m.children)) return true
  }
  return false
}

export default function CcCallNotifier() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const menus = useAppSelector((s) => s.auth.menus)
  const userInfo = useAppSelector((s) => s.auth.userInfo)
  const myUserId = userInfo?.id
  const isSuperAdmin = userInfo?.roles?.some((r) => r.code === 'super_admin') ?? false
  const enabled = isSuperAdmin || hasCcMenu(menus)

  useEffect(() => {
    if (!enabled) return
    const unsub = subscribeCcEvents((ev: CcCallEvent) => {
      // 同步全局 WebPhone 的当前通话 UUID 与隐私录音状态
      if (ev.type === 'recording.paused' && ev.call_id) {
        webPhoneStore.syncRecordingPaused(ev.call_id, true)
        return
      }
      if (ev.type === 'recording.resumed' && ev.call_id) {
        webPhoneStore.syncRecordingPaused(ev.call_id, false)
        return
      }
      if (ev.type === 'call.hangup' && ev.call_id) {
        webPhoneStore.clearActiveCall(ev.call_id)
        return
      }
      if (ev.type === 'fs.restarted') {
        notification?.warning({
          key: 'cc-fs-restarted',
          message: t('语音引擎已重启'),
          description: t('FreeSWITCH 节点已完成重启，正在自动恢复活动话务状态。'),
          duration: 6,
          placement: 'topRight',
        })
        return
      }
      if (ev.call_id && (ev.type === 'call.ringing' || ev.type === 'call.answered' || ev.type === 'call.bridged')) {
        const snap = webPhoneStore.getSnapshot()
        const matchesExt = Boolean(
          snap.ext && (ev.agent_ext === snap.ext || ev.caller === snap.ext || ev.callee === snap.ext),
        )
        const matchesUser = Boolean(ev.agent_user_id && myUserId && ev.agent_user_id === myUserId)
        if (matchesExt || matchesUser) {
          webPhoneStore.setActiveCall(ev.call_id, ev.recording_paused)
        }
      }

      // 只对入方向来电弹屏；若事件携带定向 agent_user_id 且非当前登录坐席则忽略，避免无关弹屏。
      if (ev.type !== 'call.ringing' || ev.direction !== 'inbound') return
      if (ev.agent_user_id && myUserId && ev.agent_user_id !== myUserId) return
      void popFor(ev)
    })

    async function popFor(ev: CcCallEvent) {
      const caller = ev.caller || ''
      let lookup: CcLookup | null = null
      try {
        if (caller) lookup = await lookupCcNumber(caller)
      } catch {
        /* 识客不可用时退化为陌生号码弹屏 */
      }

      const key = `cc-call-${ev.call_id}`
      const goWith = (path: string) => {
        notification?.destroy(key)
        navigate(path)
      }
      const openWorkbench = () => goWith(`/cc/workbench?phone=${encodeURIComponent(caller)}`)

      const contact = lookup?.contact
      const who = contact?.name || (ev.caller_name ? `${caller} ${ev.caller_name}` : caller || t('未知号码'))
      const title = (
        <Space size={6} wrap>
          <Text strong>{who}</Text>
          {contact ? <Tag color="blue" variant="filled">{t('通讯录')}</Tag> : null}
        </Space>
      )
      const actions = (
        <Space wrap>
          <Button size="small" type="primary" onClick={openWorkbench}>{t('坐席工作台')}</Button>
        </Space>
      )

      notification?.open({
        key,
        message: (
          <Space size={8}>
            <PhoneOutlined style={{ color: 'var(--c-cyan)' }} />
            <span>{t('来电')} <span className="cell-mono">{caller || t('未知号码')}</span></span>
          </Space>
        ),
        description: (
          <Space orientation="vertical" size={6} style={{ width: '100%' }}>
            {title}
            {ev.queue ? <span style={{ opacity: 0.7 }}>{t('队列：{{queue}}', { queue: ev.queue })}</span> : null}
            {actions}
          </Space>
        ),
        duration: 15,
        placement: 'topRight',
      })
    }

    return unsub
  }, [enabled, myUserId, navigate, t])

  return null
}
