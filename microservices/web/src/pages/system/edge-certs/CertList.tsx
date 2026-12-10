import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { Alert, Button, Descriptions, Space, Spin, Table, Tag, Tooltip, Typography } from 'antd'
import { ReloadOutlined } from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import GlassEmpty from '@/components/common/GlassEmpty'
import { formatDateTime } from '@/utils/format'
import type { EdgeCertCapability, EdgeCertTaskKind } from '@/api/system/edgeCert'
import { CertActionMenu } from './CertActionMenu'
import { CertServingTag, CertStatusTag, CertTaskTag } from './CertStatusTags'
import {
  certificateStatusMeta,
  deploymentStatusMeta,
  isExternal,
  issuanceStatusMeta,
  renewalStatusMeta,
  type CapabilityName,
  type CertRow,
} from './helpers'

export interface CertListProps {
  rows: CertRow[]
  loading: boolean
  loaded: boolean
  loadFailed: boolean
  compact: boolean
  canIssue: boolean
  canExport: boolean
  canDelete: boolean
  totpEnabled: boolean
  runningAction: string | null
  getCapability: (name: CapabilityName) => EdgeCertCapability
  onRetry: () => void
  onEdit: (row: CertRow) => void
  onEnqueue: (row: CertRow, kind: EdgeCertTaskKind) => void
  onDownloadCertificate: (row: CertRow) => void
  onOpenExport: (row: CertRow) => void
  onLoadTaskHistory: (row: CertRow) => void
  onDelete: (row: CertRow) => void
}

export function CertList({
  rows,
  loading,
  loaded,
  loadFailed,
  compact,
  canIssue,
  canExport,
  canDelete,
  totpEnabled,
  runningAction,
  getCapability,
  onRetry,
  onEdit,
  onEnqueue,
  onDownloadCertificate,
  onOpenExport,
  onLoadTaskHistory,
  onDelete,
}: CertListProps) {
  const { t } = useTranslation()
  const columns = useMemo<ColumnsType<CertRow>>(() => [
    {
      title: t('域名 / 环境'),
      key: 'domain',
      width: 196,
      fixed: 'left',
      render: (_, row) => (
        <Space orientation="vertical" size={2} style={{ minWidth: 0 }}>
          <Typography.Text strong ellipsis={{ tooltip: row.domain }}>{row.domain}</Typography.Text>
          <Space size={4} wrap>
            {row.is_staging ? <Tag color="warning">{t('Staging · 不受信任')}</Tag> : <Tag color="blue">Production</Tag>}
            <CertTaskTag task={row.active_task} />
          </Space>
        </Space>
      ),
    },
    {
      title: t('签发'),
      key: 'certificate',
      width: 136,
      render: (_, row) => (
        <Space orientation="vertical" size={2}>
          <CertStatusTag value={row.issuance.status} meta={issuanceStatusMeta} />
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {t('证书：')}{t(certificateStatusMeta[row.certificate.status]?.label || row.certificate.status)}
            {row.certificate.not_after ? ` · ${t('至')} ${formatDateTime(row.certificate.not_after)}` : ''}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: t('部署'),
      key: 'deployment',
      width: 136,
      render: (_, row) => (
        <Space orientation="vertical" size={2}>
          <CertStatusTag value={row.deployment.status} meta={deploymentStatusMeta} />
          <Tooltip title={isExternal(row) ? t('由 Caddy/外部网关管理，本系统不会覆盖线上配置') : undefined}>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {isExternal(row) ? `${row.deployment.provider || 'external'} · ${t('不接管')}` : row.deployment.provider}
            </Typography.Text>
          </Tooltip>
        </Space>
      ),
    },
    {
      title: t('线上使用'),
      key: 'serving',
      width: 152,
      render: (_, row) => (
        <Space orientation="vertical" size={2}>
          <CertServingTag row={row} />
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {row.serving.checked_at ? `${t('探测')} ${formatDateTime(row.serving.checked_at)}` : t('尚未探测')}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: t('续期'),
      key: 'renewal',
      width: 156,
      render: (_, row) => (
        <Space orientation="vertical" size={2}>
          <CertStatusTag value={row.renewal.status} meta={renewalStatusMeta} />
          <Tag color={row.renewal.auto_enabled ? 'blue' : undefined}>
            {row.renewal.auto_enabled ? t('自动续期已开启') : t('自动续期未开启')}
          </Tag>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {row.renewal.renew_at ? `${t('计划')} ${formatDateTime(row.renewal.renew_at)}` : t('无续期计划')}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: t('最近异常'),
      key: 'error',
      width: 184,
      ellipsis: true,
      render: (_, row) => {
        const text = row.active_task?.error_message || row.serving.error_message
          || row.deployment.last_error || row.renewal.last_error || row.issuance.last_error
        return text ? <Typography.Text type="danger" ellipsis={{ tooltip: text }}>{text}</Typography.Text> : '—'
      },
    },
    {
      title: t('操作'),
      key: 'actions',
      width: 76,
      fixed: 'right',
      align: 'center',
      render: (_, row) => (
        <CertActionMenu
          row={row}
          size="small"
          canIssue={canIssue}
          canExport={canExport}
          canDelete={canDelete}
          totpEnabled={totpEnabled}
          runningAction={runningAction}
          getCapability={getCapability}
          onEdit={onEdit}
          onEnqueue={onEnqueue}
          onDownloadCertificate={onDownloadCertificate}
          onOpenExport={onOpenExport}
          onLoadTaskHistory={onLoadTaskHistory}
          onDelete={onDelete}
        />
      ),
    },
  ], [
    canDelete,
    canExport,
    canIssue,
    getCapability,
    onDelete,
    onDownloadCertificate,
    onEdit,
    onEnqueue,
    onLoadTaskHistory,
    onOpenExport,
    runningAction,
    t,
    totpEnabled,
  ])

  if (loadFailed && !loaded) {
    return (
      <div style={{ padding: '24px 0', textAlign: 'center' }}>
        <GlassEmpty text="证书列表加载失败" />
        <div style={{ marginTop: 12 }}>
          <Button icon={<ReloadOutlined />} onClick={onRetry}>{t('重试')}</Button>
        </div>
      </div>
    )
  }

  if (compact) {
    return (
      <Spin spinning={loading}>
        <div aria-busy={loading}>
          {rows.length ? rows.map((row) => (
            <div
              key={row.id}
              style={{
                border: '1px solid var(--border-hairline)',
                borderRadius: 12,
                padding: '12px 14px',
                background: 'var(--surface-subtle)',
                marginBottom: 12,
              }}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8, marginBottom: 10 }}>
                <Typography.Text strong ellipsis={{ tooltip: row.domain }}>{row.domain}</Typography.Text>
                <CertActionMenu
                  row={row}
                  canIssue={canIssue}
                  canExport={canExport}
                  canDelete={canDelete}
                  totpEnabled={totpEnabled}
                  runningAction={runningAction}
                  getCapability={getCapability}
                  onEdit={onEdit}
                  onEnqueue={onEnqueue}
                  onDownloadCertificate={onDownloadCertificate}
                  onOpenExport={onOpenExport}
                  onLoadTaskHistory={onLoadTaskHistory}
                  onDelete={onDelete}
                />
              </div>
              <Space wrap style={{ marginBottom: 10 }}>
                {row.is_staging ? <Tag color="warning">{t('Staging · 不受信任')}</Tag> : <Tag color="blue">Production</Tag>}
                <CertTaskTag task={row.active_task} />
              </Space>
              <Descriptions size="small" column={1} colon={false} styles={{ label: { width: 78 } }}>
                <Descriptions.Item label={t('签发')}>
                  <CertStatusTag value={row.issuance.status} meta={issuanceStatusMeta} />
                  <Typography.Text type="secondary">
                    {' '}{t('证书：')}{t(certificateStatusMeta[row.certificate.status]?.label || row.certificate.status)}
                  </Typography.Text>
                </Descriptions.Item>
                <Descriptions.Item label={t('部署')}>
                  <CertStatusTag value={row.deployment.status} meta={deploymentStatusMeta} />
                  {isExternal(row) && <Typography.Text type="secondary"> {t('Caddy/外部托管，不接管')}</Typography.Text>}
                </Descriptions.Item>
                <Descriptions.Item label={t('线上使用')}>
                  <CertServingTag row={row} />
                </Descriptions.Item>
                <Descriptions.Item label={t('证书到期')}>
                  {row.certificate.not_after ? formatDateTime(row.certificate.not_after) : '—'}
                </Descriptions.Item>
                <Descriptions.Item label={t('续期计划')}>
                  {row.renewal.renew_at ? formatDateTime(row.renewal.renew_at) : t('未开启')}
                </Descriptions.Item>
              </Descriptions>
              {(row.serving.error_message || row.deployment.last_error || row.issuance.last_error) && (
                <Alert
                  type="error"
                  showIcon
                  style={{ marginTop: 10 }}
                  title={row.serving.error_message || row.deployment.last_error || row.issuance.last_error}
                />
              )}
            </div>
          )) : <GlassEmpty text={loading ? t('正在加载证书') : t('暂无证书域名')} />}
        </div>
      </Spin>
    )
  }

  return (
    <Table
      rowKey="id"
      className="list-table"
      loading={loading}
      columns={columns}
      dataSource={rows}
      pagination={false}
      locale={{ emptyText: <GlassEmpty text="暂无证书域名" /> }}
      scroll={{ x: 'max-content' }}
    />
  )
}
