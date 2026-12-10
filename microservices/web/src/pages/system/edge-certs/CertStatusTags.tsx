import { Tag } from 'antd'
import { useTranslation } from 'react-i18next'
import type { EdgeCertTask } from '@/api/system/edgeCert'
import {
  isExternal,
  servingStatusMeta,
  taskKindMeta,
  taskStatusMeta,
  type CertRow,
  type StatusMetaItem,
} from './helpers'

interface CertStatusTagProps {
  value: string | undefined
  meta: Record<string, StatusMetaItem>
}

export function CertStatusTag({ value, meta }: CertStatusTagProps) {
  const { t } = useTranslation()
  const key = value || 'unknown'
  const item = meta[key] || { label: key }
  return <Tag color={item.color}>{t(item.label)}</Tag>
}

interface CertTaskTagProps {
  task?: EdgeCertTask | null
}

export function CertTaskTag({ task }: CertTaskTagProps) {
  const { t } = useTranslation()
  if (!task) return null
  return (
    <Tag color={taskStatusMeta[task.status]?.color || 'default'}>
      {t(taskKindMeta[task.kind]?.label || task.kind)} · {t(taskStatusMeta[task.status]?.label || task.status)}
    </Tag>
  )
}

interface CertServingTagProps {
  row: CertRow
}

export function CertServingTag({ row }: CertServingTagProps) {
  const { t } = useTranslation()
  if (['healthy', 'matching'].includes(row.serving.status)) {
    return isExternal(row)
      ? <Tag color="success">{t('外部证书正常')}</Tag>
      : <Tag color="success">{t('本系统证书线上使用中')}</Tag>
  }
  return <CertStatusTag value={row.serving.status} meta={servingStatusMeta} />
}
