import { memo, useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Select, Tag } from 'antd'
import { SwapOutlined, CloseCircleOutlined } from '@ant-design/icons'
import { useAppSelector } from '@/hooks/store'
import { getTenantList } from '@/api/system/tenant'
import {
  ACT_TENANT_CHANGE_EVENT,
  clearActTenantId,
  getActTenantId,
  setActTenantId,
} from '@/utils/request'
import type { TenantInfo } from '@/types'

function useActTenantState() {
  const isPlatformAdmin = Boolean(useAppSelector((s) => s.auth.userInfo?.is_platform_admin))
  const [actTenantId, setActState] = useState<string | null>(() => getActTenantId())
  const [tenants, setTenants] = useState<TenantInfo[]>([])
  const [loaded, setLoaded] = useState(false)
  const [loading, setLoading] = useState(false)

  useEffect(() => {
    const sync = () => setActState(getActTenantId())
    window.addEventListener(ACT_TENANT_CHANGE_EVENT, sync)
    window.addEventListener('storage', sync)
    return () => {
      window.removeEventListener(ACT_TENANT_CHANGE_EVENT, sync)
      window.removeEventListener('storage', sync)
    }
  }, [])

  const ensureTenants = useCallback(async () => {
    if (!isPlatformAdmin || loaded || loading) return
    setLoading(true)
    try {
      const res = await getTenantList({ page: 1, page_size: 100 })
      setTenants(res.list ?? [])
      setLoaded(true)
    } catch {
      // 无权限或离线时静默降级
    } finally {
      setLoading(false)
    }
  }, [isPlatformAdmin, loaded, loading])

  // 当已处于代管态时主动拉取租户列表，确保横幅与下拉框展示租户名称而非裸 ID。
  useEffect(() => {
    if (!isPlatformAdmin || !actTenantId || loaded) return
    let active = true
    void Promise.resolve().then(() => {
      if (active) void ensureTenants()
    })
    return () => {
      active = false
    }
  }, [isPlatformAdmin, actTenantId, loaded, ensureTenants])

  return { isPlatformAdmin, actTenantId, tenants, loading, ensureTenants }
}

/** 顶部平台管理员代管租户下拉选择器（仅平台管理员可见） */
export const TenantSwitcher = memo(function TenantSwitcher() {
  const { t } = useTranslation()
  const { isPlatformAdmin, actTenantId, tenants, loading, ensureTenants } = useActTenantState()

  if (!isPlatformAdmin) return null

  const currentVal = actTenantId ? Number(actTenantId) : 0
  const options = [
    { value: 0, label: t('平台视图（默认）') },
    ...tenants.map((item) => ({
      value: item.id,
      label: `${item.name} (${item.code})`,
      disabled: item.status === 0,
    })),
  ]
  if (actTenantId && !tenants.some((item) => String(item.id) === actTenantId)) {
    options.push({
      value: Number(actTenantId),
      label: t('租户 #{{id}}', { id: actTenantId }),
      disabled: false,
    })
  }

  const handleChange = (val: number) => {
    if (!val) {
      clearActTenantId()
    } else {
      setActTenantId(val)
    }
    window.location.reload()
  }

  return (
    <Select
      size="small"
      value={currentVal}
      loading={loading}
      options={options}
      suffixIcon={<SwapOutlined />}
      placement="bottomRight"
      popupMatchSelectWidth={false}
      styles={{ popup: { root: { minWidth: 196, maxWidth: 320 } } }}
      onOpenChange={(open) => {
        if (open) void ensureTenants()
      }}
      onChange={handleChange}
      aria-label={t('切换代管租户')}
      style={{ width: 156 }}
    />
  )
})

/** 处于代管租户模式时的顶部持久化提醒横幅（防止平台管理员误操作他方租户数据） */
export const ActingTenantBanner = memo(function ActingTenantBanner() {
  const { t } = useTranslation()
  const { isPlatformAdmin, actTenantId, tenants } = useActTenantState()

  if (!isPlatformAdmin || !actTenantId) return null

  const matched = tenants.find((item) => String(item.id) === actTenantId)
  const label = matched ? `${matched.name} (${matched.code} · #${matched.id})` : `#${actTenantId}`

  return (
    <div
      role="status"
      style={{
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'space-between',
        gap: 12,
        padding: '6px 20px',
        fontSize: 13,
        background: 'rgba(245, 158, 11, 0.14)',
        borderBottom: '1px solid rgba(245, 158, 11, 0.32)',
        color: 'var(--text-primary)',
        zIndex: 2,
      }}
    >
      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
        <Tag color="warning" style={{ margin: 0 }}>{t('代管模式')}</Tag>
        <span>{t('当前正在以平台管理员身份代管租户：{{tenant}}', { tenant: label })}</span>
      </div>
      <Button
        size="small"
        type="link"
        icon={<CloseCircleOutlined />}
        onClick={() => {
          clearActTenantId()
          window.location.reload()
        }}
      >
        {t('退出代管')}
      </Button>
    </div>
  )
})
