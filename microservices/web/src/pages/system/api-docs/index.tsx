import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Button, Card, Collapse, Descriptions, Empty, Input, Select, Space, Spin, Tag, Typography,
} from 'antd'
import {
  ApiOutlined, CopyOutlined, DownloadOutlined, ExportOutlined, PlayCircleOutlined,
  ReloadOutlined, SearchOutlined,
} from '@ant-design/icons'
import { message } from '@/utils/feedback'
import { getActTenantId, getToken } from '@/utils/request'

interface OpenAPISpec {
  openapi: string
  info?: { title?: string; description?: string; version?: string }
  tags?: Array<{ name: string; description?: string }>
  paths?: Record<string, Record<string, OpenAPIOperation>>
  components?: { schemas?: Record<string, unknown> }
}

interface OpenAPIOperation {
  tags?: string[]
  summary?: string
  operationId?: string
  security?: Array<Record<string, string[]>>
  parameters?: Array<{ name: string; in: string; required?: boolean; schema?: { type?: string } }>
  requestBody?: { content?: Record<string, { schema?: unknown }> }
  responses?: Record<string, { description?: string; content?: Record<string, { schema?: unknown }> }>
  'x-websocket'?: boolean
}

interface OperationRow {
  key: string
  method: string
  path: string
  tag: string
  isPublic: boolean
  isWebSocket: boolean
  op: OpenAPIOperation
}

const METHOD_COLORS: Record<string, string> = {
  get: 'blue',
  post: 'green',
  put: 'orange',
  patch: 'gold',
  delete: 'red',
}

export default function ApiDocsPage() {
  const { t } = useTranslation()
  const [spec, setSpec] = useState<OpenAPISpec | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [keyword, setKeyword] = useState('')
  const [selectedTag, setSelectedTag] = useState<string>('all')
  const [selectedMethod, setSelectedMethod] = useState<string>('all')
  const [urlOverrides, setUrlOverrides] = useState<Record<string, string>>({})
  const [bodyOverrides, setBodyOverrides] = useState<Record<string, string>>({})
  const [tryResults, setTryResults] = useState<Record<string, { status: number; elapsedMs: number; body: string }>>({})
  const [tryingKey, setTryingKey] = useState<string | null>(null)

  const fetchSpec = useCallback(async () => {
    setLoading(true)
    setError(null)
    try {
      const res = await fetch('/api/v1/openapi.json', { cache: 'no-cache' })
      if (!res.ok) {
        throw new Error(`HTTP ${res.status}`)
      }
      const data = (await res.json()) as OpenAPISpec
      setSpec(data)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void Promise.resolve().then(() => fetchSpec())
  }, [fetchSpec])

  const operations = useMemo<OperationRow[]>(() => {
    if (!spec?.paths) return []
    const rows: OperationRow[] = []
    for (const [routePath, methods] of Object.entries(spec.paths)) {
      for (const [method, op] of Object.entries(methods || {})) {
        const lower = method.toLowerCase()
        rows.push({
          key: `${lower}:${routePath}`,
          method: lower,
          path: routePath,
          tag: op.tags?.[0] || 'default',
          isPublic: !op.security || op.security.length === 0,
          isWebSocket: Boolean(op['x-websocket']),
          op,
        })
      }
    }
    return rows.sort((a, b) => (a.path === b.path ? a.method.localeCompare(b.method) : a.path.localeCompare(b.path)))
  }, [spec])

  const tagCounts = useMemo(() => {
    const counts: Record<string, number> = { all: operations.length }
    for (const row of operations) {
      counts[row.tag] = (counts[row.tag] || 0) + 1
    }
    return counts
  }, [operations])

  const tagOptions = useMemo(() => {
    const names = Object.keys(tagCounts).filter((k) => k !== 'all').sort()
    return [
      { value: 'all', label: `${t('apiDocs.allModules', '全部模块')} (${tagCounts.all || 0})` },
      ...names.map((name) => ({ value: name, label: `${name} (${tagCounts[name]})` })),
    ]
  }, [tagCounts, t])

  const filtered = useMemo(() => {
    const q = keyword.trim().toLowerCase()
    return operations.filter((row) => {
      if (selectedTag !== 'all' && row.tag !== selectedTag) return false
      if (selectedMethod !== 'all' && row.method !== selectedMethod) return false
      if (!q) return true
      return (
        row.path.toLowerCase().includes(q) ||
        row.method.includes(q) ||
        row.tag.toLowerCase().includes(q) ||
        (row.op.operationId || '').toLowerCase().includes(q)
      )
    })
  }, [operations, keyword, selectedTag, selectedMethod])

  const buildCurl = (row: OperationRow) => {
    const targetUrl = `${window.location.origin}${urlOverrides[row.key] || row.path}`
    const parts = [`curl -X ${row.method.toUpperCase()} "${targetUrl}"`]
    if (!row.isPublic) {
      parts.push('-H "Authorization: Bearer <TOKEN>"')
    }
    if (['post', 'put', 'patch'].includes(row.method)) {
      const body = (bodyOverrides[row.key] || '{}').replace(/'/g, `'\\''`)
      parts.push('-H "Content-Type: application/json"')
      parts.push(`-d '${body}'`)
    }
    return parts.join(' \\\n  ')
  }

  const handleCopyCurl = async (row: OperationRow) => {
    try {
      await navigator.clipboard.writeText(buildCurl(row))
      message.success(t('apiDocs.curlCopied', '已复制 cURL 命令'))
    } catch {
      message.error(t('apiDocs.copyFailed', '复制失败'))
    }
  }

  const handleTry = async (row: OperationRow) => {
    const targetPath = urlOverrides[row.key] || row.path
    const headers: Record<string, string> = { Accept: 'application/json' }
    const token = getToken()
    if (token && !row.isPublic) {
      headers.Authorization = `Bearer ${token}`
    }
    const actTenantId = getActTenantId()
    if (actTenantId) {
      headers['X-Act-Tenant-ID'] = String(actTenantId)
    }
    const init: RequestInit = { method: row.method.toUpperCase(), headers }
    if (['post', 'put', 'patch'].includes(row.method)) {
      const body = bodyOverrides[row.key] ?? '{}'
      if (body.trim()) {
        headers['Content-Type'] = 'application/json'
        init.body = body
      }
    }
    setTryingKey(row.key)
    const started = performance.now()
    try {
      const res = await fetch(targetPath, init)
      const text = await res.text()
      let formatted = text
      try {
        formatted = JSON.stringify(JSON.parse(text), null, 2)
      } catch {
        // keep raw response text
      }
      setTryResults((prev) => ({
        ...prev,
        [row.key]: { status: res.status, elapsedMs: Math.round(performance.now() - started), body: formatted },
      }))
    } catch (err) {
      setTryResults((prev) => ({
        ...prev,
        [row.key]: {
          status: 0,
          elapsedMs: Math.round(performance.now() - started),
          body: err instanceof Error ? err.message : String(err),
        },
      }))
    } finally {
      setTryingKey(null)
    }
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <Card
        title={
          <Space>
            <ApiOutlined />
            <span>{spec?.info?.title || t('apiDocs.title', '全平台 OpenAPI 文档')}</span>
            {spec?.openapi && <Tag color="blue">OpenAPI {spec.openapi}</Tag>}
            {spec?.info?.version && <Tag>v{spec.info.version}</Tag>}
          </Space>
        }
        extra={
          <Space wrap>
            <Button icon={<ReloadOutlined />} onClick={() => void fetchSpec()} loading={loading}>
              {t('common.refresh', '刷新')}
            </Button>
            <Button icon={<DownloadOutlined />} href="/api/v1/openapi.json" target="_blank">
              openapi.json
            </Button>
            <Button type="primary" icon={<ExportOutlined />} href="/api/v1/docs" target="_blank">
              {t('apiDocs.standaloneDocs', '独立文档页')}
            </Button>
          </Space>
        }
      >
        <Space wrap style={{ width: '100%', marginBottom: 16 }}>
          <Input
            allowClear
            prefix={<SearchOutlined />}
            placeholder={t('apiDocs.searchPlaceholder', '搜索路径 / OperationId / 模块...')}
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            style={{ width: 320 }}
          />
          <Select value={selectedTag} onChange={setSelectedTag} options={tagOptions} style={{ width: 220 }} />
          <Select
            value={selectedMethod}
            onChange={setSelectedMethod}
            style={{ width: 140 }}
            options={[
              { value: 'all', label: t('apiDocs.allMethods', '全部方法') },
              { value: 'get', label: 'GET' },
              { value: 'post', label: 'POST' },
              { value: 'put', label: 'PUT' },
              { value: 'patch', label: 'PATCH' },
              { value: 'delete', label: 'DELETE' },
            ]}
          />
          <Typography.Text type="secondary">
            {t('apiDocs.matchCount', '共 {{count}} / {{total}} 条接口', {
              count: filtered.length,
              total: operations.length,
            })}
          </Typography.Text>
        </Space>

        {loading && !spec ? (
          <div style={{ textAlign: 'center', padding: 48 }}>
            <Spin />
          </div>
        ) : error ? (
          <Empty description={`${t('apiDocs.loadFailed', '加载 OpenAPI 失败')}: ${error}`} />
        ) : filtered.length === 0 ? (
          <Empty description={t('common.noData', '暂无匹配接口')} />
        ) : (
          <Collapse
            accordion
            items={filtered.slice(0, 200).map((row) => {
              const res = tryResults[row.key]
              const hasBody = ['post', 'put', 'patch'].includes(row.method)
              return {
                key: row.key,
                label: (
                  <Space wrap style={{ width: '100%' }}>
                    <Tag color={METHOD_COLORS[row.method] || 'default'} style={{ minWidth: 62, textAlign: 'center', fontWeight: 600 }}>
                      {row.method.toUpperCase()}
                    </Tag>
                    <Typography.Text code style={{ fontSize: 13 }}>
                      {row.path}
                    </Typography.Text>
                    <Tag>{row.tag}</Tag>
                    {row.isPublic && <Tag color="cyan">{t('apiDocs.public', '公开')}</Tag>}
                    {row.isWebSocket && <Tag color="purple">WebSocket</Tag>}
                  </Space>
                ),
                children: (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
                    <Descriptions size="small" column={2} bordered>
                      <Descriptions.Item label="OperationId">{row.op.operationId || '-'}</Descriptions.Item>
                      <Descriptions.Item label={t('apiDocs.auth', '认证方式')}>
                        {row.isPublic ? t('apiDocs.noAuth', '免鉴权') : 'Bearer JWT'}
                      </Descriptions.Item>
                      {row.op.parameters && row.op.parameters.length > 0 && (
                        <Descriptions.Item label={t('apiDocs.params', '参数')} span={2}>
                          <Space wrap>
                            {row.op.parameters.map((p) => (
                              <Tag key={`${p.in}:${p.name}`}>
                                {p.in}:{p.name} ({p.schema?.type || 'string'}){p.required ? ' *' : ''}
                              </Tag>
                            ))}
                          </Space>
                        </Descriptions.Item>
                      )}
                    </Descriptions>

                    <Space.Compact style={{ width: '100%' }}>
                      <Input
                        value={urlOverrides[row.key] ?? row.path}
                        onChange={(e) => setUrlOverrides((prev) => ({ ...prev, [row.key]: e.target.value }))}
                        placeholder={row.path}
                      />
                      <Button icon={<CopyOutlined />} onClick={() => void handleCopyCurl(row)}>
                        cURL
                      </Button>
                      {!row.isWebSocket && (
                        <Button
                          type="primary"
                          icon={<PlayCircleOutlined />}
                          loading={tryingKey === row.key}
                          onClick={() => void handleTry(row)}
                        >
                          {t('apiDocs.tryIt', '在线调试')}
                        </Button>
                      )}
                    </Space.Compact>

                    {hasBody && (
                      <Input.TextArea
                        rows={4}
                        value={bodyOverrides[row.key] ?? '{}'}
                        onChange={(e) => setBodyOverrides((prev) => ({ ...prev, [row.key]: e.target.value }))}
                        placeholder='{"key": "value"}'
                        style={{ fontFamily: 'ui-monospace, SFMono-Regular, Menlo, monospace', fontSize: 12 }}
                      />
                    )}

                    {res && (
                      <div>
                        <Space style={{ marginBottom: 6 }}>
                          <Tag color={res.status >= 200 && res.status < 300 ? 'green' : 'red'}>
                            HTTP {res.status || 'ERR'}
                          </Tag>
                          <Typography.Text type="secondary">{res.elapsedMs} ms</Typography.Text>
                        </Space>
                        <pre
                          style={{
                            margin: 0,
                            padding: 12,
                            borderRadius: 6,
                            background: 'var(--ant-color-fill-quaternary)',
                            maxHeight: 320,
                            overflow: 'auto',
                            fontSize: 12,
                          }}
                        >
                          {res.body}
                        </pre>
                      </div>
                    )}
                  </div>
                ),
              }
            })}
          />
        )}
      </Card>
    </div>
  )
}
