import { useCallback, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Table, Button, Space, Tag, Input, Select, Form, Descriptions, Tooltip,
  Modal, Alert, Switch, Segmented, Dropdown, Typography, Statistic, Row, Col,
} from 'antd'
import { message } from '@/utils/feedback'
import {
  SearchOutlined, ReloadOutlined, EyeOutlined, DownloadOutlined,
  SafetyCertificateOutlined, LockOutlined, DiffOutlined,
} from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import {
  exportAuditLogsFile,
  getAuditLogList,
  sealAuditChain,
  verifyAuditChain,
  type AuditChainVerifyResult,
  type AuditLog,
  type AuditLogListResult,
} from '@/api/system/audit-log'
import EntityDetailDrawer from '@/components/common/EntityDetailDrawer'
import ListFilterForm from '@/components/common/ListFilterForm'
import ListPageShell from '@/components/common/ListPageShell'
import TableToolbar from '@/components/common/TableToolbar'
import GlassEmpty from '@/components/common/GlassEmpty'
import { useUrlParams } from '@/hooks/useUrlParams'
import { useCrudModal } from '@/hooks/useCrudModal'
import { useTableQuery } from '@/hooks/useTableQuery'
import { formatDateTime } from '@/utils/format'
import './styles.css'

interface SearchParams {
  keyword?: string
  action?: string
  target_type?: string
  target_id?: string
  page: number
  page_size: number
}

type DiffKind = 'added' | 'removed' | 'changed' | 'unchanged'

interface DiffRow {
  field: string
  kind: DiffKind
  beforeText: string
  afterText: string
}

function formatDiffValue(v: unknown): string {
  if (v === undefined) return '—'
  if (v === null) return 'null'
  if (typeof v === 'object') {
    try {
      return JSON.stringify(v)
    } catch {
      return String(v)
    }
  }
  return String(v)
}

function computeDiffRows(before?: Record<string, unknown>, after?: Record<string, unknown>): DiffRow[] {
  const keys = Array.from(new Set([
    ...Object.keys(before ?? {}),
    ...Object.keys(after ?? {}),
  ])).sort()
  return keys.map((field) => {
    const hasBefore = before != null && Object.prototype.hasOwnProperty.call(before, field)
    const hasAfter = after != null && Object.prototype.hasOwnProperty.call(after, field)
    const bVal = hasBefore ? before[field] : undefined
    const aVal = hasAfter ? after[field] : undefined
    const bText = formatDiffValue(bVal)
    const aText = formatDiffValue(aVal)
    let kind: DiffKind = 'unchanged'
    if (!hasBefore && hasAfter) kind = 'added'
    else if (hasBefore && !hasAfter) kind = 'removed'
    else if (bText !== aText) kind = 'changed'
    return { field, kind, beforeText: bText, afterText: aText }
  })
}

function JsonBlock({ title, data }: { title: string; data?: Record<string, unknown> }) {
  if (!data || Object.keys(data).length === 0) return null
  return (
    <div className="log-detail-block">
      <div className="log-detail-block-title">{title}</div>
      <pre>{JSON.stringify(data, null, 2)}</pre>
    </div>
  )
}

function AuditDiffViewer({ before, after }: { before?: Record<string, unknown>; after?: Record<string, unknown> }) {
  const { t } = useTranslation()
  const [viewMode, setViewMode] = useState<'diff' | 'raw'>('diff')
  const [onlyChanged, setOnlyChanged] = useState(true)

  const rows = useMemo(() => computeDiffRows(before, after), [before, after])
  const changedCount = useMemo(() => rows.filter((r) => r.kind !== 'unchanged').length, [rows])
  const visibleRows = useMemo(
    () => (onlyChanged && changedCount > 0 ? rows.filter((r) => r.kind !== 'unchanged') : rows),
    [rows, onlyChanged, changedCount],
  )

  if (rows.length === 0) return null

  const kindTag: Record<DiffKind, { color: string; label: string }> = {
    added: { color: 'success', label: t('新增') },
    removed: { color: 'error', label: t('删除') },
    changed: { color: 'warning', label: t('变更') },
    unchanged: { color: 'default', label: t('未变') },
  }

  return (
    <div className="log-detail-block" style={{ marginTop: 16 }}>
      <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 10 }} wrap>
        <Space size={8}>
          <DiffOutlined />
          <span className="log-detail-block-title" style={{ marginBottom: 0 }}>
            {t('变更字段对比（{{changed}}/{{total}}）', { changed: changedCount, total: rows.length })}
          </span>
        </Space>
        <Space size={10}>
          {viewMode === 'diff' && (
            <Space size={6}>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>{t('仅看差异')}</Typography.Text>
              <Switch size="small" checked={onlyChanged} onChange={setOnlyChanged} />
            </Space>
          )}
          <Segmented
            size="small"
            value={viewMode}
            onChange={(v) => setViewMode(v as 'diff' | 'raw')}
            options={[
              { label: t('字段对比'), value: 'diff' },
              { label: t('原始 JSON'), value: 'raw' },
            ]}
          />
        </Space>
      </Space>

      {viewMode === 'diff' ? (
        <Table<DiffRow>
          rowKey="field"
          size="small"
          pagination={false}
          dataSource={visibleRows}
          columns={[
            {
              title: t('字段'),
              dataIndex: 'field',
              width: 140,
              render: (v: string) => <span className="cell-mono">{v}</span>,
            },
            {
              title: t('状态'),
              dataIndex: 'kind',
              width: 72,
              render: (k: DiffKind) => <Tag color={kindTag[k].color} variant="filled">{kindTag[k].label}</Tag>,
            },
            {
              title: t('变更前'),
              dataIndex: 'beforeText',
              render: (v: string, row) => (
                <span
                  className="cell-mono"
                  style={{
                    wordBreak: 'break-all',
                    color: row.kind === 'removed' || row.kind === 'changed' ? '#cf1322' : undefined,
                  }}
                >
                  {v}
                </span>
              ),
            },
            {
              title: t('变更后'),
              dataIndex: 'afterText',
              render: (v: string, row) => (
                <span
                  className="cell-mono"
                  style={{
                    wordBreak: 'break-all',
                    color: row.kind === 'added' || row.kind === 'changed' ? '#389e0d' : undefined,
                  }}
                >
                  {v}
                </span>
              ),
            },
          ]}
        />
      ) : (
        <>
          <JsonBlock title={t('变更前 (before)')} data={before} />
          <JsonBlock title={t('变更后 (after)')} data={after} />
        </>
      )}
    </div>
  )
}

export default function AuditLogPage() {
  const [params, setParams] = useUrlParams<SearchParams>({ page: 1, page_size: 10 })
  const [facets, setFacets] = useState<AuditLogListResult['facets']>()
  const facetsFor = useRef<string | null>(null)
  const listRequest = useRef(0)
  const detailModal = useCrudModal<AuditLog>()
  const [searchForm] = Form.useForm()
  const { t } = useTranslation()

  const [chainModalOpen, setChainModalOpen] = useState(false)
  const [chainLoading, setChainLoading] = useState(false)
  const [sealing, setSealing] = useState(false)
  const [exporting, setExporting] = useState(false)
  const [chainResult, setChainResult] = useState<AuditChainVerifyResult | null>(null)

  const fetchList = useCallback(async (p: SearchParams) => {
    const request = ++listRequest.current
    const key = JSON.stringify([p.action, p.target_type, p.target_id, p.keyword])
    const res = await getAuditLogList({ ...p, metadata: facetsFor.current === key ? 'none' : 'facets' })
    if (res.facets && request === listRequest.current) {
      facetsFor.current = key
      setFacets(res.facets)
    }
    return {
      list: res.items ?? [],
      total: res.pagination?.total ?? 0,
    }
  }, [])
  const onLoadError = useCallback(() => message.error(t('获取审计日志失败')), [t])
  const { list, total, loading, reload } = useTableQuery({
    params,
    fetcher: fetchList,
    onError: onLoadError,
  })

  const handleSearch = (values: { keyword?: string; action?: string; target_type?: string }) => {
    setParams({ ...params, page: 1, ...values })
  }

  const handleReset = () => {
    searchForm.resetFields()
    setParams({ page: 1, page_size: 10 })
  }

  const runVerifyChain = async () => {
    setChainModalOpen(true)
    setChainLoading(true)
    try {
      const res = await verifyAuditChain(500)
      setChainResult(res)
    } catch {
      message.error(t('哈希链完整性校验失败'))
    } finally {
      setChainLoading(false)
    }
  }

  const runSealChain = async () => {
    setSealing(true)
    try {
      const res = await sealAuditChain(1000)
      message.success(t('已为 {{n}} 条历史审计记录补签 SHA-256 哈希链', { n: res.sealed_count }))
      const verified = await verifyAuditChain(500)
      setChainResult(verified)
      void reload()
    } catch {
      message.error(t('补签哈希链失败'))
    } finally {
      setSealing(false)
    }
  }

  const handleComplianceExport = async (format: 'csv' | 'json') => {
    setExporting(true)
    try {
      await exportAuditLogsFile(params, format)
      message.success(t('合规审计报告已导出'))
    } catch {
      message.error(t('导出审计报告失败'))
    } finally {
      setExporting(false)
    }
  }

  const columns: ColumnsType<AuditLog> = [
    { title: 'ID', dataIndex: 'id', width: 60, responsive: ['lg'] },
    {
      title: t('操作者'),
      dataIndex: 'actor_id',
      width: 148,
      responsive: ['sm'],
      render: (v: string, record) => (
        <div className="audit-actor-cell">
          <Tag variant="filled" className="audit-actor-type">{record.actor_type}</Tag>
          <Tooltip title={v}>
            <span className="cell-mono audit-actor-id">{v || '—'}</span>
          </Tooltip>
        </div>
      ),
    },
    {
      title: t('动作'),
      dataIndex: 'action',
      width: 172,
      render: (v: string) => (
        <Tooltip title={v}>
          <Tag color="geekblue" variant="filled" className="cell-mono audit-action-tag">{v}</Tag>
        </Tooltip>
      ),
    },
    {
      title: t('目标'),
      dataIndex: 'target_type',
      width: 184,
      responsive: ['md'],
      render: (v: string, record) => {
        const target = `${v}#${record.target_id}`
        return (
          <Tooltip title={target}>
            <span className="cell-mono cell-dim audit-target-cell">{target}</span>
          </Tooltip>
        )
      },
    },
    { title: t('摘要'), dataIndex: 'summary', width: 230, ellipsis: true, responsive: ['lg'] },
    {
      title: t('存证哈希'),
      dataIndex: 'entry_hash',
      width: 112,
      responsive: ['xl'],
      render: (hash?: string) => hash ? (
        <Tooltip title={hash}>
          <Tag color="green" variant="filled" className="cell-mono">{hash.slice(0, 10)}</Tag>
        </Tooltip>
      ) : (
        <Tag variant="filled">{t('未签')}</Tag>
      ),
    },
    { title: t('时间'), dataIndex: 'created_at', width: 160, className: 'cell-time', render: formatDateTime, responsive: ['md'] },
    {
      title: t('操作'),
      width: 56,
      fixed: 'right',
      render: (_, record) => (
        <Tooltip title={t('查看详情')}>
          <Button
            type="text"
            size="small"
            className="audit-row-action"
            aria-label={t('查看审计日志详情')}
            icon={<EyeOutlined />}
            onClick={() => detailModal.openEdit(record)}
          />
        </Tooltip>
      ),
    },
  ]

  return (
    <ListPageShell
      className="audit-log-page"
      filter={(
        <ListFilterForm
          form={searchForm}
          onFinish={handleSearch}
          initialValues={params}
        >
          <Form.Item name="keyword">
            <Input placeholder={t('搜索关键字')} prefix={<SearchOutlined />} allowClear style={{ width: 260 }} />
          </Form.Item>
          <Form.Item name="action">
            <Select placeholder={t('动作')} style={{ width: 180 }} allowClear showSearch>
              {(facets?.actions ?? []).map((a) => (
                <Select.Option key={a} value={a}>{a}</Select.Option>
              ))}
            </Select>
          </Form.Item>
          <Form.Item name="target_type">
            <Select placeholder={t('目标类型')} style={{ width: 150 }} allowClear showSearch>
              {(facets?.target_types ?? []).map((item) => (
                <Select.Option key={item} value={item}>{item}</Select.Option>
              ))}
            </Select>
          </Form.Item>
          <Form.Item className="list-filter-actions">
            <Space>
              <Button type="primary" htmlType="submit" icon={<SearchOutlined />}>{t('查询')}</Button>
              <Button icon={<ReloadOutlined />} onClick={handleReset}>{t('重置')}</Button>
            </Space>
          </Form.Item>
        </ListFilterForm>
      )}
      toolbar={(
        <TableToolbar
          title="审计日志"
          total={total}
          extra={(
            <Space wrap>
              <Button
                icon={<SafetyCertificateOutlined />}
                onClick={() => void runVerifyChain()}
              >
                {t('哈希链校验')}
              </Button>
              <Dropdown
                menu={{
                  items: [
                    { key: 'csv', label: t('导出 CSV（合规报表）'), onClick: () => void handleComplianceExport('csv') },
                    { key: 'json', label: t('导出 JSON（含完整快照）'), onClick: () => void handleComplianceExport('json') },
                  ],
                }}
              >
                <Button icon={<DownloadOutlined />} loading={exporting}>
                  {t('合规导出')}
                </Button>
              </Dropdown>
              <Button icon={<ReloadOutlined />} onClick={() => { facetsFor.current = null; void reload() }}>{t('刷新')}</Button>
            </Space>
          )}
        />
      )}
    >
      <Table
          rowKey="id"
          className="list-table audit-log-table"
          columns={columns}
          dataSource={list}
          loading={loading}
          scroll={{ x: 'max-content' }}
          locale={{ emptyText: <GlassEmpty text="暂无审计记录" compact /> }}
          pagination={{
            total,
            current: params.page,
            pageSize: params.page_size,
            showSizeChanger: true,
            showQuickJumper: true,
            showTotal: (n) => t('共 {{n}} 条', { n }),
            onChange: (page, page_size) => setParams({ ...params, page, page_size }),
          }}
      />

      <EntityDetailDrawer
        title={t('审计详情')}
        open={detailModal.open}
        onClose={detailModal.close}
        width="min(780px, 100vw)"
      >
        {detailModal.record && (
          <div className="audit-detail-content">
            <Descriptions column={{ xs: 1, sm: 2 }} bordered size="small">
              <Descriptions.Item label="ID">{detailModal.record.id}</Descriptions.Item>
              <Descriptions.Item label={t('时间')}>{formatDateTime(detailModal.record.created_at)}</Descriptions.Item>
              <Descriptions.Item label={t('操作者')}>
                <Tag variant="filled">{detailModal.record.actor_type}</Tag>
                <span className="cell-mono audit-detail-long">{detailModal.record.actor_id}</span>
              </Descriptions.Item>
              <Descriptions.Item label={t('动作')}>
                <Tag color="geekblue" variant="filled" className="cell-mono audit-detail-tag">{detailModal.record.action}</Tag>
              </Descriptions.Item>
              <Descriptions.Item label={t('目标')} span={2}>
                <span className="cell-mono audit-detail-long">{detailModal.record.target_type}#{detailModal.record.target_id}</span>
              </Descriptions.Item>
              {detailModal.record.summary && (
                <Descriptions.Item label={t('摘要')} span={2}>{detailModal.record.summary}</Descriptions.Item>
              )}
              {detailModal.record.entry_hash && (
                <Descriptions.Item label={t('SHA-256 指纹')} span={2}>
                  <Typography.Text copyable className="cell-mono" style={{ fontSize: 12 }}>
                    {detailModal.record.entry_hash}
                  </Typography.Text>
                </Descriptions.Item>
              )}
              {detailModal.record.prev_hash && (
                <Descriptions.Item label={t('前序哈希')} span={2}>
                  <Typography.Text className="cell-mono" type="secondary" style={{ fontSize: 12 }}>
                    {detailModal.record.prev_hash}
                  </Typography.Text>
                </Descriptions.Item>
              )}
            </Descriptions>
            <AuditDiffViewer before={detailModal.record.before} after={detailModal.record.after} />
          </div>
        )}
      </EntityDetailDrawer>

      <Modal
        title={t('审计日志防篡改哈希链校验')}
        open={chainModalOpen}
        onCancel={() => setChainModalOpen(false)}
        destroyOnHidden
        width={620}
        footer={(
          <Space>
            {chainResult && chainResult.legacy_unhashed > 0 && (
              <Button
                type="primary"
                icon={<LockOutlined />}
                loading={sealing}
                onClick={() => void runSealChain()}
              >
                {t('为 {{n}} 条未签记录补签哈希链', { n: chainResult.legacy_unhashed })}
              </Button>
            )}
            <Button icon={<ReloadOutlined />} loading={chainLoading} onClick={() => void runVerifyChain()}>
              {t('重新校验')}
            </Button>
            <Button onClick={() => setChainModalOpen(false)}>{t('关闭')}</Button>
          </Space>
        )}
      >
        {chainResult ? (
          <Space orientation="vertical" size={16} style={{ width: '100%' }}>
            <Alert
              type={chainResult.valid ? 'success' : 'error'}
              showIcon
              title={chainResult.valid ? t('哈希链完整性校验通过') : t('检测到审计记录被篡改或断链')}
              description={chainResult.valid
                ? (chainResult.legacy_unhashed > 0
                  ? t('所有已存证记录链式哈希完全匹配；尚有历史未签记录可一键补签纳入存证链。')
                  : t('全部已检审计记录的 SHA-256 链式摘要均一致，未发现事后篡改。'))
                : t('共发现 {{n}} 条异常记录，请立即核查数据库变更轨迹。', { n: chainResult.broken_ids.length })}
            />
            <Row gutter={12}>
              <Col span={8}>
                <Statistic title={t('已检记录')} value={chainResult.checked} />
              </Col>
              <Col span={8}>
                <Statistic title={t('已存证哈希')} value={chainResult.sealed_count} />
              </Col>
              <Col span={8}>
                <Statistic title={t('待补签记录')} value={chainResult.legacy_unhashed} />
              </Col>
            </Row>
            {chainResult.head_hash && (
              <Descriptions size="small" bordered column={1}>
                <Descriptions.Item label={t('最新链头哈希')}>
                  <Typography.Text copyable className="cell-mono" style={{ fontSize: 12 }}>
                    {chainResult.head_hash}
                  </Typography.Text>
                </Descriptions.Item>
                <Descriptions.Item label={t('校验时间')}>
                  {formatDateTime(chainResult.verified_at)}
                </Descriptions.Item>
              </Descriptions>
            )}
            {chainResult.broken_ids.length > 0 && (
              <div>
                <Typography.Text type="danger" strong>{t('异常记录 ID：')}</Typography.Text>
                <Space wrap style={{ marginTop: 6 }}>
                  {chainResult.broken_ids.map((id) => (
                    <Tag key={id} color="error">#{id}</Tag>
                  ))}
                </Space>
              </div>
            )}
          </Space>
        ) : (
          <div style={{ padding: '24px 0', textAlign: 'center' }}>
            <Typography.Text type="secondary">{t('正在逐条重算 SHA-256 哈希链…')}</Typography.Text>
          </div>
        )}
      </Modal>
    </ListPageShell>
  )
}
