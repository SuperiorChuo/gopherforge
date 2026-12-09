import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Table, Button, Space, Tag, Form, Grid, Input, Select,
  Row, Col, Tooltip,
} from 'antd'
import { message } from '@/utils/feedback'
import {
  PlusOutlined, SearchOutlined, ReloadOutlined,
  EditOutlined, DeleteOutlined, ArrowsAltOutlined, ShrinkOutlined,
  SafetyOutlined, MenuOutlined,
} from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import type { Permission, MenuItem } from '@/types'
import * as PermAPI from '@/api/system/permission'
import * as MenuAPI from '@/api/system/menu'
import EntityFormModal from '@/components/common/EntityFormModal'
import ListFilterForm from '@/components/common/ListFilterForm'
import ListPageShell from '@/components/common/ListPageShell'
import TableRowActions from '@/components/common/TableRowActions'
import TableToolbar from '@/components/common/TableToolbar'
import GlassEmpty from '@/components/common/GlassEmpty'
import GlassSegmented from '@/components/common/GlassSegmented'
import { useUrlParams } from '@/hooks/useUrlParams'
import { usePermission } from '@/hooks/usePermission'
import { useConfirmAction } from '@/hooks/useConfirmAction'
import { useCrudModal } from '@/hooks/useCrudModal'
import { useTableQuery } from '@/hooks/useTableQuery'
import { useTreeQuery } from '@/hooks/useTreeQuery'

interface SearchParams {
  keyword?: string
  page: number
  page_size: number
}

const typeLabels: Record<number, string> = { 1: '菜单', 2: '按钮', 3: 'API' }
const typeColors: Record<number, string> = { 1: 'blue', 2: 'green', 3: 'orange' }
const methodColors: Record<string, string> = { GET: 'blue', POST: 'green', PUT: 'orange', DELETE: 'red' }

interface PermRow {
  key: string
  id: number
  parent_id?: number
  name: string
  code: string
  type: number
  path?: string
  method?: string
  description?: string
  created_at?: string
  isMenu: boolean
  children?: PermRow[]
}

const UNASSIGNED_MENU_KEY = 'menu-unassigned'

function permPrefix(code: string): string | null {
  const idx = code.lastIndexOf(':')
  if (idx <= 0) return null
  const suffix = code.slice(idx + 1)
  if (!['list', 'read', 'view', 'access'].includes(suffix)) return null
  return code.slice(0, idx)
}

function buildPermTree(menus: MenuItem[], allPerms: Permission[]): PermRow[] {
  const allFlat: Permission[] = []
  const permByCode = new Map<string, Permission[]>()
  const permByPrefix = new Map<string, Permission[]>()

  // 递归展平：后端 /permissions/tree 返回带 children 的嵌套树，展平建索引并保留 parent_id / children。
  const flatten = (list: Permission[]) => {
    for (const p of list) {
      allFlat.push(p)
      if (p.code) {
        const byCode = permByCode.get(p.code) ?? []
        byCode.push(p)
        permByCode.set(p.code, byCode)
        const idx = p.code.lastIndexOf(':')
        if (idx > 0) {
          const prefix = p.code.slice(0, idx)
          const byPrefix = permByPrefix.get(prefix) ?? []
          byPrefix.push(p)
          permByPrefix.set(prefix, byPrefix)
        }
      }
      if (p.children?.length) flatten(p.children)
    }
  }
  flatten(allPerms)

  const usedPermIds = new Set<number>()
  const menuPermsMap = new Map<number, Permission[]>()

  // Pass 1：先按菜单精确 permission 码认领，避免多个菜单共用或前缀抢占造成重复 key。
  const claimExact = (ms: MenuItem[]) => {
    for (const m of ms) {
      const code = (m.permission || '').trim()
      if (code) {
        const matched = (permByCode.get(code) ?? []).filter((p) => !usedPermIds.has(p.id))
        if (matched.length) {
          for (const p of matched) usedPermIds.add(p.id)
          menuPermsMap.set(m.id, matched)
        }
      }
      if (m.children?.length) claimExact(m.children)
    }
  }
  claimExact(menus)

  // Pass 2：再按同资源前缀（如 system:user:list → system:user:*）认领同页按钮/API 权限。
  const claimSiblings = (ms: MenuItem[]) => {
    for (const m of ms) {
      const code = (m.permission || '').trim()
      const prefix = code ? permPrefix(code) : null
      if (prefix) {
        const siblings = (permByPrefix.get(prefix) ?? []).filter((p) => !usedPermIds.has(p.id))
        if (siblings.length) {
          const list = menuPermsMap.get(m.id) ?? []
          for (const p of siblings) {
            usedPermIds.add(p.id)
            list.push(p)
          }
          menuPermsMap.set(m.id, list)
        }
      }
      if (m.children?.length) claimSiblings(m.children)
    }
  }
  claimSiblings(menus)

  const toPermRow = (p: Permission, includeUnclaimedChildren: boolean): PermRow => {
    const nested: PermRow[] = []
    if (includeUnclaimedChildren && p.children?.length) {
      for (const child of p.children) {
        if (!usedPermIds.has(child.id)) {
          usedPermIds.add(child.id)
          nested.push(toPermRow(child, true))
        }
      }
    }
    const row: PermRow = {
      key: `perm-${p.id}`,
      id: p.id,
      parent_id: p.parent_id,
      name: p.name,
      code: p.code,
      type: p.type,
      path: p.path,
      method: p.method,
      description: p.description,
      created_at: p.created_at,
      isMenu: false,
    }
    if (nested.length > 0) row.children = nested
    return row
  }

  const walk = (ms: MenuItem[]): PermRow[] =>
    ms.map((m) => {
      const attached = (menuPermsMap.get(m.id) ?? []).map((p) => toPermRow(p, true))
      const childMenus = m.children?.length ? walk(m.children) : []
      const children = [...attached, ...childMenus]
      const row: PermRow = {
        key: `menu-${m.id}`,
        id: m.id,
        name: m.title || m.name,
        code: m.path || '',
        type: 1,
        path: m.path,
        description: m.permission || '',
        isMenu: true,
      }
      if (children.length > 0) row.children = children
      return row
    })

  const result = walk(menus)

  // Pass 3：兜底挂载未绑定任何菜单的权限，确保 100% 权限在树形视图可见且 key 唯一。
  const unassigned = allFlat
    .filter((p) => !usedPermIds.has(p.id))
    .map((p) => {
      usedPermIds.add(p.id)
      return toPermRow(p, false)
    })

  if (unassigned.length > 0) {
    result.push({
      key: UNASSIGNED_MENU_KEY,
      id: 0,
      name: '未绑定菜单的权限',
      code: '',
      type: 1,
      isMenu: true,
      children: unassigned,
    })
  }

  return result
}

function countTree(nodes: PermRow[]): number {
  return nodes.reduce((acc, n) => acc + 1 + (n.children ? countTree(n.children) : 0), 0)
}

function collectExpandableKeys(nodes: PermRow[]): string[] {
  const keys: string[] = []
  for (const n of nodes) {
    if (n.children?.length) {
      keys.push(n.key, ...collectExpandableKeys(n.children))
    }
  }
  return keys
}

export default function PermissionPage() {
  const [view, setView] = useState<'tree' | 'list'>('tree')
  const [params, setParams] = useUrlParams<SearchParams>({ page: 1, page_size: 10 })
  const editModal = useCrudModal<Permission>()
  const [submitting, setSubmitting] = useState(false)
  const [expandedKeys, setExpandedKeys] = useState<readonly React.Key[]>([])
  const [form] = Form.useForm()
  const [searchForm] = Form.useForm()
  const { t } = useTranslation()
  const { hasPerm } = usePermission()
  const screens = Grid.useBreakpoint()
  const compactActions = !screens.md

  const fetchList = useCallback((p: SearchParams) => PermAPI.getPermissionList(p), [])
  const onListError = useCallback(() => message.error(t('获取权限列表失败')), [t])
  const { list, total, loading, reload } = useTableQuery({
    params,
    fetcher: fetchList,
    onError: onListError,
    enabled: view === 'list',
  })

  const fetchTree = useCallback(async () => {
    const [menuTree, permTree] = await Promise.all([
      MenuAPI.getMenuTree(),
      PermAPI.getPermissionTree(),
    ])
    const combined = buildPermTree(menuTree ?? [], permTree ?? [])
    // 节点过多时默认仅展示顶层模块（避免一次展开数百行导致首屏过长与合成开销），可按需点「全部展开」
    setExpandedKeys(countTree(combined) > 30 ? [] : collectExpandableKeys(combined))
    return combined
  }, [])
  const onTreeError = useCallback(() => message.error(t('获取权限树失败')), [t])
  const { tree, loading: treeLoading, reload: reloadTree } = useTreeQuery({
    fetcher: fetchTree,
    onError: onTreeError,
  })

  const refresh = () => {
    void reloadTree()
    if (view === 'list') void reload()
  }

  const handleSearch = (values: { keyword?: string }) => {
    setView('list')
    setParams({ ...params, page: 1, ...values })
  }

  const handleReset = () => {
    searchForm.resetFields()
    setParams({ page: 1, page_size: 10 })
  }

  const openCreate = () => {
    form.resetFields()
    editModal.openCreate()
  }

  const openEdit = (record: Permission) => {
    editModal.openEdit(record)
    form.setFieldsValue({
      name: record.name,
      code: record.code,
      type: record.type,
      path: record.path ?? undefined,
      method: record.method ?? undefined,
      parent_id: record.parent_id === 0 ? undefined : record.parent_id,
      description: record.description,
    })
  }

  const confirmAction = useConfirmAction()
  const handleDelete = (id: number) => {
    void confirmAction.run({
      action: () => PermAPI.deletePermission(id),
      onSuccess: () => {
        message.success(t('删除成功'))
        refresh()
      },
      onError: () => message.error(t('删除失败')),
    })
  }

  const handleSubmit = async () => {
    const values = await form.validateFields().catch(() => null)
    if (!values) return
    setSubmitting(true)
    try {
      const payload = { ...values, parent_id: values.parent_id ?? 0 }
      if (editModal.record) {
        await PermAPI.updatePermission(editModal.record.id, payload)
        message.success(t('更新成功'))
      } else {
        await PermAPI.createPermission(payload)
        message.success(t('创建成功'))
      }
      editModal.close()
      refresh()
    } catch {
      message.error(t('操作失败'))
    } finally {
      setSubmitting(false)
    }
  }

  const columns: ColumnsType<PermRow> = [
    {
      title: t('名称'),
      dataIndex: 'name',
      width: 220,
      ellipsis: true,
      render: (v: string, record: PermRow) => (
        <span className="menu-title-cell">
          {record.isMenu ? <MenuOutlined className="tree-title-icon" /> : <SafetyOutlined className="tree-title-icon" />}
          <span className="menu-title-text" style={{ paddingLeft: record.isMenu ? 0 : 8 }}>
            {record.key === UNASSIGNED_MENU_KEY ? t('未绑定菜单的权限') : v}
          </span>
        </span>
      ),
    },
    {
      title: t('编码'),
      dataIndex: 'code',
      width: 200,
      responsive: ['sm'],
      render: (v: string, record: PermRow) =>
        record.isMenu ? <span className="cell-dim cell-mono">{v}</span> : <Tag variant="filled" className="cell-mono list-code-tag">{v}</Tag>,
    },
    {
      title: t('路径'),
      dataIndex: 'path',
      width: 200,
      ellipsis: true,
      responsive: ['md'],
      render: (v: string) => v ? <code className="cell-dim" style={{ fontSize: 11 }}>{v}</code> : <span className="cell-dim">--</span>,
    },
    {
      title: 'Method',
      dataIndex: 'method',
      width: 75,
      render: (v: string) => v ? <Tag variant="filled" color={methodColors[v]}>{v}</Tag> : <span className="cell-dim">--</span>,
    },
    {
      title: t('类型'),
      dataIndex: 'type',
      width: 70,
      render: (v: number, record: PermRow) =>
        record.isMenu
          ? <Tag variant="filled" color="blue">{t('菜单')}</Tag>
          : <Tag variant="filled" color={typeColors[v]}>{typeLabels[v] ? (typeLabels[v] === 'API' ? 'API' : t(typeLabels[v])) : v}</Tag>,
    },
    {
      title: t('操作'),
      width: compactActions ? 48 : 96,
      fixed: 'right',
      align: 'center',
      render: (_: unknown, record: PermRow) =>
        record.isMenu ? null : (
          <TableRowActions
            menuOnly={compactActions}
            maxInline={2}
            ariaLabel={t('更多操作：{{name}}', { name: record.name })}
            actions={[
              {
                key: 'edit',
                label: t('编辑'),
                icon: <EditOutlined />,
                show: hasPerm('system:permission:update'),
                onClick: () => openEdit(record as unknown as Permission),
              },
              {
                key: 'delete',
                label: t('删除'),
                icon: <DeleteOutlined />,
                danger: true,
                show: hasPerm('system:permission:delete'),
                confirm: t('确认删除该权限?'),
                onClick: () => handleDelete(record.id),
              },
            ]}
          />
        ),
    },
  ]

  const isTree = view === 'tree'
  const treeTotal = useMemo(() => countTree(tree), [tree])
  const listRows = useMemo(
    () => list.map((p) => ({ ...p, key: `perm-${p.id}`, isMenu: false } as PermRow)),
    [list],
  )

  return (
    <>
      <ListPageShell
        className="permission-page"
        filter={(
          <ListFilterForm
            form={searchForm}
            onFinish={handleSearch}
            initialValues={params}
          >
          <Form.Item name="keyword">
            <Input placeholder={t('搜索名称 / 编码')} prefix={<SearchOutlined />} allowClear style={{ width: 260 }} />
          </Form.Item>
          <Form.Item className="list-filter-actions">
            <Space>
              <Button type="primary" htmlType="submit" icon={<SearchOutlined />}>{t('查询')}</Button>
              <Button icon={<ReloadOutlined />} onClick={handleReset}>{t('重置')}</Button>
            </Space>
          </Form.Item>
          <Form.Item className="menu-view-switch">
            <GlassSegmented
              size="sm"
              aria-label={t('权限结构')}
              value={view}
              onChange={(v) => setView(v as 'tree' | 'list')}
              options={[
                { label: t('树形'), value: 'tree' },
                { label: t('列表'), value: 'list' },
              ]}
            />
          </Form.Item>
          </ListFilterForm>
        )}
        toolbar={(
          <TableToolbar
          title="权限结构"
          total={isTree ? treeTotal : total}
          extra={
            <Space wrap>
              {isTree && (
                <>
                  <Tooltip title={t('全部展开')}>
                    <Button aria-label={t('全部展开')} icon={<ArrowsAltOutlined />} onClick={() => setExpandedKeys(collectExpandableKeys(tree))} />
                  </Tooltip>
                  <Tooltip title={t('全部收起')}>
                    <Button aria-label={t('全部收起')} icon={<ShrinkOutlined />} onClick={() => setExpandedKeys([])} />
                  </Tooltip>
                </>
              )}
              <Button icon={<ReloadOutlined />} onClick={refresh}>{t('刷新')}</Button>
              {hasPerm('system:permission:create') && (
                <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>{t('新增权限')}</Button>
              )}
            </Space>
          }
          />
        )}
      >
        <Table
          rowKey="key"
          className="list-table"
          columns={columns}
          dataSource={isTree ? tree : listRows}
          loading={view === 'tree' ? treeLoading : loading}
          scroll={{ x: 'max-content' }}
          locale={{ emptyText: <GlassEmpty text="暂无权限" compact /> }}
          expandable={isTree ? { expandedRowKeys: expandedKeys, onExpandedRowsChange: setExpandedKeys, rowExpandable: (r: PermRow) => (r.children?.length ?? 0) > 0 } : undefined}
          pagination={
            isTree
              ? false
              : {
                  total,
                  current: params.page,
                  pageSize: params.page_size,
                  showSizeChanger: true,
                  showQuickJumper: true,
                  showTotal: (n) => t('共 {{n}} 条', { n }),
                  onChange: (page, page_size) => setParams({ ...params, page, page_size }),
                }
          }
        />
      </ListPageShell>

      <EntityFormModal
        title={editModal.record ? t('编辑权限') : t('新增权限')}
        open={editModal.open}
        form={form}
        onClose={editModal.close}
        onSubmit={handleSubmit}
        submitting={submitting}
        width={560}
        formProps={{ style: { marginTop: 16 } }}
      >
          <Row gutter={16}>
            <Col xs={24} sm={12}>
              <Form.Item name="name" label={t('名称')} rules={[{ required: true, message: t('请输入名称') }]}>
                <Input />
              </Form.Item>
            </Col>
            <Col xs={24} sm={12}>
              <Form.Item name="code" label={t('编码')} rules={[{ required: true, message: t('请输入编码') }]}>
                <Input />
              </Form.Item>
            </Col>
          </Row>
          <Row gutter={16}>
            <Col xs={24} sm={12}>
              <Form.Item name="type" label={t('类型')} initialValue={1}>
                <Select>
                  <Select.Option value={1}>{t('菜单')}</Select.Option>
                  <Select.Option value={2}>{t('按钮')}</Select.Option>
                  <Select.Option value={3}>API</Select.Option>
                </Select>
              </Form.Item>
            </Col>
            <Col xs={24} sm={12}>
              <Form.Item name="method" label="Method">
                <Select allowClear placeholder={t('API 权限选填')}>
                  <Select.Option value="GET">GET</Select.Option>
                  <Select.Option value="POST">POST</Select.Option>
                  <Select.Option value="PUT">PUT</Select.Option>
                  <Select.Option value="DELETE">DELETE</Select.Option>
                </Select>
              </Form.Item>
            </Col>
          </Row>
          <Form.Item name="path" label={t('路径')}>
            <Input placeholder={t('API 路径或路由 path')} />
          </Form.Item>
          <Form.Item name="description" label={t('描述')}>
            <Input.TextArea rows={2} />
          </Form.Item>
      </EntityFormModal>
    </>
  )
}
