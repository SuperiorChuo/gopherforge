import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import SpaceResult from '@/components/common/SpaceResult'
import { GlassButton } from '@/components/liquid-glass'

export default function Page403() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  return (
    <SpaceResult
      code="403"
      title={t('禁止访问')}
      description={t('您没有权限访问此页面。如需开通权限，请联系系统管理员。')}
      actions={
        <>
          <GlassButton size="md" material="clear" onClick={() => navigate(-1)}>
            {t('返回上页')}
          </GlassButton>
          <GlassButton
            size="md"
            material="tinted"
            className="bg-blue-600 text-white dark:bg-indigo-600"
            onClick={() => navigate('/dashboard')}
          >
            {t('回到首页')}
          </GlassButton>
        </>
      }
    />
  )
}
