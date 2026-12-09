import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import SpaceResult from '@/components/common/SpaceResult'
import { GlassButton } from '@/components/liquid-glass'

export default function Page404() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  return (
    <SpaceResult
      code="404"
      title={t('页面走丢了')}
      description={t('您访问的页面不存在或已被移除，请检查地址是否正确。')}
      detail={<span className="cell-mono">{window.location.pathname}</span>}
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
