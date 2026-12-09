import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import SpaceResult from '@/components/common/SpaceResult'
import { GlassButton } from '@/components/liquid-glass'

export default function Page500() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  return (
    <SpaceResult
      code="500"
      title={t('服务出了点问题')}
      description={t('服务器开小差了，请稍后重试。如果问题持续出现，请联系管理员。')}
      actions={
        <>
          <GlassButton size="md" material="clear" onClick={() => window.location.reload()}>
            {t('刷新重试')}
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
