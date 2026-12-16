import { useEffect, useMemo, useState } from 'react'
import {
  Button,
  Card,
  Checkbox,
  DatePicker,
  Form,
  Input,
  InputNumber,
  Radio,
  Select,
  Space,
  Upload,
} from 'antd'
import { DeleteOutlined, PlusOutlined, UploadOutlined } from '@ant-design/icons'
import { FluidToggle } from '@/components/dinggao'
import i18n from '@/i18n/init'
import request from '@/utils/request'
import { message } from '@/utils/feedback'
import { useUserNameMap } from '@/hooks/useUserNameMap'
import { getDepartmentTree } from '@/api/system/department'
import type { BpmFormField, BpmFormSchema } from '@/api/bpm'
import type { Department } from '@/types'
import { isFieldVisible } from './bpmFormUtils'

type UploadedFileItem = { name: string; url: string; size?: number }

function flattenDepts(nodes: Department[], prefix = ''): Array<{ value: number; label: string }> {
  const out: Array<{ value: number; label: string }> = []
  for (const d of nodes) {
    const label = prefix ? `${prefix} / ${d.name}` : d.name
    out.push({ value: d.id, label })
    if (d.children?.length) {
      out.push(...flattenDepts(d.children, label))
    }
  }
  return out
}

function BpmFileField({
  value = [],
  onChange,
  disabled,
}: {
  value?: UploadedFileItem[]
  onChange?: (next: UploadedFileItem[]) => void
  disabled?: boolean
}) {
  const [uploading, setUploading] = useState(false)
  const items = Array.isArray(value) ? value : []

  const handleUpload = async (file: File) => {
    setUploading(true)
    try {
      const fd = new FormData()
      fd.append('file', file)
      const res = (await request.post('/api/v1/files/upload', fd, {
        headers: { 'Content-Type': 'multipart/form-data' },
      })) as { url?: string; file_url?: string; path?: string; name?: string }
      const url = res?.url || res?.file_url || res?.path
      if (!url) throw new Error(i18n.t('上传响应缺少文件地址'))
      onChange?.([...items, { name: res?.name || file.name, url, size: file.size }])
      message.success(i18n.t('附件已上传'))
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : i18n.t('附件上传失败'))
    } finally {
      setUploading(false)
    }
    return false
  }

  return (
    <Space direction="vertical" size={6} style={{ width: '100%' }}>
      {!disabled && (
        <Upload showUploadList={false} beforeUpload={(f) => handleUpload(f as unknown as File)}>
          <Button size="small" icon={<UploadOutlined />} loading={uploading}>
            {i18n.t('上传附件')}
          </Button>
        </Upload>
      )}
      {items.length > 0 && (
        <Space wrap size={6}>
          {items.map((item, idx) => (
            <Space key={`${item.url}-${idx}`} size={4} style={{ padding: '2px 8px', borderRadius: 6, background: 'rgba(148,163,184,0.12)' }}>
              <a href={item.url} target="_blank" rel="noreferrer" style={{ fontSize: 12 }}>
                {item.name}
              </a>
              {!disabled && (
                <Button
                  type="text"
                  size="small"
                  danger
                  icon={<DeleteOutlined />}
                  onClick={() => onChange?.(items.filter((_, i) => i !== idx))}
                />
              )}
            </Space>
          ))}
        </Space>
      )}
    </Space>
  )
}

function BpmSubtableField({
  field,
  value = [],
  onChange,
  disabled,
}: {
  field: BpmFormField
  value?: Array<Record<string, unknown>>
  onChange?: (next: Array<Record<string, unknown>>) => void
  disabled?: boolean
}) {
  const rows = Array.isArray(value) ? value : []
  const cols = field.columns ?? []

  const updateCell = (rowIdx: number, colKey: string, nextVal: unknown) => {
    const next = rows.map((r, i) => (i === rowIdx ? { ...r, [colKey]: nextVal } : r))
    onChange?.(next)
  }

  return (
    <Space direction="vertical" size={8} style={{ width: '100%' }}>
      {rows.map((row, rIdx) => (
        <Card
          key={rIdx}
          size="small"
          title={`${field.label} #${rIdx + 1}`}
          extra={
            !disabled ? (
              <Button
                type="text"
                size="small"
                danger
                icon={<DeleteOutlined />}
                onClick={() => onChange?.(rows.filter((_, i) => i !== rIdx))}
              />
            ) : null
          }
        >
          <Space wrap style={{ width: '100%' }} size={8}>
            {cols.map((col) => (
              <div key={col.key} style={{ minWidth: 160, flex: '1 1 160px' }}>
                <div style={{ fontSize: 12, opacity: 0.7, marginBottom: 4 }}>{col.label}</div>
                {col.type === 'number' || col.type === 'amount' ? (
                  <InputNumber
                    style={{ width: '100%' }}
                    disabled={disabled}
                    value={typeof row[col.key] === 'number' ? (row[col.key] as number) : undefined}
                    onChange={(v) => updateCell(rIdx, col.key, v)}
                  />
                ) : col.type === 'select' ? (
                  <Select
                    style={{ width: '100%' }}
                    disabled={disabled}
                    value={row[col.key] as string | undefined}
                    options={(col.options ?? []).map((o) => ({ value: o, label: o }))}
                    onChange={(v) => updateCell(rIdx, col.key, v)}
                  />
                ) : (
                  <Input
                    disabled={disabled}
                    value={String(row[col.key] ?? '')}
                    onChange={(e) => updateCell(rIdx, col.key, e.target.value)}
                  />
                )}
              </div>
            ))}
          </Space>
        </Card>
      ))}
      {!disabled && (
        <Button
          type="dashed"
          size="small"
          icon={<PlusOutlined />}
          onClick={() => onChange?.([...rows, {}])}
        >
          {i18n.t('添加明细行')}
        </Button>
      )}
    </Space>
  )
}

export default function BpmDynamicForm({
  schema,
  fieldPerms,
  onlyEditable = false,
}: {
  schema?: BpmFormSchema | null
  fieldPerms?: Record<string, 'hidden' | 'readonly' | 'editable'>
  onlyEditable?: boolean
}) {
  const form = Form.useFormInstance()
  const watchedValues = Form.useWatch([], form) as Record<string, unknown> | undefined
  const userMap = useUserNameMap()
  const [deptOptions, setDeptOptions] = useState<Array<{ value: number; label: string }>>([])

  const hasDeptField = useMemo(
    () => (schema?.fields ?? []).some((f) => f.type === 'dept'),
    [schema],
  )

  useEffect(() => {
    if (!hasDeptField) return
    getDepartmentTree()
      .then((tree) => setDeptOptions(flattenDepts(tree ?? [])))
      .catch(() => {})
  }, [hasDeptField])

  const userOptions = useMemo(
    () => Object.entries(userMap).map(([id, name]) => ({ value: Number(id), label: name })),
    [userMap],
  )

  const renderControl = (f: BpmFormField, disabled: boolean) => {
    switch (f.type) {
      case 'textarea':
        return <Input.TextArea rows={f.rows || 3} placeholder={f.placeholder} maxLength={4000} disabled={disabled} />
      case 'number':
        return <InputNumber style={{ width: '100%' }} min={f.min} max={f.max} placeholder={f.placeholder} disabled={disabled} />
      case 'amount':
        return (
          <InputNumber
            style={{ width: '100%' }}
            min={f.min !== undefined ? f.min / 100 : 0}
            max={f.max !== undefined ? f.max / 100 : undefined}
            precision={2}
            addonAfter={i18n.t('元')}
            placeholder={f.placeholder}
            disabled={disabled}
          />
        )
      case 'select':
        return (
          <Select
            allowClear={!f.required}
            disabled={disabled}
            placeholder={f.placeholder || i18n.t('请选择')}
            options={(f.options ?? []).map((o) => ({ value: o, label: o }))}
          />
        )
      case 'radio':
        return <Radio.Group disabled={disabled} options={(f.options ?? []).map((o) => ({ value: o, label: o }))} />
      case 'checkbox':
        return <Checkbox.Group disabled={disabled} options={(f.options ?? []).map((o) => ({ value: o, label: o }))} />
      case 'date':
        return <DatePicker style={{ width: '100%' }} placeholder={f.placeholder} disabled={disabled} />
      case 'datetime':
        return <DatePicker showTime style={{ width: '100%' }} placeholder={f.placeholder} disabled={disabled} />
      case 'switch':
        return <FluidToggle size="md" ariaLabel={f.label} disabled={disabled} />
      case 'user':
        return (
          <Select
            showSearch
            allowClear={!f.required}
            disabled={disabled}
            optionFilterProp="label"
            placeholder={f.placeholder || i18n.t('请选择人员')}
            options={userOptions}
          />
        )
      case 'dept':
        return (
          <Select
            showSearch
            allowClear={!f.required}
            disabled={disabled}
            optionFilterProp="label"
            placeholder={f.placeholder || i18n.t('请选择部门')}
            options={deptOptions}
          />
        )
      case 'file':
        return <BpmFileField disabled={disabled} />
      case 'subtable':
        return <BpmSubtableField field={f} disabled={disabled} />
      default:
        return <Input placeholder={f.placeholder} maxLength={4000} disabled={disabled} />
    }
  }

  return (
    <>
      {(schema?.fields ?? []).map((f) => {
        const perm = fieldPerms?.[f.key]
        if (perm === 'hidden') return null
        if (onlyEditable && perm !== 'editable') return null
        if (!isFieldVisible(f.visibleWhen, watchedValues)) return null
        const disabled = perm === 'readonly'
        return (
          <Form.Item
            key={f.key}
            name={f.key}
            label={f.label}
            valuePropName={f.type === 'switch' ? 'checked' : 'value'}
            rules={f.required && !disabled ? [{ required: true, message: i18n.t('请填写{{label}}', { label: f.label }) }] : undefined}
          >
            {renderControl(f, disabled)}
          </Form.Item>
        )
      })}
    </>
  )
}
