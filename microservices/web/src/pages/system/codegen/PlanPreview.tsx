import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Alert, Button, Input, Modal, Select, Space, Tabs, Tag, Tooltip, Typography } from 'antd'
import {
  CheckCircleOutlined,
  CloudDownloadOutlined,
  CloseCircleOutlined,
  CopyOutlined,
  SaveOutlined,
  WarningOutlined,
} from '@ant-design/icons'
import type { CodegenArtifact, CodegenCapabilities, CodegenPlan } from '@/api/system/codegen'
import { message } from '@/utils/feedback'

type Props = {
  plan: CodegenPlan
  capabilities: CodegenCapabilities | null
  loading: boolean
  onDownload: () => Promise<void>
  onWrite: (confirmation: string) => Promise<void>
}

type ArtifactGroup = { key: string; label: string; artifacts: CodegenArtifact[] }

function artifactBadge(path: string, t: (key: string) => string): { label: string; color: string } {
  if (path.endsWith('.spec.ts')) return { label: t('E2E 测试'), color: 'purple' }
  if (path.endsWith('.codegen.json')) return { label: t('i18n 词条'), color: 'cyan' }
  if (path.endsWith('.sql')) return { label: t('SQL 迁移'), color: 'orange' }
  if (path.endsWith('.go')) return { label: t('Go 后端'), color: 'blue' }
  if (path.endsWith('.tsx') || path.endsWith('.ts')) return { label: t('React 前端'), color: 'geekblue' }
  if (path.endsWith('.yml')) return { label: t('网关路由'), color: 'gold' }
  return { label: t('产物'), color: 'default' }
}

function artifactStatus(artifact: CodegenArtifact, t: (key: string) => string) {
  if (artifact.status === 'ready') return <Tag icon={<CheckCircleOutlined />} color="success">{t('就绪')}</Tag>
  if (artifact.status === 'conflict') return <Tag icon={<WarningOutlined />} color="warning">{t('冲突')}</Tag>
  return <Tag icon={<CloseCircleOutlined />} color="error">{t('无效')}</Tag>
}

function ArtifactViewer({ artifacts }: { artifacts: CodegenArtifact[] }) {
  const { t } = useTranslation()
  const [selectedPath, setSelectedPath] = useState(artifacts[0]?.path)
  const selected = artifacts.find((artifact) => artifact.path === selectedPath) || artifacts[0]
  if (!selected) return null
  const textContent = selected.operation === 'patch' ? (selected.diff || '') : (selected.content || '')
  const badge = artifactBadge(selected.path, t)

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(textContent)
      message.success(t('已复制到剪贴板'))
    } catch {
      message.error(t('复制失败'))
    }
  }

  return (
    <div style={{ minWidth: 0 }}>
      <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 12 }} wrap>
        <Select
          value={selected.path}
          options={artifacts.map((artifact) => {
            const b = artifactBadge(artifact.path, t)
            return {
              label: `[${b.label}] ${artifact.path}`,
              value: artifact.path,
            }
          })}
          onChange={setSelectedPath}
          style={{ width: 620, maxWidth: '100%' }}
        />
        <Space size={6}>
          <Tag color={badge.color} variant="filled">{badge.label}</Tag>
          {artifactStatus(selected, t)}
          <Button size="small" icon={<CopyOutlined />} onClick={() => void handleCopy()}>
            {t('复制代码')}
          </Button>
        </Space>
      </Space>
      <pre style={{
        height: 420,
        maxHeight: '55vh',
        overflow: 'auto',
        background: 'var(--surface-panel, rgba(18, 20, 34, 0.72))',
        color: 'var(--text-primary, var(--ant-color-text))',
        border: '1px solid var(--border-hairline, rgba(148, 163, 184, 0.18))',
        fontFamily: "ui-monospace, 'SF Mono', 'JetBrains Mono', Menlo, Monaco, Consolas, 'Liberation Mono', monospace",
        padding: 16,
        borderRadius: 8,
        fontSize: 13,
        lineHeight: 1.55,
        whiteSpace: 'pre',
      }}>
        {textContent}
      </pre>
    </div>
  )
}

export default function PlanPreview({ plan, capabilities, loading, onDownload, onWrite }: Props) {
  const { t } = useTranslation()
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [confirmation, setConfirmation] = useState('')
  const groups = useMemo<ArtifactGroup[]>(() => {
    const conflicts = plan.artifacts.filter((artifact) => artifact.status !== 'ready')
    const readyCreates = plan.artifacts.filter((artifact) => artifact.operation === 'create' && artifact.status === 'ready')
    const testAndI18n = readyCreates.filter((a) => a.path.endsWith('.spec.ts') || a.path.endsWith('.codegen.json') || a.path.endsWith('_test.go'))
    const codeCreates = readyCreates.filter((a) => !testAndI18n.includes(a))
    const patches = plan.artifacts.filter((artifact) => artifact.operation === 'patch' && artifact.status === 'ready')
    return [
      { key: 'create', label: t('业务代码 {{n}}', { n: codeCreates.length }), artifacts: codeCreates },
      { key: 'quality', label: t('测试与 i18n {{n}}', { n: testAndI18n.length }), artifacts: testAndI18n },
      { key: 'patch', label: t('接入修改 {{n}}', { n: patches.length }), artifacts: patches },
      { key: 'conflict', label: t('冲突 {{n}}', { n: conflicts.length }), artifacts: conflicts },
    ].filter((group) => group.artifacts.length > 0)
  }, [plan.artifacts, t])

  const blocked = plan.diagnostics.some((diagnostic) => diagnostic.severity === 'error') ||
    plan.artifacts.some((artifact) => artifact.status !== 'ready')
  const canDownload = Boolean(capabilities?.download_enabled) && !blocked
  const canWrite = Boolean(capabilities?.write_enabled) && !blocked

  return (
    <div style={{ minWidth: 0 }}>
      {plan.diagnostics.map((diagnostic, index) => (
        <Alert
          key={`${diagnostic.code}-${diagnostic.path || index}`}
          type={diagnostic.severity === 'error' ? 'error' : 'warning'}
          showIcon
          title={diagnostic.message}
          description={diagnostic.path}
          style={{ marginBottom: 12 }}
        />
      ))}

      <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 12 }} wrap>
        <Typography.Text type="secondary">
          {t('摘要')} <Typography.Text code copyable>{plan.digest}</Typography.Text>
        </Typography.Text>
        <Space wrap>
          <Tooltip title={!canDownload ? t('计划存在冲突或当前环境未开放下载') : undefined}>
            <span>
              <Button disabled={!canDownload} loading={loading} icon={<CloudDownloadOutlined />} onClick={() => void onDownload()}>
                {t('下载 ZIP')}
              </Button>
            </span>
          </Tooltip>
          <Tooltip title={!canWrite ? t('当前环境未开放仓库写入或计划存在冲突') : undefined}>
            <span>
              <Button type="primary" disabled={!canWrite} loading={loading} icon={<SaveOutlined />} onClick={() => setConfirmOpen(true)}>
                {t('写入仓库')}
              </Button>
            </span>
          </Tooltip>
        </Space>
      </Space>

      <Tabs
        items={groups.map((group) => ({
          key: group.key,
          label: group.label,
          children: <ArtifactViewer artifacts={group.artifacts} />,
        }))}
      />

      <Modal
        title={t('确认写入仓库')}
        open={confirmOpen}
        okText={t('确认写入')}
        cancelText={t('取消')}
        confirmLoading={loading}
        okButtonProps={{ disabled: confirmation !== plan.request.module }}
        destroyOnHidden
        onCancel={() => { setConfirmOpen(false); setConfirmation('') }}
        onOk={async () => {
          await onWrite(confirmation)
          setConfirmOpen(false)
          setConfirmation('')
        }}
      >
        <Typography.Paragraph type="secondary">
          {t('输入模块名')} <Typography.Text code>{plan.request.module}</Typography.Text> {t('以确认本次写入。')}
        </Typography.Paragraph>
        <Input
          autoFocus
          aria-label={t('确认模块名')}
          value={confirmation}
          onChange={(event) => setConfirmation(event.target.value)}
        />
      </Modal>
    </div>
  )
}
