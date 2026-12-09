import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Card, Space, Tooltip } from 'antd'
import { ExportOutlined, NodeIndexOutlined, ReloadOutlined } from '@ant-design/icons'

const JAEGER_PATH = '/jaeger'

export default function MonitorJaegerPage() {
  const { t } = useTranslation()
  const [nonce, setNonce] = useState(0)
  const embedUrl = useMemo(() => `${JAEGER_PATH}/search?_r=${nonce}`, [nonce])

  return (
    <div
      className="page-list monitor-jaeger-page"
      style={{
        flex: 1,
        height: '100%',
        minHeight: 460,
        display: 'flex',
        flexDirection: 'column',
      }}
    >
      <Card
        className="list-main-card"
        variant="borderless"
        style={{ flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column' }}
        styles={{ body: { padding: 16, flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column' } }}
      >
        <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 12, flex: 'none' }} wrap>
          <Space size={10} wrap>
            <NodeIndexOutlined />
            <b>{t('链路追踪')}</b>
            <span className="cell-dim" style={{ fontSize: 12 }}>
              {t('OpenTelemetry · 请求级耗时分布 · 跨服务调用链')}
            </span>
          </Space>
          <Space size={12}>
            <Button size="small" icon={<ReloadOutlined />} onClick={() => setNonce((n) => n + 1)}>
              {t('刷新')}
            </Button>
            <Tooltip title={t('在 Jaeger 中打开（可搜索、对比 trace）')}>
              <Button size="small" icon={<ExportOutlined />} href={JAEGER_PATH} target="_blank">
                Jaeger
              </Button>
            </Tooltip>
          </Space>
        </Space>
        <iframe
          key={embedUrl}
          src={embedUrl}
          title={t('链路追踪')}
          style={{
            width: '100%',
            flex: 1,
            minHeight: 360,
            border: '1px solid var(--border-subtle, rgba(148, 163, 184, 0.14))',
            borderRadius: 'var(--radius-card, 12px)',
            background: 'transparent',
          }}
        />
      </Card>
    </div>
  )
}
