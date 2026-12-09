import { Alert, Button, Card } from 'antd'
import { ReloadOutlined } from '@ant-design/icons'
import SpaceResult from '@/components/common/SpaceResult'
import i18n from '@/i18n/init'

interface ErrorBoundaryFallbackProps {
  inline?: boolean
  title?: string
  description?: string
  error: Error | null
  onReset: () => void
}

export default function ErrorBoundaryFallback({
  inline,
  title,
  description,
  error,
  onReset,
}: ErrorBoundaryFallbackProps) {
  if (inline) {
    return (
      <Card className="error-boundary-inline-card" variant="borderless" style={{ margin: '8px 0' }}>
        <Alert
          type="error"
          showIcon
          title={title || i18n.t('模块渲染异常')}
          description={description || error?.message || i18n.t('该区域加载发生错误')}
          action={
            <Button size="small" icon={<ReloadOutlined />} onClick={onReset}>
              {i18n.t('重试')}
            </Button>
          }
        />
      </Card>
    )
  }

  return (
    <SpaceResult
      code="Oops"
      title={title || i18n.t('页面出错了')}
      description={
        description ||
        i18n.t('页面渲染发生异常，请刷新重试。如果反复出现请联系管理员。')
      }
      actions={
        <Button
          type="primary"
          onClick={() => {
            onReset()
            window.location.reload()
          }}
        >
          {i18n.t('刷新页面')}
        </Button>
      }
    />
  )
}
