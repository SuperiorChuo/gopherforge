import { useTranslation } from 'react-i18next'
import { Alert, Button, Card, Input, Select, Space, Switch, Typography } from 'antd'
import { ArrowDownOutlined, ArrowUpOutlined, DeleteOutlined, PlusOutlined } from '@ant-design/icons'
import { BPM_FORM_FIELD_TYPE_META, type BpmFormField, type BpmFormSchema } from '@/api/bpm'

const { Text } = Typography

export default function FormSchemaEditor({
  value,
  readOnly,
  onChange,
}: {
  value: BpmFormSchema | null
  readOnly: boolean
  onChange: (next: BpmFormSchema | null) => void
}) {
  const { t } = useTranslation()
  const fields = value?.fields ?? []
  const commit = (next: BpmFormField[]) => {
    onChange(next.length ? { version: value?.version ?? 1, fields: next } : null)
  }
  const patch = (i: number, p: Partial<BpmFormField>) => {
    commit(fields.map((f, idx) => (idx === i ? { ...f, ...p } : f)))
  }
  const move = (i: number, dir: -1 | 1) => {
    const j = i + dir
    if (j < 0 || j >= fields.length) return
    const next = [...fields]
    ;[next[i], next[j]] = [next[j], next[i]]
    commit(next)
  }

  return (
    <Space orientation="vertical" size={12} style={{ width: '100%' }}>
      <Alert
        type="info"
        showIcon
        title={t('配置发起表单后，本流程可在「发起申请」页零代码发起；发布时字段声明自动同步给条件分支求值。金额字段按分存储、元录入。')}
      />
      {fields.map((f, i) => (
        <Card key={i} size="small">
          <Space orientation="vertical" size={8} style={{ width: '100%' }}>
            <Space.Compact block>
              <Input
                style={{ width: '38%' }}
                className="cell-mono"
                disabled={readOnly}
                placeholder={t('key（如 amount_cents）')}
                value={f.key}
                maxLength={64}
                onChange={(e) => patch(i, { key: e.target.value.trim() })}
              />
              <Input
                style={{ width: '32%' }}
                disabled={readOnly}
                placeholder={t('显示名')}
                value={f.label}
                maxLength={64}
                onChange={(e) => patch(i, { label: e.target.value })}
              />
              <Select
                style={{ width: '30%' }}
                disabled={readOnly}
                value={f.type}
                options={Object.entries(BPM_FORM_FIELD_TYPE_META).map(([v, l]) => ({
                  value: v,
                  label: t(l),
                }))}
                onChange={(v) => patch(i, { type: v as BpmFormField['type'] })}
              />
            </Space.Compact>
            {(f.type === 'select' || f.type === 'radio' || f.type === 'checkbox') && (
              <Select
                mode="tags"
                style={{ width: '100%' }}
                disabled={readOnly}
                placeholder={t('输入选项后回车，可多个')}
                value={f.options ?? []}
                open={false}
                tokenSeparators={[',', '，']}
                onChange={(v: string[]) => patch(i, { options: v })}
              />
            )}
            {f.type === 'subtable' && (
              <div style={{ padding: 8, borderRadius: 6, background: 'rgba(148,163,184,0.08)' }}>
                <Text type="secondary" style={{ fontSize: 12, display: 'block', marginBottom: 6 }}>
                  {t('子表列定义')}
                </Text>
                <Space direction="vertical" size={6} style={{ width: '100%' }}>
                  {(f.columns ?? []).map((col, ci) => (
                    <Space.Compact key={ci} block>
                      <Input
                        size="small"
                        style={{ width: '36%' }}
                        disabled={readOnly}
                        placeholder={t('列 key')}
                        value={col.key}
                        onChange={(e) => {
                          const cols = (f.columns ?? []).map((c, idx) => (idx === ci ? { ...c, key: e.target.value.trim() } : c))
                          patch(i, { columns: cols })
                        }}
                      />
                      <Input
                        size="small"
                        style={{ width: '34%' }}
                        disabled={readOnly}
                        placeholder={t('列名')}
                        value={col.label}
                        onChange={(e) => {
                          const cols = (f.columns ?? []).map((c, idx) => (idx === ci ? { ...c, label: e.target.value } : c))
                          patch(i, { columns: cols })
                        }}
                      />
                      <Select
                        size="small"
                        style={{ width: '24%' }}
                        disabled={readOnly}
                        value={col.type}
                        options={[
                          { value: 'input', label: t('文本') },
                          { value: 'number', label: t('数字') },
                          { value: 'amount', label: t('金额') },
                          { value: 'date', label: t('日期') },
                        ]}
                        onChange={(v) => {
                          const cols = (f.columns ?? []).map((c, idx) => (idx === ci ? { ...c, type: v as BpmFormField['type'] } : c))
                          patch(i, { columns: cols })
                        }}
                      />
                      {!readOnly && (
                        <Button
                          size="small"
                          danger
                          icon={<DeleteOutlined />}
                          onClick={() => patch(i, { columns: (f.columns ?? []).filter((_, idx) => idx !== ci) })}
                        />
                      )}
                    </Space.Compact>
                  ))}
                  {!readOnly && (
                    <Button
                      size="small"
                      type="dashed"
                      icon={<PlusOutlined />}
                      onClick={() =>
                        patch(i, {
                          columns: [...(f.columns ?? []), { key: `col_${(f.columns?.length ?? 0) + 1}`, label: t('明细项'), type: 'input' }],
                        })
                      }
                    >
                      {t('添加列')}
                    </Button>
                  )}
                </Space>
              </div>
            )}
            {fields.length > 1 && (
              <Space.Compact block size="small">
                <Select
                  size="small"
                  allowClear
                  disabled={readOnly}
                  style={{ width: '38%' }}
                  placeholder={t('显隐联动：依赖字段（可选）')}
                  value={f.visibleWhen?.field}
                  options={fields
                    .filter((other, idx) => idx !== i && other.key)
                    .map((other) => ({ value: other.key, label: other.label || other.key }))}
                  onChange={(fieldKey) =>
                    patch(i, {
                      visibleWhen: fieldKey
                        ? { field: fieldKey, op: f.visibleWhen?.op ?? 'eq', value: f.visibleWhen?.value ?? '' }
                        : undefined,
                    })
                  }
                />
                {f.visibleWhen?.field && (
                  <>
                    <Select
                      size="small"
                      disabled={readOnly}
                      style={{ width: '26%' }}
                      value={f.visibleWhen.op}
                      options={[
                        { value: 'eq', label: t('等于') },
                        { value: 'ne', label: t('不等于') },
                        { value: 'in', label: t('包含于') },
                        { value: 'gt', label: t('大于') },
                        { value: 'lt', label: t('小于') },
                        { value: 'not_empty', label: t('非空') },
                      ]}
                      onChange={(op) =>
                        patch(i, {
                          visibleWhen: { ...f.visibleWhen!, op: op as NonNullable<BpmFormField['visibleWhen']>['op'] },
                        })
                      }
                    />
                    {f.visibleWhen.op !== 'not_empty' && (
                      <Input
                        size="small"
                        disabled={readOnly}
                        style={{ width: '36%' }}
                        placeholder={t('匹配值')}
                        value={String(f.visibleWhen.value ?? '')}
                        onChange={(e) =>
                          patch(i, { visibleWhen: { ...f.visibleWhen!, value: e.target.value } })
                        }
                      />
                    )}
                  </>
                )}
              </Space.Compact>
            )}
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <Space size={10}>
                <span>
                  <Text type="secondary" style={{ fontSize: 12 }}>{t('必填')}</Text>{' '}
                  <Switch
                    size="small"
                    disabled={readOnly}
                    checked={!!f.required}
                    onChange={(checked) => patch(i, { required: checked || undefined })}
                  />
                </span>
                <Input
                  size="small"
                  style={{ width: 180 }}
                  disabled={readOnly}
                  placeholder={t('占位提示（可空）')}
                  value={f.placeholder ?? ''}
                  maxLength={64}
                  onChange={(e) => patch(i, { placeholder: e.target.value || undefined })}
                />
              </Space>
              {!readOnly && (
                <Space size={0}>
                  <Button type="text" size="small" icon={<ArrowUpOutlined />} disabled={i === 0} onClick={() => move(i, -1)} />
                  <Button type="text" size="small" icon={<ArrowDownOutlined />} disabled={i === fields.length - 1} onClick={() => move(i, 1)} />
                  <Button type="text" size="small" danger icon={<DeleteOutlined />} onClick={() => commit(fields.filter((_, idx) => idx !== i))} />
                </Space>
              )}
            </div>
          </Space>
        </Card>
      ))}
      {!readOnly && (
        <Button
          type="dashed"
          block
          icon={<PlusOutlined />}
          onClick={() => commit([...fields, { key: '', label: '', type: 'input' }])}
        >
          {t('添加字段')}
        </Button>
      )}
      {!fields.length && (
        <Text type="secondary" style={{ fontSize: 12 }}>
          {t('未配置表单：本流程为"业务表单"模式，只能由业务后端经 internal 端点发起。')}
        </Text>
      )}
    </Space>
  )
}
