import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ReloadOutlined } from '@ant-design/icons'
import dayjs from 'dayjs'
import { getOnlineUserList, kickUser } from '@/api/system/online-user'
import { GlassButton, GlassSlideToConfirm } from '@/components/liquid-glass'
import { usePermission } from '@/hooks/usePermission'
import { message } from '@/utils/feedback'
import type { OnlineUser } from '@/types'
import { MOBILE_GLASS_SECONDARY } from '../nav'

export default function MobileOnlinePage() {
  const { t } = useTranslation()
  const { hasPerm } = usePermission()
  const canKick = hasPerm('system:online-user:kick')
  const [list, setList] = useState<OnlineUser[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState(false)
  const [kicking, setKicking] = useState<string | null>(null)
  const [pendingKick, setPendingKick] = useState<OnlineUser | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    setError(false)
    try {
      setList(await getOnlineUserList())
    } catch {
      setError(true)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void load()
    })
    return () => {
      active = false
    }
  }, [load])

  const handleKick = async (row: OnlineUser) => {
    setKicking(row.token_id)
    try {
      await kickUser(row.token_id)
      message.success(t('已踢出'))
      setList((prev) => prev.filter((item) => item.token_id !== row.token_id))
      setPendingKick(null)
    } catch (err) {
      message.error(t('操作失败'))
      throw err
    } finally {
      setKicking(null)
    }
  }

  return (
    <main className="m-page">
      <div className="m-page-head">
        <div className="m-page-titles">
          <p className="m-page-summary">{t('共 {{n}} 条', { n: list.length })}</p>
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
      ) : list.length === 0 ? (
        <div className="m-empty">{t('暂无在线会话')}</div>
      ) : (
        <div className="m-list">
          {list.map((row) => (
            <article key={row.token_id} className="m-row is-static">
              <div className="m-row-top">
                <span className="m-pill">{row.os || t('会话')}</span>
                <time>{row.login_time ? dayjs(row.login_time).format('MM-DD HH:mm') : '--'}</time>
              </div>
              <strong>{row.nickname || row.username}</strong>
              <p>
                {[row.ip, row.location, row.browser].filter(Boolean).join(' · ') || t('当前在线会话')}
              </p>
              {canKick ? (
                <div className="m-actions">
                  <button
                    type="button"
                    className="m-danger-btn"
                    disabled={kicking === row.token_id}
                    onClick={() => setPendingKick(row)}
                  >
                    {kicking === row.token_id ? t('加载中…') : t('踢出')}
                  </button>
                </div>
              ) : null}
            </article>
          ))}
        </div>
      )}

      {canKick && pendingKick && (
        <div className="m-sheet" role="dialog" aria-modal="true" aria-labelledby="m-kick-title">
          <div className="m-sheet-card">
            <div className="m-row-top">
              <span className="m-pill is-bad">{pendingKick.os || t('会话')}</span>
              <time>{pendingKick.login_time ? dayjs(pendingKick.login_time).format('MM-DD HH:mm') : '--'}</time>
            </div>
            <h3 id="m-kick-title">{t('踢出在线用户')}</h3>
            <p className="m-sheet-body">
              {t('确认踢出 {{name}} 的这个会话？', { name: pendingKick.nickname || pendingKick.username })}
            </p>
            <p className="m-meta">
              {[pendingKick.ip, pendingKick.location, pendingKick.browser].filter(Boolean).join(' · ') || t('当前在线会话')}
            </p>
            <div className="m-slide-wrap">
              <GlassSlideToConfirm
                key={pendingKick.token_id}
                size="md"
                className="w-full"
                fillClassName="bg-red-600 text-white dark:bg-rose-600"
                pendingLabel={t('处理中')}
                successLabel={t('已踢出')}
                disabled={kicking === pendingKick.token_id}
                onConfirm={() => handleKick(pendingKick)}
              >
                {t('踢出')}
              </GlassSlideToConfirm>
            </div>
            <div className="m-actions items-center">
              <GlassButton
                size="md"
                material="tinted"
                className={MOBILE_GLASS_SECONDARY}
                disabled={kicking === pendingKick.token_id}
                onClick={() => setPendingKick(null)}
              >
                {t('取消')}
              </GlassButton>
            </div>
          </div>
        </div>
      )}
    </main>
  )
}
