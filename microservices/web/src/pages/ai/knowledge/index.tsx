import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Alert,
  Button,
  Drawer,
  Form,
  Grid,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Progress,
  Select,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
  Upload,
} from 'antd'
import type { UploadFile } from 'antd'
import {
  DeleteOutlined,
  EditOutlined,
  ExperimentOutlined,
  EyeOutlined,
  FileSearchOutlined,
  FolderOutlined,
  GlobalOutlined,
  InboxOutlined,
  PlusOutlined,
  ReloadOutlined,
  SearchOutlined,
  SyncOutlined,
} from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import { message } from '@/utils/feedback'
import * as AiAPI from '@/api/ai'
import type {
  AiKbCollection,
  AiKbDocument,
  AiKbDocumentChunk,
  AiKbSearchResponse,
  AiKbSearchResult,
} from '@/types'
import { HighlightedText } from '@/components/common/HighlightedText'
import ListPageShell from '@/components/common/ListPageShell'
import TableToolbar from '@/components/common/TableToolbar'
import TableRowActions from '@/components/common/TableRowActions'
import GlassEmpty from '@/components/common/GlassEmpty'
import GlassSegmented from '@/components/common/GlassSegmented'
import { GlassActionButton } from '@/components/liquid-glass'
import { useUrlParams } from '@/hooks/useUrlParams'
import { usePermission } from '@/hooks/usePermission'
import { useTableQuery } from '@/hooks/useTableQuery'
import { formatDateTime } from '@/utils/format'
import RagDebugDrawer from './RagDebugDrawer'
import '@/styles/ai-studio.css'

interface SearchParams {
  page: number
  page_size: number
  collection_id?: string
  keyword?: string
}

type UploadMode = 'file' | 'url' | 'text'

export default function AiKnowledgePage() {
  const { t } = useTranslation()
  const screens = Grid.useBreakpoint()
  const compactActions = !screens.md
  const { hasPerm } = usePermission()
  const canWrite = hasPerm('ai:kb:write')
  const [params, setParams] = useUrlParams<SearchParams>({ page: 1, page_size: 10 })

  const [collections, setCollections] = useState<AiKbCollection[]>([])
  const [colModalOpen, setColModalOpen] = useState(false)
  const [colSaving, setColSaving] = useState(false)
  const [colForm] = Form.useForm()

  const [uploadOpen, setUploadOpen] = useState(false)
  const [uploadTab, setUploadTab] = useState<UploadMode>('file')
  const [fileList, setFileList] = useState<UploadFile[]>([])
  const [uploading, setUploading] = useState(false)
  const [uploadForm] = Form.useForm()

  const [reindexingId, setReindexingId] = useState<number | null>(null)
  const [syncingId, setSyncingId] = useState<number | null>(null)
  const [debugOpen, setDebugOpen] = useState(false)

  const [searchOpen, setSearchOpen] = useState(false)
  const [searchResults, setSearchResults] = useState<AiKbSearchResult[] | null>(null)
  const [searchMeta, setSearchMeta] = useState<Omit<AiKbSearchResponse, 'list'> | null>(null)
  const [expandedChunks, setExpandedChunks] = useState<Record<string, boolean>>({})
  const [searchForm] = Form.useForm()

  const [editOpen, setEditOpen] = useState(false)
  const [editingId, setEditingId] = useState<number | null>(null)
  const [editLoading, setEditLoading] = useState(false)
  const [editForm] = Form.useForm()

  const [viewOpen, setViewOpen] = useState(false)
  const [viewLoading, setViewLoading] = useState(false)
  const [viewDoc, setViewDoc] = useState<AiKbDocument | null>(null)
  const [viewChunks, setViewChunks] = useState<AiKbDocumentChunk[]>([])

  const collectionsReqIdRef = useRef(0)

  const loadCollections = useCallback(async () => {
    const reqId = ++collectionsReqIdRef.current
    try {
      const res = await AiAPI.getKbCollections()
      if (reqId === collectionsReqIdRef.current) setCollections(res.list || [])
    } catch {
      // ignore
    }
  }, [])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void loadCollections()
    })
    return () => {
      alive = false
      collectionsReqIdRef.current += 1
    }
  }, [loadCollections])

  const collectionMap = useMemo(() => {
    const m = new Map<number, AiKbCollection>()
    for (const c of collections) m.set(c.id, c)
    return m
  }, [collections])

  const fetchList = useCallback((p: SearchParams) => AiAPI.getKbDocuments({
    page: p.page,
    page_size: p.page_size,
    collection_id: p.collection_id || undefined,
    keyword: p.keyword || undefined,
  }), [])

  const { list, total, loading, reload } = useTableQuery({
    params,
    fetcher: fetchList,
  })

  const handleCreateCollection = async () => {
    const values = await colForm.validateFields().catch(() => null)
    if (!values) return
    setColSaving(true)
    try {
      await AiAPI.createKbCollection(values)
      message.success(t('知识集已创建'))
      colForm.resetFields()
      void loadCollections()
    } catch {
      // handled
    } finally {
      setColSaving(false)
    }
  }

  const handleDeleteCollection = async (id: number) => {
    try {
      await AiAPI.deleteKbCollection(id)
      message.success(t('知识集已删除（原文档已保留）'))
      if (params.collection_id === String(id)) {
        setParams({ ...params, collection_id: undefined, page: 1 })
      }
      void loadCollections()
      void reload()
    } catch {
      // handled
    }
  }

  const handleUpload = async () => {
    const values = await uploadForm.validateFields().catch(() => null)
    if (!values) return
    setUploading(true)
    try {
      if (uploadTab === 'file') {
        const rawFile = fileList[0]?.originFileObj
        if (!rawFile) {
          message.warning(t('请先选择要上传的文件'))
          setUploading(false)
          return
        }
        const fd = new FormData()
        fd.append('file', rawFile)
        if (values.title) fd.append('title', String(values.title))
        if (values.collection_id) fd.append('collection_id', String(values.collection_id))
        if (values.chunk_size) fd.append('chunk_size', String(values.chunk_size))
        if (values.chunk_overlap !== undefined && values.chunk_overlap !== null) {
          fd.append('chunk_overlap', String(values.chunk_overlap))
        }
        if (Array.isArray(values.tags) && values.tags.length > 0) {
          fd.append('tags', values.tags.join(','))
        }
        const res = await AiAPI.uploadKbDocumentFile(fd)
        message.success(t('文件解析并入库完成，切分为 {{n}} 个分块', { n: res.chunk_count }))
      } else if (uploadTab === 'url') {
        const res = await AiAPI.importKbDocumentUrl({
          url: values.url,
          title: values.title || undefined,
          collection_id: values.collection_id || undefined,
          tags: values.tags,
          chunk_size: values.chunk_size || undefined,
          chunk_overlap: values.chunk_overlap ?? undefined,
          sync_interval_minutes: values.sync_interval_minutes || 0,
        })
        message.success(t('网页抓取并入库完成，切分为 {{n}} 个分块', { n: res.chunk_count }))
      } else {
        const res = await AiAPI.createKbDocument({
          title: values.title,
          content: values.content,
          collection_id: values.collection_id || undefined,
          tags: values.tags,
          chunk_size: values.chunk_size || undefined,
          chunk_overlap: values.chunk_overlap ?? undefined,
        })
        message.success(t('文档已入库，切分为 {{n}} 个分块', { n: res.chunk_count }))
      }
      setUploadOpen(false)
      setFileList([])
      uploadForm.resetFields()
      setParams({ ...params, page: 1 })
      void reload()
      void loadCollections()
    } catch {
      // 拦截器已提示
    } finally {
      setUploading(false)
    }
  }

  const handleReindex = async (record: AiKbDocument) => {
    setReindexingId(record.id)
    try {
      const res = await AiAPI.reindexKbDocument(record.id)
      message.success(t('重建索引完成，共 {{n}} 个分块', { n: res.chunk_count }))
      void reload()
    } catch {
      // handled
    } finally {
      setReindexingId(null)
    }
  }

  const handleSyncUrl = async (record: AiKbDocument) => {
    setSyncingId(record.id)
    try {
      const res = await AiAPI.syncKbDocumentUrl(record.id)
      message.success(
        res.changed
          ? t('网页有更新，已增量重建 {{n}} 个分块', { n: res.chunk_count })
          : t('网页内容无变化，已跳过重复向量化'),
      )
      void reload()
    } catch {
      // handled
    } finally {
      setSyncingId(null)
    }
  }

  const handleDelete = async (id: number) => {
    try {
      await AiAPI.deleteKbDocument(id)
      message.success(t('删除成功'))
      if (list.length === 1 && params.page > 1) {
        setParams({ ...params, page: params.page - 1 })
      } else {
        void reload()
      }
      void loadCollections()
    } catch {
      // 拦截器已提示
    }
  }

  const handleSearch = async () => {
    const values = await searchForm.validateFields()
    setExpandedChunks({})
    try {
      const res = await AiAPI.searchKb({
        query: values.query,
        top_k: values.top_k || undefined,
        mode: values.mode || undefined,
        collection_id: values.collection_id || undefined,
        use_reranker: values.use_reranker,
      })
      setSearchResults(res.list ?? [])
      setSearchMeta({
        mode: res.mode,
        effective_mode: res.effective_mode,
        reranked: res.reranked,
        rerank_model: res.rerank_model,
        degraded: res.degraded,
        degraded_reason: res.degraded_reason,
        terms: res.terms,
        citations: res.citations,
      })
    } catch (err) {
      setSearchResults(null)
      setSearchMeta(null)
      throw err
    }
  }

  const handleEditOpen = async (id: number) => {
    try {
      const doc = await AiAPI.getKbDocument(id)
      editForm.setFieldsValue({
        title: doc.title,
        content: doc.content ?? '',
        collection_id: doc.collection_id ?? undefined,
        tags: doc.tags ?? [],
        chunk_size: doc.chunk_size || 500,
        chunk_overlap: doc.chunk_overlap ?? 50,
      })
      setEditingId(id)
      setEditOpen(true)
    } catch {
      // 拦截器已提示
    }
  }

  const handleEditSave = async () => {
    if (editingId === null) return
    const values = await editForm.validateFields().catch(() => null)
    if (!values) return
    setEditLoading(true)
    try {
      const res = await AiAPI.updateKbDocument(editingId, values)
      message.success(t('文档已更新，重新切分为 {{n}} 个分块', { n: res.chunk_count }))
      setEditOpen(false)
      editForm.resetFields()
      void reload()
      void loadCollections()
    } catch {
      // 拦截器已提示
    } finally {
      setEditLoading(false)
    }
  }

  const handleViewOpen = async (id: number) => {
    setViewLoading(true)
    try {
      const [doc, chunks] = await Promise.all([
        AiAPI.getKbDocument(id),
        AiAPI.getKbDocumentChunks(id),
      ])
      setViewDoc(doc)
      setViewChunks(chunks)
      setViewOpen(true)
    } catch {
      // 拦截器已提示
    } finally {
      setViewLoading(false)
    }
  }

  const sourceTag = (src?: string) => {
    if (src === 'file') return <Tag color="blue">{t('文件')}</Tag>
    if (src === 'url') return <Tag color="cyan">{t('网页')}</Tag>
    return <Tag>{t('文本')}</Tag>
  }

  const statusTag = (st?: string, err?: string) => {
    if (st === 'failed') {
      return (
        <Tooltip title={err || t('向量化失败')}>
          <Tag color="error">{t('失败')}</Tag>
        </Tooltip>
      )
    }
    if (st === 'indexing') return <Tag color="processing">{t('索引中')}</Tag>
    return <Tag color="success">{t('就绪')}</Tag>
  }

  const columns: ColumnsType<AiKbDocument> = [
    { title: 'ID', dataIndex: 'id', width: 64 },
    {
      title: t('标题'),
      dataIndex: 'title',
      ellipsis: true,
      render: (title: string, record) => (
        <Space direction="vertical" size={2} style={{ maxWidth: '100%' }}>
          <span>{title}</span>
          {record.source_uri && (
            <Typography.Text type="secondary" ellipsis style={{ fontSize: 12, maxWidth: 320 }}>
              {record.source_uri}
            </Typography.Text>
          )}
        </Space>
      ),
    },
    {
      title: t('知识集'),
      dataIndex: 'collection_id',
      width: 140,
      render: (cid?: number | null) => {
        if (!cid) return <Typography.Text type="secondary">{t('未分组')}</Typography.Text>
        const col = collectionMap.get(cid)
        return <Tag color="purple">{col ? col.name : `#${cid}`}</Tag>
      },
    },
    {
      title: t('来源'),
      dataIndex: 'source_type',
      width: 118,
      render: (v: string | undefined, record) => (
        <Space size={4} wrap>
          {sourceTag(v)}
          {v === 'url' && record.sync_interval_minutes ? (
            <Tooltip title={t('每 {{n}} 分钟自动增量抓取', { n: record.sync_interval_minutes })}>
              <Tag color="cyan" variant="filled">{t('定时')}</Tag>
            </Tooltip>
          ) : null}
        </Space>
      ),
    },
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 84,
      render: (v: string | undefined, record) => statusTag(v, record.error_msg),
    },
    {
      title: t('分块数'),
      dataIndex: 'chunk_count',
      width: 90,
      render: (v: number) => <Tag color="geekblue" variant="filled">{v}</Tag>,
    },
    { title: t('入库时间'), dataIndex: 'created_at', width: 165, className: 'cell-time', render: formatDateTime },
    {
      title: t('操作'),
      width: compactActions ? 48 : 165,
      align: 'center' as const,
      fixed: 'right' as const,
      render: (_, record) => (
        <TableRowActions
          menuOnly={compactActions}
          maxInline={3}
          actions={[
            { key: 'view', label: t('查看'), icon: <EyeOutlined />, onClick: () => handleViewOpen(record.id) },
            {
              key: 'sync-url',
              label: t('增量同步'),
              icon: <GlobalOutlined />,
              show: canWrite && record.source_type === 'url',
              onClick: () => { void handleSyncUrl(record) },
            },
            {
              key: 'reindex',
              label: t('重建索引'),
              icon: <SyncOutlined spin={reindexingId === record.id || syncingId === record.id} />,
              show: canWrite,
              onClick: () => { void handleReindex(record) },
            },
            { key: 'edit', label: t('编辑'), icon: <EditOutlined />, show: canWrite, onClick: () => handleEditOpen(record.id) },
            {
              key: 'delete',
              label: t('删除'),
              icon: <DeleteOutlined />,
              danger: true,
              show: canWrite,
              confirm: t('删除该文档及其全部分块?'),
              onClick: () => { void handleDelete(record.id) },
            },
          ]}
        />
      ),
    },
  ]

  return (
    <ListPageShell
      className="ai-knowledge-page"
      toolbar={
        <TableToolbar
          title={t('知识库文档')}
          total={total}
          icon={<FileSearchOutlined />}
          gradient="linear-gradient(135deg, #38bdf8, #2563eb)"
          glow="rgba(56, 189, 248, 0.32)"
          description={t('支持 PDF/DOCX/MD/TXT/CSV/HTML 上传、网页抓取、分知识集隔离与 Rerank 重排')}
          extra={
            <Space wrap>
              <Select
                allowClear
                placeholder={t('全部知识集')}
                style={{ width: 150 }}
                value={params.collection_id || undefined}
                onChange={(val) => setParams({ ...params, collection_id: val || undefined, page: 1 })}
                options={[
                  { value: '0', label: t('未分组') },
                  ...collections.map((c) => ({
                    value: String(c.id),
                    label: `${c.name} (${c.document_count ?? 0})`,
                  })),
                ]}
              />
              <Input.Search
                allowClear
                placeholder={t('搜索标题/来源')}
                style={{ width: 180 }}
                defaultValue={params.keyword}
                onSearch={(val) => setParams({ ...params, keyword: val.trim() || undefined, page: 1 })}
              />
              <Button
                icon={<FolderOutlined />}
                onClick={() => setColModalOpen(true)}
              >
                {t('知识集')}
              </Button>
              <Button
                icon={<ExperimentOutlined />}
                onClick={() => setDebugOpen(true)}
              >
                {t('RAG 调试台')}
              </Button>
              <Button
                icon={<SearchOutlined />}
                onClick={() => {
                  setSearchResults(null)
                  setSearchMeta(null)
                  setExpandedChunks({})
                  searchForm.resetFields()
                  setSearchOpen(true)
                }}
              >
                {t('检索测试')}
              </Button>
              <Button icon={<ReloadOutlined />} onClick={() => { void reload(); void loadCollections() }}>
                {t('刷新')}
              </Button>
              {canWrite && (
                <Button
                  type="primary"
                  icon={<PlusOutlined />}
                  onClick={() => {
                    uploadForm.resetFields()
                    setFileList([])
                    setUploadTab('file')
                    if (params.collection_id && params.collection_id !== '0') {
                      uploadForm.setFieldValue('collection_id', Number(params.collection_id))
                    }
                    setUploadOpen(true)
                  }}
                >
                  {t('上传文档')}
                </Button>
              )}
            </Space>
          }
        />
      }
    >
      <Table
        rowKey="id"
        className="list-table"
        columns={columns}
        dataSource={list}
        loading={loading}
        locale={{ emptyText: <GlassEmpty text={t('知识库为空，先上传一篇文档')} compact /> }}
        pagination={{
          total,
          current: params.page,
          pageSize: params.page_size,
          showSizeChanger: true,
          showQuickJumper: true,
          showTotal: (n) => t('共 {{n}} 条', { n }),
          onChange: (page, page_size) => setParams({ ...params, page, page_size }),
        }}
        scroll={{ x: 1080 }}
      />

      {/* 知识集管理 */}
      <Modal
        title={t('知识集（数据集）管理')}
        open={colModalOpen}
        onCancel={() => setColModalOpen(false)}
        footer={null}
        width="min(720px, calc(100vw - 32px))"
        destroyOnHidden
      >
        {canWrite && (
          <Form
            form={colForm}
            layout="vertical"
            initialValues={{ chunk_size: 500, chunk_overlap: 50, rerank_enabled: false }}
            style={{ marginBottom: 16 }}
          >
            <Space wrap align="start" style={{ width: '100%' }}>
              <Form.Item name="name" label={t('知识集名称')} rules={[{ required: true, message: t('请输入名称') }]}>
                <Input placeholder={t('如：产品手册 / 客服 SOP')} style={{ width: 200 }} />
              </Form.Item>
              <Form.Item name="description" label={t('简介')}>
                <Input placeholder={t('可选描述')} style={{ width: 200 }} />
              </Form.Item>
              <Form.Item name="chunk_size" label={t('默认分块')}>
                <InputNumber min={100} max={4000} step={100} style={{ width: 100 }} />
              </Form.Item>
              <Form.Item name="chunk_overlap" label={t('重叠字数')}>
                <InputNumber min={0} max={500} step={10} style={{ width: 90 }} />
              </Form.Item>
              <Form.Item name="rerank_enabled" label={t('默认重排')} valuePropName="checked">
                <Switch />
              </Form.Item>
            </Space>
            <Button type="primary" loading={colSaving} icon={<PlusOutlined />} onClick={() => { void handleCreateCollection() }}>
              {t('新建知识集')}
            </Button>
          </Form>
        )}

        <Table
          size="small"
          rowKey="id"
          pagination={false}
          dataSource={collections}
          locale={{ emptyText: <GlassEmpty text={t('暂无知识集，所有文档默认归属未分组')} compact /> }}
          columns={[
            { title: t('名称'), dataIndex: 'name' },
            { title: t('简介'), dataIndex: 'description', ellipsis: true },
            {
              title: t('分块策略'),
              width: 130,
              render: (_, r) => `${r.chunk_size} / ${r.chunk_overlap}`,
            },
            {
              title: t('重排'),
              dataIndex: 'rerank_enabled',
              width: 80,
              render: (v: boolean) => (v ? <Tag color="purple">{t('开启')}</Tag> : <Tag>{t('关闭')}</Tag>),
            },
            { title: t('文档数'), dataIndex: 'document_count', width: 80 },
            ...(canWrite ? [{
              title: t('操作'),
              width: 80,
              render: (_: unknown, r: AiKbCollection) => (
                <Popconfirm
                  title={t('删除该知识集？（文档不会删除，仅变为未分组）')}
                  onConfirm={() => { void handleDeleteCollection(r.id) }}
                >
                  <Button type="link" danger size="small">{t('删除')}</Button>
                </Popconfirm>
              ),
            }] : []),
          ]}
        />
      </Modal>

      {/* 上传文档（文件 / URL / 纯文本） */}
      <Modal
        title={t('导入知识库文档')}
        open={uploadOpen}
        onOk={handleUpload}
        onCancel={() => setUploadOpen(false)}
        confirmLoading={uploading}
        okText={t('解析并入库')}
        destroyOnHidden
        width="min(680px, calc(100vw - 32px))"
      >
        <Tabs
          activeKey={uploadTab}
          onChange={(k) => setUploadTab(k as UploadMode)}
          items={[
            { key: 'file', label: t('文件上传 (PDF/DOCX/MD/CSV)') },
            { key: 'url', label: t('网页 URL 抓取') },
            { key: 'text', label: t('纯文本粘贴') },
          ]}
        />
        <Form form={uploadForm} layout="vertical">
          {uploadTab === 'file' && (
            <Form.Item label={t('选择文档文件（最大 10MB）')}>
              <Upload.Dragger
                accept=".pdf,.docx,.md,.markdown,.txt,.csv,.html,.htm,.json,.yaml,.yml"
                maxCount={1}
                fileList={fileList}
                beforeUpload={() => false}
                onChange={({ fileList: next }) => setFileList(next.slice(-1))}
              >
                <p className="ant-upload-drag-icon"><InboxOutlined /></p>
                <p className="ant-upload-text">{t('点击或拖拽文件到此区域')}</p>
                <p className="ant-upload-hint">
                  {t('支持 PDF、Word (.docx)、Markdown、TXT、CSV、HTML、JSON、YAML')}
                </p>
              </Upload.Dragger>
            </Form.Item>
          )}

          {uploadTab === 'url' && (
            <>
              <Form.Item
                name="url"
                label={t('网页 URL（内置 SSRF 防护，仅允许公网地址）')}
                rules={[{ required: true, message: t('请输入合法的网页 URL') }]}
              >
                <Input prefix={<GlobalOutlined />} placeholder="https://docs.example.com/guide" />
              </Form.Item>
              <Form.Item
                name="sync_interval_minutes"
                label={t('定时增量刷新（SHA-256 变更检测，内容不变不重复向量化）')}
                initialValue={0}
              >
                <Select
                  options={[
                    { value: 0, label: t('仅手动同步') },
                    { value: 60, label: t('每 1 小时自动同步') },
                    { value: 360, label: t('每 6 小时自动同步') },
                    { value: 1440, label: t('每天自动同步') },
                  ]}
                />
              </Form.Item>
            </>
          )}

          <Form.Item
            name="title"
            label={uploadTab === 'text' ? t('标题') : t('自定义标题（留空则自动提取文件名或网页标题）')}
            rules={uploadTab === 'text' ? [{ required: true, message: t('请输入文档标题') }] : undefined}
          >
            <Input placeholder={t('如：运维手册 · 数据库备份流程')} maxLength={200} />
          </Form.Item>

          {uploadTab === 'text' && (
            <Form.Item
              name="content"
              label={t('内容（纯文本粘贴，入库后自动切分向量化）')}
              rules={[{ required: true, message: t('请粘贴文档内容') }]}
            >
              <Input.TextArea rows={10} placeholder={t('粘贴文档正文…')} showCount />
            </Form.Item>
          )}

          <Space wrap size={12} style={{ width: '100%' }}>
            <Form.Item name="collection_id" label={t('所属知识集')} style={{ minWidth: 190 }}>
              <Select
                allowClear
                placeholder={t('未分组')}
                options={collections.map((c) => ({ value: c.id, label: c.name }))}
              />
            </Form.Item>
            <Form.Item name="chunk_size" label={t('分块大小（字）')}>
              <InputNumber min={100} max={4000} step={100} placeholder="500" style={{ width: 120 }} />
            </Form.Item>
            <Form.Item name="chunk_overlap" label={t('重叠字数')}>
              <InputNumber min={0} max={500} step={10} placeholder="50" style={{ width: 110 }} />
            </Form.Item>
          </Space>

          <Form.Item name="tags" label={t('标签（可选）')}>
            <Select mode="tags" placeholder={t('输入标签后回车，如：运维、SOP')} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={t('编辑文档')}
        open={editOpen}
        onOk={handleEditSave}
        onCancel={() => setEditOpen(false)}
        confirmLoading={editLoading}
        okText={t('保存并重新入库')}
        destroyOnHidden
        width={640}
      >
        <Form form={editForm} layout="vertical" style={{ marginTop: 16 }}>
          <Form.Item name="title" label={t('标题')} rules={[{ required: true, message: t('请输入文档标题') }]}>
            <Input maxLength={200} />
          </Form.Item>
          <Space wrap size={12}>
            <Form.Item name="collection_id" label={t('所属知识集')} style={{ minWidth: 190 }}>
              <Select
                allowClear
                placeholder={t('未分组')}
                options={collections.map((c) => ({ value: c.id, label: c.name }))}
              />
            </Form.Item>
            <Form.Item name="chunk_size" label={t('分块大小')}>
              <InputNumber min={100} max={4000} step={100} style={{ width: 110 }} />
            </Form.Item>
            <Form.Item name="chunk_overlap" label={t('重叠字数')}>
              <InputNumber min={0} max={500} step={10} style={{ width: 100 }} />
            </Form.Item>
          </Space>
          <Form.Item name="tags" label={t('标签')}>
            <Select mode="tags" />
          </Form.Item>
          <Form.Item
            name="content"
            label={t('内容（保存后删除旧分块并重新向量化）')}
            rules={[{ required: true, message: t('请粘贴文档内容') }]}
          >
            <Input.TextArea rows={10} showCount />
          </Form.Item>
        </Form>
      </Modal>

      <Drawer
        title={t('知识库检索测试')}
        open={searchOpen}
        onClose={() => setSearchOpen(false)}
        size="min(640px, 100vw)"
        destroyOnHidden
      >
        <Form form={searchForm} layout="vertical">
          <Form.Item name="query" label={t('查询语句')} rules={[{ required: true, message: t('请输入查询内容') }]}>
            <Input.TextArea rows={2} placeholder={t('输入一句话，检索最相关的文档分块')} />
          </Form.Item>
          <Space size={14} wrap align="start">
            <Form.Item name="mode" label={t('检索模式')} initialValue="hybrid">
              <GlassSegmented<'hybrid' | 'vector' | 'keyword'>
                size="sm"
                aria-label={t('检索模式')}
                options={[
                  { value: 'hybrid', label: t('混合召回 RRF') },
                  { value: 'vector', label: t('向量语义') },
                  { value: 'keyword', label: t('关键词') },
                ]}
              />
            </Form.Item>
            <Form.Item name="collection_id" label={t('限定知识集')}>
              <Select
                allowClear
                placeholder={t('全部知识集')}
                style={{ width: 150 }}
                options={collections.map((c) => ({ value: c.id, label: c.name }))}
              />
            </Form.Item>
            <Form.Item name="top_k" label={t('返回条数')} initialValue={5}>
              <InputNumber min={1} max={20} style={{ width: 90 }} />
            </Form.Item>
            <Form.Item name="use_reranker" label={t('Rerank 重排')} valuePropName="checked" initialValue={true}>
              <Switch />
            </Form.Item>
          </Space>
          <Form.Item>
            <GlassActionButton
              size="md"
              material="tinted"
              className="bg-blue-600 text-white dark:bg-indigo-600"
              icon={<SearchOutlined />}
              pendingLabel={t('处理中')}
              successLabel={t('已完成')}
              resetAfter={1200}
              onAction={handleSearch}
            >
              {t('检索')}
            </GlassActionButton>
          </Form.Item>
        </Form>

        {searchMeta?.reranked && (
          <Alert
            type="success"
            showIcon
            style={{ marginBottom: 12 }}
            title={t('已通过 Reranker 精排 ({{model}})', { model: searchMeta.rerank_model || 'rerank' })}
          />
        )}

        {searchMeta?.degraded && (
          <Alert
            type="warning"
            showIcon
            style={{ marginBottom: 12 }}
            title={t('已自动降级为关键词检索')}
            description={t('嵌入模型当前不可用（{{reason}}），本次已通过分词与标题关键词完成召回。', {
              reason: searchMeta.degraded_reason || t('未配置'),
            })}
          />
        )}

        {searchMeta?.terms && searchMeta.terms.length > 0 && (
          <Space size={[6, 6]} wrap style={{ marginBottom: 12 }}>
            <Typography.Text type="secondary">{t('提取检索词：')}</Typography.Text>
            {searchMeta.terms.map((term) => (
              <Tag key={term}>{term}</Tag>
            ))}
          </Space>
        )}

        {searchResults !== null && (
          searchResults.length === 0 ? (
            <GlassEmpty text={t('没有命中任何分块')} compact />
          ) : (
            <div className="ai-kb-results">
              {searchResults.map((r, idx) => {
                const key = `${r.document_id}-${r.chunk_index}-${idx}`
                const matchLabel = r.match_type === 'hybrid'
                  ? t('混合 RRF')
                  : r.match_type === 'keyword'
                    ? t('关键词')
                    : t('向量')
                const matchColor = r.match_type === 'hybrid'
                  ? 'purple'
                  : r.match_type === 'keyword'
                    ? 'gold'
                    : 'blue'
                const hasLongContent = Boolean(r.snippet && r.snippet !== r.content)
                const isExpanded = Boolean(expandedChunks[key])
                const displayedText = hasLongContent && !isExpanded ? (r.snippet ?? r.content) : r.content
                const highlightTerms = r.matched_terms ?? searchMeta?.terms
                return (
                  <div key={key} className="ai-kb-result glass-well">
                    <div className="ai-kb-result-head">
                      <span className="ai-kb-result-title">
                        <Tag color={matchColor} style={{ marginRight: 6 }}>{matchLabel}</Tag>
                        {r.title}
                        <Tag style={{ marginLeft: 8 }}>{t('分块 #{{n}}', { n: r.chunk_index })}</Tag>
                      </span>
                      <span className="ai-kb-result-score">
                        <Progress
                          type="circle"
                          size={36}
                          percent={Math.round(Math.max(0, Math.min(1, r.score)) * 100)}
                          format={(p) => `${p}`}
                        />
                      </span>
                    </div>
                    {(r.citation || (typeof r.vector_score === 'number' && r.vector_score > 0) || (typeof r.keyword_score === 'number' && r.keyword_score > 0)) && (
                      <div className="ai-kb-result-meta">
                        <Space size={[6, 4]} wrap>
                          {r.citation && <Typography.Text code>{r.citation}</Typography.Text>}
                          {typeof r.vector_score === 'number' && r.vector_score > 0 && (
                            <Tag color="blue">{t('向量 {{p}}%', { p: Math.round(r.vector_score * 100) })}</Tag>
                          )}
                          {typeof r.keyword_score === 'number' && r.keyword_score > 0 && (
                            <Tag color="gold">{t('词法 {{p}}%', { p: Math.round(r.keyword_score * 100) })}</Tag>
                          )}
                        </Space>
                      </div>
                    )}
                    <div className="ai-kb-result-content">
                      <HighlightedText text={displayedText} terms={highlightTerms} />
                    </div>
                    {hasLongContent && (
                      <Button
                        type="link"
                        size="small"
                        style={{ padding: 0, marginTop: 4 }}
                        onClick={() => setExpandedChunks((prev) => ({ ...prev, [key]: !prev[key] }))}
                      >
                        {isExpanded ? t('仅看高亮摘要') : t('展开完整分块')}
                      </Button>
                    )}
                  </div>
                )
              })}
            </div>
          )
        )}
      </Drawer>

      <Drawer
        title={viewDoc?.title || t('文档详情')}
        open={viewOpen}
        onClose={() => setViewOpen(false)}
        size="min(560px, 100vw)"
        destroyOnHidden
        loading={viewLoading}
      >
        {viewDoc && (
          <div>
            <Space wrap size={[8, 8]} style={{ marginBottom: 16 }}>
              {sourceTag(viewDoc.source_type)}
              {statusTag(viewDoc.status, viewDoc.error_msg)}
              <Tag color="geekblue" variant="filled">{t('{{n}} 个分块', { n: viewDoc.chunk_count })}</Tag>
              {viewDoc.chunk_size ? <Tag>{t('分块 {{s}}/{{o}}', { s: viewDoc.chunk_size, o: viewDoc.chunk_overlap ?? 0 })}</Tag> : null}
              {viewDoc.tags?.map((tg) => <Tag key={tg}>{tg}</Tag>)}
              {viewDoc.created_at && <span style={{ color: 'var(--text-tertiary)' }}>{formatDateTime(viewDoc.created_at)}</span>}
            </Space>
            {viewDoc.source_uri && (
              <div style={{ marginBottom: 12 }}>
                <Typography.Text type="secondary">{t('来源：')}</Typography.Text>
                <Typography.Text copyable>{viewDoc.source_uri}</Typography.Text>
              </div>
            )}
            {viewDoc.content && (
              <div style={{ marginTop: 12 }}>
                <div style={{ fontWeight: 600, marginBottom: 8, color: 'var(--text-secondary)' }}>{t('全文')}</div>
                <pre className="ai-kb-result-content">{viewDoc.content}</pre>
              </div>
            )}
            <div style={{ marginTop: 16 }}>
              <div style={{ fontWeight: 600, marginBottom: 8, color: 'var(--text-secondary)' }}>{t('分块预览')}</div>
              {viewChunks.length === 0 ? (
                <GlassEmpty text={t('该文档暂无分块（嵌入可能未完成）')} compact />
              ) : (
                viewChunks.map((c) => (
                  <div key={c.id} className="glass-well" style={{ marginBottom: 12, padding: 12 }}>
                    <div style={{ marginBottom: 8 }}>
                      <Tag>{t('分块 #{{n}}', { n: c.chunk_index })}</Tag>
                    </div>
                    <pre className="ai-kb-result-content">{c.content}</pre>
                  </div>
                ))
              )}
            </div>
          </div>
        )}
      </Drawer>
      <RagDebugDrawer
        open={debugOpen}
        onClose={() => setDebugOpen(false)}
        collections={collections}
      />
    </ListPageShell>
  )
}
