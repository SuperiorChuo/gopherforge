import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Table, Button, Grid, Space, Popconfirm, Card, Input, Form,
  Upload, Tag, Image, Tooltip, Progress, Modal, Drawer, Alert, Typography,
} from 'antd'
import { message } from '@/utils/feedback'
import {
  UploadOutlined, SearchOutlined, ReloadOutlined, DownloadOutlined, EyeOutlined, DeleteOutlined,
  CloudUploadOutlined, ClearOutlined, PauseCircleOutlined, PlayCircleOutlined, StopOutlined,
} from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import type { FileRecord } from '@/types'
import * as FileAPI from '@/api/system/file'
import ListFilterForm from '@/components/common/ListFilterForm'
import ListPageShell from '@/components/common/ListPageShell'
import TableRowActions from '@/components/common/TableRowActions'
import TableToolbar from '@/components/common/TableToolbar'
import CountUpValue from '@/components/common/CountUpValue'
import GlassEmpty from '@/components/common/GlassEmpty'
import { useUrlParams } from '@/hooks/useUrlParams'
import { formatDateTime } from '@/utils/format'
import { usePermission } from '@/hooks/usePermission'
import { useTableQuery } from '@/hooks/useTableQuery'
import './styles.css'

interface SearchParams {
  keyword?: string
  file_type?: string
  page: number
  page_size: number
}

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`
}

function isPreviewableRecord(record: FileRecord): boolean {
  const mime = (record.mime_type || '').toLowerCase()
  const name = (record.file_name || '').toLowerCase()
  if (mime.includes('svg') || name.endsWith('.svg') || mime.includes('html')) return false
  if (record.file_type === 'image' || record.file_type === 'video' || record.file_type === 'audio') return true
  return mime === 'application/pdf' || name.endsWith('.pdf')
}

function parseBitmap(bitmap?: string): Set<number> {
  if (!bitmap) return new Set()
  try {
    const arr = JSON.parse(bitmap)
    if (Array.isArray(arr)) return new Set(arr.map((n) => Number(n)))
  } catch {
    // ignore invalid bitmap
  }
  return new Set()
}

export default function FilePage() {
  const [params, setParams] = useUrlParams<SearchParams>({ page: 1, page_size: 10 })
  const [uploading, setUploading] = useState(false)
  const [selectedIds, setSelectedIds] = useState<number[]>([])
  const [previewState, setPreviewState] = useState<{ url: string; record: FileRecord } | null>(null)
  const [stats, setStats] = useState<FileAPI.FileStats | null>(null)
  const [dragging, setDragging] = useState(false)
  const [chunkModalOpen, setChunkModalOpen] = useState(false)
  const [govDrawerOpen, setGovDrawerOpen] = useState(false)
  // dragenter/leave 在子元素间反复触发,用深度计数判断是否真的离开页面
  const dragDepth = useRef(0)
  const [searchForm] = Form.useForm()
  const { t } = useTranslation()
  const { hasPerm } = usePermission()
  const screens = Grid.useBreakpoint()
  const compactActions = !screens.md

  useEffect(() => {
    FileAPI.getFileStats().then(setStats).catch(() => setStats(null))
  }, [])

  // 上传/删除后统计卡与列表一起刷新
  const refreshStats = () => {
    FileAPI.getFileStats().then(setStats).catch(() => {})
  }

  const fetchList = useCallback(async (p: SearchParams) => {
    const res = await FileAPI.getFileList(p)
    return { list: res.list, total: res.total }
  }, [])
  const onLoadError = useCallback(() => message.error(t('获取文件列表失败')), [t])
  const { list, total, loading, reload } = useTableQuery({
    params,
    fetcher: fetchList,
    onError: onLoadError,
  })

  const handleSearch = (values: { keyword?: string; file_type?: string }) => {
    setParams({ ...params, page: 1, ...values })
  }

  const handleReset = () => {
    searchForm.resetFields()
    setParams({ page: 1, page_size: 10 })
  }

  const handleDelete = async (id: number) => {
    try {
      await FileAPI.deleteFile(id)
      message.success(t('删除成功'))
      refreshStats()
      if (list.length === 1 && params.page > 1) {
        setParams({ ...params, page: params.page - 1 })
      } else {
        void reload()
      }
    } catch {
      message.error(t('删除失败'))
    }
  }

  const uploadBatch = async (files: File[]) => {
    if (!files.length) return
    setUploading(true)
    try {
      if (files.length > 1) {
        await FileAPI.uploadFiles(files)
        message.success(t('已上传 {{n}} 个文件', { n: files.length }))
      } else {
        await FileAPI.uploadFileSmart(files[0])
        message.success(t('上传成功'))
      }
      void reload()
      refreshStats()
    } catch {
      message.error(t('上传失败'))
    } finally {
      setUploading(false)
    }
  }

  // antd 对多选的每个文件各调一次 beforeUpload，以首个文件为代表整批上传一次
  const beforeUpload = (file: File, fileList: File[]) => {
    if (fileList[0] === file) void uploadBatch(fileList)
    return false
  }

  // 整页拖放上传:文件拖入页面任意位置即出现玻璃投放区
  const canUpload = hasPerm('system:file:upload')

  const onDragEnter = (e: React.DragEvent) => {
    if (!canUpload || !e.dataTransfer.types.includes('Files')) return
    e.preventDefault()
    dragDepth.current += 1
    setDragging(true)
  }

  const onDragLeave = (e: React.DragEvent) => {
    if (!canUpload) return
    e.preventDefault()
    dragDepth.current = Math.max(0, dragDepth.current - 1)
    if (dragDepth.current === 0) setDragging(false)
  }

  const onDrop = (e: React.DragEvent) => {
    if (!canUpload) return
    e.preventDefault()
    dragDepth.current = 0
    setDragging(false)
    void uploadBatch(Array.from(e.dataTransfer.files))
  }

  const handleDownload = async (record: FileRecord) => {
    try {
      await FileAPI.downloadFile(record.id, record.file_name)
    } catch {
      message.error(t('下载失败'))
    }
  }

  const handlePreview = async (record: FileRecord) => {
    try {
      const url = await FileAPI.previewFile(record.id)
      setPreviewState({ url, record })
    } catch {
      message.error(t('预览失败'))
    }
  }

  const closePreview = () => {
    if (previewState?.url) URL.revokeObjectURL(previewState.url)
    setPreviewState(null)
  }

  const handleBatchDelete = async () => {
    try {
      await FileAPI.batchDeleteFiles(selectedIds)
      message.success(t('已删除 {{n}} 个文件', { n: selectedIds.length }))
      setSelectedIds([])
      refreshStats()
      if (selectedIds.length >= list.length && params.page > 1) {
        setParams({ ...params, page: params.page - 1 })
      } else {
        void reload()
      }
    } catch {
      message.error(t('批量删除失败'))
    }
  }

  const columns: ColumnsType<FileRecord> = [
    { title: 'ID', dataIndex: 'id', width: 60, responsive: ['md'] },
    {
      title: t('文件名'),
      dataIndex: 'file_name',
      width: 300,
      ellipsis: { showTitle: false },
      render: (value?: string) => (
        <Tooltip title={value || undefined}>
          <span className="file-name-cell">{value || '—'}</span>
        </Tooltip>
      ),
    },
    {
      title: t('文件类型'),
      dataIndex: 'file_type',
      width: 150,
      render: (value?: string) => value ? (
        <Tooltip title={value}>
          <Tag variant="filled" className="cell-mono file-type-tag">{value}</Tag>
        </Tooltip>
      ) : <span className="cell-muted">—</span>,
    },
    {
      title: t('文件大小'),
      dataIndex: 'file_size',
      width: 100,
      responsive: ['md'],
      render: (v: number) => <span className="cell-mono">{formatSize(v)}</span>,
    },
    {
      title: t('存储类型'),
      dataIndex: 'storage_type',
      width: 100,
      responsive: ['md'],
      render: (v: string) => v && <Tag color="geekblue" variant="filled">{v}</Tag>,
    },
    { title: t('上传时间'), dataIndex: 'created_at', width: 170, className: 'cell-time', render: formatDateTime, responsive: ['lg'] },
    {
      title: t('操作'),
      width: compactActions ? 48 : 136,
      fixed: 'right',
      align: 'center',
      render: (_, record) => (
        <TableRowActions
          menuOnly={compactActions}
          maxInline={3}
          ariaLabel={t('更多操作：{{name}}', { name: record.file_name })}
          className="file-row-actions"
          actions={[
            {
              key: 'preview',
              label: t('预览'),
              icon: <EyeOutlined />,
              show: isPreviewableRecord(record),
              onClick: () => void handlePreview(record),
            },
            {
              key: 'download',
              label: t('下载'),
              icon: <DownloadOutlined />,
              onClick: () => void handleDownload(record),
            },
            {
              key: 'delete',
              label: t('删除'),
              icon: <DeleteOutlined />,
              danger: true,
              show: hasPerm('system:file:delete'),
              confirm: t('确认删除该文件?'),
              onClick: () => void handleDelete(record.id),
            },
          ]}
        />
      ),
    },
  ]

  const quotaPct = stats?.usage_percent ?? 0
  const quotaStroke = quotaPct >= 90 ? '#ff4d4f' : quotaPct >= 75 ? '#faad14' : '#1677ff'

  const statsCard = stats ? (
    <Card className="list-filter-card file-stats-card" variant="borderless" styles={{ body: { padding: '14px 24px' } }}>
      <div className="log-stats-row">
        <div className="log-stat">
          <span className="log-stat-label">{t('文件总数')}</span>
          <span className="log-stat-value"><CountUpValue value={stats.total} /></span>
        </div>
        <div className="log-stat">
          <span className="log-stat-label">{t('占用空间')}</span>
          <span className="log-stat-value log-stat-accent">{formatSize(stats.total_size)}</span>
        </div>
        {stats.storage_quota_mb == null ? (
          <div className="log-stat">
            <span className="log-stat-label">{t('存储配额')}</span>
            <span className="log-stat-value cell-muted">{t('查询失败')}</span>
          </div>
        ) : stats.storage_quota_mb > 0 ? (
          <div className="log-stat" style={{ minWidth: 180 }}>
            <span className="log-stat-label">
              {t('存储配额')} ({formatSize(stats.storage_quota_mb * 1024 * 1024)})
            </span>
            <Progress percent={quotaPct} size="small" strokeColor={quotaStroke} style={{ marginBottom: 0 }} />
          </div>
        ) : (
          <div className="log-stat">
            <span className="log-stat-label">{t('存储配额')}</span>
            <span className="log-stat-value">{t('不限')}</span>
          </div>
        )}
        <div className="log-stat">
          <span className="log-stat-label">{t('暂存分片')}</span>
          <span className="log-stat-value">
            <Tag variant="filled" color={(stats.pending_upload_sessions ?? 0) > 0 ? 'processing' : 'default'}>
              {t('{{n}} 个会话', { n: stats.pending_upload_sessions ?? 0 })}
            </Tag>
            {(stats.stale_chunk_bytes ?? 0) > 0 && (
              <span className="cell-mono" style={{ fontSize: 12, marginLeft: 4 }}>
                {formatSize(stats.stale_chunk_bytes ?? 0)}
              </span>
            )}
          </span>
        </div>
        {Object.keys(stats.by_type ?? {}).length > 0 && (
          <>
            <div className="log-stat-divider" />
            <div className="log-stat file-type-stat">
              <span className="log-stat-label">{t('类型分布')}</span>
              <span className="file-type-breakdown">
                {Object.entries(stats.by_type ?? {})
                  .sort((a, b) => b[1].count - a[1].count)
                  .map(([fileType, s]) => (
                    <Tag key={fileType} variant="filled">
                      {fileType} {s.count} · {formatSize(s.size)}
                    </Tag>
                  ))}
              </span>
            </div>
          </>
        )}
      </div>
    </Card>
  ) : null

  const filter = (
    <>
      {statsCard}
      <ListFilterForm form={searchForm} onFinish={handleSearch} initialValues={params}>
        <Form.Item name="keyword">
          <Input placeholder={t('搜索文件名')} prefix={<SearchOutlined />} allowClear style={{ width: 260 }} />
        </Form.Item>
        <Form.Item name="file_type">
          <Input placeholder={t('文件类型')} allowClear style={{ width: 140 }} />
        </Form.Item>
        <Form.Item className="list-filter-actions">
          <Space>
            <Button type="primary" htmlType="submit" icon={<SearchOutlined />}>{t('查询')}</Button>
            <Button icon={<ReloadOutlined />} onClick={handleReset}>{t('重置')}</Button>
          </Space>
        </Form.Item>
      </ListFilterForm>
    </>
  )

  return (
    <ListPageShell
      className="file-page"
      wrapperProps={{
        onDragEnter,
        onDragOver: (e) => { if (canUpload) e.preventDefault() },
        onDragLeave,
        onDrop,
      }}
      filter={filter}
      toolbar={(
        <TableToolbar
          title="文件列表"
          total={total}
          extra={(
            <Space wrap className="file-toolbar-actions">
              {selectedIds.length > 0 && hasPerm('system:file:delete') && (
                <Popconfirm
                  title={t('确认删除选中的 {{n}} 个文件?', { n: selectedIds.length })}
                  onConfirm={handleBatchDelete}
                >
                  <Button danger icon={<DeleteOutlined />}>{t('批量删除 ({{n}})', { n: selectedIds.length })}</Button>
                </Popconfirm>
              )}
              <Button icon={<ClearOutlined />} onClick={() => setGovDrawerOpen(true)}>
                {t('分片与孤儿治理')}
              </Button>
              <Button icon={<ReloadOutlined />} onClick={() => { void reload(); refreshStats() }}>{t('刷新')}</Button>
              {hasPerm('system:file:upload') && (
                <>
                  <Button icon={<CloudUploadOutlined />} onClick={() => setChunkModalOpen(true)}>
                    {t('分片续传')}
                  </Button>
                  <Upload beforeUpload={beforeUpload} showUploadList={false} multiple>
                    <Button type="primary" icon={<UploadOutlined />} loading={uploading}>
                      {t('上传文件')}
                    </Button>
                  </Upload>
                </>
              )}
            </Space>
          )}
        />
      )}
    >
      {dragging && (
        <div className="file-drop-veil">
          <div className="file-drop-panel">
            <UploadOutlined className="file-drop-icon" />
            <div className="file-drop-title">{t('松手上传')}</div>
            <div className="file-drop-sub">{t('文件将上传到文件管理')}</div>
          </div>
        </div>
      )}
      <Table
        rowKey="id"
        className="list-table"
        columns={columns}
        dataSource={list}
        loading={loading}
        scroll={{ x: 'max-content' }}
        locale={{ emptyText: <GlassEmpty text="暂无文件，拖入文件即可上传" compact /> }}
        rowSelection={{
          selectedRowKeys: selectedIds,
          onChange: (keys) => setSelectedIds(keys as number[]),
        }}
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

      {previewState && previewState.record.file_type === 'image' && (
        <Image
          style={{ display: 'none' }}
          src={previewState.url}
          preview={{
            visible: true,
            src: previewState.url,
            onVisibleChange: (visible) => {
              if (!visible) closePreview()
            },
          }}
        />
      )}

      <Modal
        title={previewState?.record.file_name || t('文件预览')}
        open={Boolean(previewState && previewState.record.file_type !== 'image')}
        onCancel={closePreview}
        footer={<Button onClick={closePreview}>{t('关闭')}</Button>}
        width={820}
        destroyOnHidden
      >
        {previewState && previewState.record.file_type === 'video' && (
          <video controls src={previewState.url} style={{ width: '100%', maxHeight: 500, borderRadius: 8 }} />
        )}
        {previewState && previewState.record.file_type === 'audio' && (
          <audio controls src={previewState.url} style={{ width: '100%', marginTop: 12 }} />
        )}
        {previewState && previewState.record.file_type !== 'video' && previewState.record.file_type !== 'audio' && previewState.record.file_type !== 'image' && (
          <iframe
            title={previewState.record.file_name}
            src={previewState.url}
            style={{ width: '100%', height: 560, border: 'none', borderRadius: 8 }}
          />
        )}
      </Modal>

      <ChunkedUploadModal
        open={chunkModalOpen}
        onClose={() => setChunkModalOpen(false)}
        onCompleted={() => {
          void reload()
          refreshStats()
        }}
      />

      <StorageGovernanceDrawer
        open={govDrawerOpen}
        canClean={hasPerm('system:file:delete')}
        onClose={() => setGovDrawerOpen(false)}
        onCleaned={() => {
          refreshStats()
        }}
      />
    </ListPageShell>
  )
}

function ChunkedUploadModal({
  open,
  onClose,
  onCompleted,
}: {
  open: boolean
  onClose: () => void
  onCompleted: () => void
}) {
  const { t } = useTranslation()
  const [file, setFile] = useState<File | null>(null)
  const [session, setSession] = useState<FileAPI.ChunkUploadSession | null>(null)
  const [status, setStatus] = useState<'idle' | 'hashing' | 'uploading' | 'paused' | 'done' | 'error'>('idle')
  const [progress, setProgress] = useState(0)
  const [uploadedParts, setUploadedParts] = useState(0)
  const [totalParts, setTotalParts] = useState(0)
  const [statusText, setStatusText] = useState('')
  const pausedRef = useRef(false)

  const resetState = () => {
    pausedRef.current = false
    setFile(null)
    setSession(null)
    setStatus('idle')
    setProgress(0)
    setUploadedParts(0)
    setTotalParts(0)
    setStatusText('')
  }

  const runUpload = async (targetFile: File, existingSession?: FileAPI.ChunkUploadSession | null) => {
    pausedRef.current = false
    try {
      let activeSession = existingSession ?? null
      if (!activeSession) {
        setStatus('hashing')
        setStatusText(t('正在计算文件 SHA-256 指纹以支持秒传与断点续传…'))
        const hash = await FileAPI.computeFileSHA256(targetFile)
        const initRes = await FileAPI.initChunkedUpload({
          file_name: targetFile.name,
          file_size: targetFile.size,
          hash: hash || undefined,
        })
        if (initRes.already_exists) {
          setProgress(100)
          setStatus('done')
          setStatusText(t('文件哈希已存在，已触发极速秒传！'))
          message.success(t('秒传成功'))
          onCompleted()
          return
        }
        if (!initRes.session) {
          throw new Error(t('初始化分片会话失败'))
        }
        activeSession = initRes.session
        setSession(activeSession)
      }

      const chunkSize = activeSession.chunk_size || 5 * 1024 * 1024
      const total = activeSession.total_chunks || Math.max(1, Math.ceil(targetFile.size / chunkSize))
      setTotalParts(total)
      const received = parseBitmap(activeSession.received_bitmap)
      setUploadedParts(received.size)
      setProgress(Math.round((received.size / total) * 100))
      setStatus('uploading')

      for (let part = 1; part <= total; part++) {
        if (pausedRef.current) {
          setStatus('paused')
          setStatusText(t('已暂停在第 {{part}}/{{total}} 片，可随时继续上传', { part, total }))
          return
        }
        if (received.has(part)) continue
        const start = (part - 1) * chunkSize
        const end = Math.min(targetFile.size, start + chunkSize)
        setStatusText(t('正在上传第 {{part}}/{{total}} 分片…', { part, total }))
        const res = await FileAPI.uploadChunkPart(activeSession.id, part, targetFile.slice(start, end))
        activeSession = res.session
        setSession(activeSession)
        received.add(part)
        setUploadedParts(received.size)
        setProgress(Math.round((received.size / total) * 100))
      }

      setStatusText(t('分片传输完成，正在服务端校验并合并文件…'))
      await FileAPI.completeChunkedUpload(activeSession.id)
      setProgress(100)
      setStatus('done')
      setStatusText(t('大文件分片上传并校验合并完成'))
      message.success(t('分片上传成功'))
      onCompleted()
    } catch (err) {
      setStatus('error')
      setStatusText(err instanceof Error ? err.message : t('分片上传中断，可点击继续重试'))
      message.error(t('分片上传失败'))
    }
  }

  const handleAbort = async () => {
    pausedRef.current = true
    if (session) {
      await FileAPI.abortChunkedUpload(session.id).catch(() => {})
    }
    resetState()
    message.info(t('已中止并清理当前分片会话'))
  }

  return (
    <Modal
      title={t('大文件分片断点续传')}
      open={open}
      onCancel={() => {
        pausedRef.current = true
        onClose()
      }}
      destroyOnHidden
      width={560}
      footer={(
        <Space>
          {status === 'uploading' && (
            <Button icon={<PauseCircleOutlined />} onClick={() => { pausedRef.current = true }}>
              {t('暂停')}
            </Button>
          )}
          {(status === 'paused' || status === 'error') && file && (
            <Button type="primary" icon={<PlayCircleOutlined />} onClick={() => void runUpload(file, session)}>
              {t('继续上传')}
            </Button>
          )}
          {session && status !== 'done' && (
            <Button danger icon={<StopOutlined />} onClick={() => void handleAbort()}>
              {t('中止会话')}
            </Button>
          )}
          {file && status === 'idle' && (
            <Button type="primary" icon={<CloudUploadOutlined />} onClick={() => void runUpload(file)}>
              {t('开始分片上传')}
            </Button>
          )}
          <Button onClick={() => { pausedRef.current = true; onClose() }}>{t('关闭')}</Button>
        </Space>
      )}
    >
      <Space orientation="vertical" size={14} style={{ width: '100%' }}>
        <Alert
          type="info"
          showIcon
          title={t('按 5MB 自动切片传输，支持 SHA-256 秒传与同文件断点续传。')}
        />
        <Upload.Dragger
          maxCount={1}
          showUploadList={false}
          disabled={status === 'uploading' || status === 'hashing'}
          beforeUpload={(picked) => {
            resetState()
            setFile(picked)
            return false
          }}
        >
          <p className="ant-upload-drag-icon"><CloudUploadOutlined /></p>
          <p className="ant-upload-text">
            {file ? `${file.name} (${formatSize(file.size)})` : t('点击或拖拽大文件至此区域')}
          </p>
          <p className="ant-upload-hint">{t('中断后重新选择同一文件将自动复用服务端已接收分片')}</p>
        </Upload.Dragger>

        {file && (
          <div>
            <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 4 }}>
              <Typography.Text type="secondary">{statusText || t('已就绪，点击下方按钮开始传输')}</Typography.Text>
              {totalParts > 0 && (
                <Tag variant="filled">{t('{{done}}/{{total}} 分片', { done: uploadedParts, total: totalParts })}</Tag>
              )}
            </Space>
            <Progress
              percent={progress}
              status={status === 'error' ? 'exception' : status === 'done' ? 'success' : status === 'uploading' ? 'active' : 'normal'}
            />
          </div>
        )}
      </Space>
    </Modal>
  )
}

function StorageGovernanceDrawer({
  open,
  canClean,
  onClose,
  onCleaned,
}: {
  open: boolean
  canClean: boolean
  onClose: () => void
  onCleaned: () => void
}) {
  const { t } = useTranslation()
  const [sessions, setSessions] = useState<FileAPI.ChunkUploadSession[]>([])
  const [loading, setLoading] = useState(false)
  const [cleaning, setCleaning] = useState(false)
  const [lastCleanup, setLastCleanup] = useState<FileAPI.OrphanCleanupResult | null>(null)

  const reqIdRef = useRef(0)

  const loadSessions = useCallback(async () => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const res = await FileAPI.listUploadSessions(50)
      if (reqId === reqIdRef.current) setSessions(res ?? [])
    } catch {
      if (reqId === reqIdRef.current) message.error(t('加载分片会话失败'))
    } finally {
      if (reqId === reqIdRef.current) setLoading(false)
    }
  }, [t])

  useEffect(() => {
    if (!open) return
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void loadSessions()
    })
    return () => {
      alive = false
      reqIdRef.current += 1
    }
  }, [open, loadSessions])

  const handleCleanup = async () => {
    setCleaning(true)
    try {
      const res = await FileAPI.cleanupOrphanChunks(0)
      setLastCleanup(res)
      message.success(t('已清理 {{sessions}} 个过期会话、{{dirs}} 个孤儿分片目录，释放 {{size}}', {
        sessions: res.expired_sessions,
        dirs: res.orphan_dirs,
        size: formatSize(res.freed_bytes),
      }))
      await loadSessions()
      onCleaned()
    } catch {
      message.error(t('清理孤儿分片失败'))
    } finally {
      setCleaning(false)
    }
  }

  const handleAbortRow = async (id: number) => {
    try {
      await FileAPI.abortChunkedUpload(id)
      message.success(t('已中止上传会话'))
      await loadSessions()
      onCleaned()
    } catch {
      message.error(t('中止会话失败'))
    }
  }

  return (
    <Drawer
      title={t('分片上传会话与孤儿文件治理')}
      open={open}
      onClose={onClose}
      size="large"
      destroyOnHidden
      extra={(
        <Space>
          <Button size="small" icon={<ReloadOutlined />} onClick={() => void loadSessions()}>{t('刷新')}</Button>
          {canClean && (
            <Popconfirm
              title={t('确认扫描并清理所有过期上传会话及无主分片目录？')}
              onConfirm={() => void handleCleanup()}
            >
              <Button size="small" type="primary" danger icon={<ClearOutlined />} loading={cleaning}>
                {t('一键清理过期与孤儿分片')}
              </Button>
            </Popconfirm>
          )}
        </Space>
      )}
    >
      <Space orientation="vertical" size={14} style={{ width: '100%' }}>
        <Alert
          type="info"
          showIcon
          title={t('存储治理说明')}
          description={t('扫描超过 24 小时未完成的断点续传会话与磁盘上孤立的 chunks 暂存目录，安全回收空间而不影响已入库文件。')}
        />
        {lastCleanup && (
          <Alert
            type="success"
            showIcon
            title={t('本次清理完成：过期会话 {{sessions}} 个，孤儿目录 {{dirs}} 个，共释放 {{size}}', {
              sessions: lastCleanup.expired_sessions,
              dirs: lastCleanup.orphan_dirs,
              size: formatSize(lastCleanup.freed_bytes),
            })}
          />
        )}
        <Table<FileAPI.ChunkUploadSession>
          rowKey="id"
          size="small"
          loading={loading}
          dataSource={sessions}
          pagination={{ pageSize: 10, hideOnSinglePage: true }}
          locale={{ emptyText: <GlassEmpty text="当前无进行中的分片上传会话" compact /> }}
          columns={[
            { title: t('文件名'), dataIndex: 'file_name', ellipsis: true },
            { title: t('大小'), dataIndex: 'file_size', width: 92, render: (v: number) => <span className="cell-mono">{formatSize(v)}</span> },
            {
              title: t('分片进度'),
              width: 110,
              render: (_, row) => (
                <Tag color="processing" variant="filled">{row.received_count}/{row.total_chunks}</Tag>
              ),
            },
            { title: t('过期时间'), dataIndex: 'expires_at', width: 150, render: formatDateTime },
            ...(canClean ? [{
              title: t('操作'),
              width: 80,
              render: (_: unknown, row: FileAPI.ChunkUploadSession) => (
                <Popconfirm title={t('确认中止并删除该分片会话？')} onConfirm={() => void handleAbortRow(row.id)}>
                  <Button type="link" size="small" danger>{t('中止')}</Button>
                </Popconfirm>
              ),
            }] : []),
          ]}
        />
      </Space>
    </Drawer>
  )
}
