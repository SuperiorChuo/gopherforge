import { useEffect, useState } from 'react'
import { Button, Result, Space, Spin } from 'antd'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import { useAppDispatch } from '@/hooks/store'
import { clearAuth, fetchCurrentUser, logout } from '@/store/slices/authSlice'
import { loginPathForCurrentLocation } from '@/utils/mobile-path'

const retryDelays = [500, 1500]

export default function AccountBootstrap() {
  const { t } = useTranslation()
  const dispatch = useAppDispatch()
  const navigate = useNavigate()
  const [run, setRun] = useState(0)
  const [failed, setFailed] = useState(false)
  const [leaving, setLeaving] = useState(false)

  useEffect(() => {
    let active = true
    let timer: ReturnType<typeof setTimeout> | undefined
    let abort: (() => void) | undefined
    async function load(attempt: number) {
      if (!active) return
      const request = dispatch(fetchCurrentUser({ silent: true }))
      abort = request.abort
      const result = await request
      if (!active || !fetchCurrentUser.rejected.match(result)) return
      const status = (result.payload as { status?: number } | undefined)?.status ?? 0
      const transient = !status || status === 408 || status === 429 || status >= 500
      if (transient && attempt < retryDelays.length) {
        timer = setTimeout(() => { void load(attempt + 1) }, retryDelays[attempt])
      } else {
        setFailed(true)
      }
    }
    void Promise.resolve().then(() => load(0))
    return () => {
      active = false
      clearTimeout(timer)
      abort?.()
    }
  }, [dispatch, run])

  function retry() {
    setFailed(false)
    setRun(previous => previous + 1)
  }

  async function signInAgain() {
    setLeaving(true)
    const target = loginPathForCurrentLocation()
    await dispatch(logout())
    dispatch(clearAuth())
    navigate(target, { replace: true })
  }

  return (
    <div style={{ minHeight: '100dvh', display: 'grid', placeItems: 'center' }}>
      {failed ? (
        <Result
          status="warning"
          title={t('加载账号失败')}
          subTitle={t('请检查网络后重试')}
          extra={
            <Space wrap>
              <Button type="primary" disabled={leaving} onClick={retry}>{t('重试')}</Button>
              <Button loading={leaving} onClick={() => void signInAgain()}>{t('重新登录')}</Button>
            </Space>
          }
        />
      ) : <Spin size="large" aria-label={t('加载中…')} />}
    </div>
  )
}
