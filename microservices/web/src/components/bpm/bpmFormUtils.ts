import dayjs, { type Dayjs } from 'dayjs'
import type { BpmFormSchema, BpmVisibleRule } from '@/api/bpm'

/** 判定字段条件显隐规则（visibleWhen） */
export function isFieldVisible(
  rule: BpmVisibleRule | undefined,
  values: Record<string, unknown> | undefined,
): boolean {
  if (!rule || !rule.field) return true
  const cur = values?.[rule.field]
  switch (rule.op) {
    case 'empty':
      return cur === undefined || cur === null || cur === '' || (Array.isArray(cur) && cur.length === 0)
    case 'not_empty':
      return !(cur === undefined || cur === null || cur === '' || (Array.isArray(cur) && cur.length === 0))
    case 'eq':
      return String(cur ?? '') === String(rule.value ?? '')
    case 'ne':
      return String(cur ?? '') !== String(rule.value ?? '')
    case 'in': {
      const list = Array.isArray(rule.value)
        ? rule.value.map(String)
        : String(rule.value ?? '')
            .split(/[,，、]/)
            .map((s) => s.trim())
            .filter(Boolean)
      return list.includes(String(cur ?? ''))
    }
    case 'gt':
      return Number(cur) > Number(rule.value)
    case 'lt':
      return Number(cur) < Number(rule.value)
    default:
      return true
  }
}

/** 快照（分/字符串日期）→ 表单初值（元/dayjs） */
export function snapshotToFormValues(
  schema: BpmFormSchema | null | undefined,
  snapshot?: Record<string, unknown> | null,
): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  for (const f of schema?.fields ?? []) {
    const v = snapshot?.[f.key]
    if (v === undefined || v === null) continue
    if (f.type === 'amount' && typeof v === 'number') out[f.key] = v / 100
    else if ((f.type === 'date' || f.type === 'datetime') && typeof v === 'string' && v) out[f.key] = dayjs(v)
    else out[f.key] = v
  }
  return out
}

/** 表单值（元/dayjs）→ 快照（分/字符串日期）；空值剔除 */
export function formValuesToSnapshot(
  schema: BpmFormSchema | null | undefined,
  values: Record<string, unknown>,
): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  for (const f of schema?.fields ?? []) {
    if (!isFieldVisible(f.visibleWhen, values)) continue
    const v = values[f.key]
    if (v === undefined || v === null || v === '') continue
    if (Array.isArray(v) && v.length === 0) continue
    if (f.type === 'amount' && typeof v === 'number') out[f.key] = Math.round(v * 100)
    else if (f.type === 'date') out[f.key] = (v as Dayjs).format('YYYY-MM-DD')
    else if (f.type === 'datetime') out[f.key] = (v as Dayjs).format('YYYY-MM-DD HH:mm:ss')
    else out[f.key] = v
  }
  return out
}
