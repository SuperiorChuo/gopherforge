import { useCallback, useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ReloadOutlined } from '@ant-design/icons'
import { Button, Form, Input } from 'antd'
import { listStartableDefinitions, startFormInstance, type BpmDefinition } from '@/api/bpm'
import BpmDynamicForm from '@/components/bpm/BpmDynamicForm'
import { formValuesToSnapshot } from '@/components/bpm/bpmFormUtils'
import { message } from '@/utils/feedback'
import { GlassButton } from '@/components/liquid-glass'
import { MOBILE_GLASS_SECONDARY } from '../nav'

export default function MobileBpmStartPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [defs, setDefs] = useState<BpmDefinition[]>([])
  const [loading, setLoading] = useState(true)
  const [selected, setSelected] = useState<BpmDefinition | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [form] = Form.useForm()

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setDefs(await listStartableDefinitions())
    } catch {
      message.error(t('获取可发起流程失败'))
    } finally {
      setLoading(false)
    }
  }, [t])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void load()
    })
    return () => {
      active = false
    }
  }, [load])

  const onSubmit = async () => {
    if (!selected) return
    const values = await form.validateFields().catch(() => null)
    if (!values) return
    setSubmitting(true)
    try {
      const { __title, ...rest } = values as Record<string, unknown>
      const snap = formValuesToSnapshot(selected.form_schema, rest)
      await startFormInstance(selected.key, snap, typeof __title === 'string' ? __title.trim() : undefined)
      message.success(t('审批申请已提交'))
      navigate('/m/bpm/instances', { replace: true })
    } catch {
      // 错误提示由拦截器处理
    } finally {
      setSubmitting(false)
    }
  }

  if (selected) {
    return (
      <main className="m-page">
        <div className="m-page-head">
          <div className="m-page-titles">
            <p className="m-page-summary">{selected.name}</p>
          </div>
          <Button size="middle" className="m-touch-btn" onClick={() => setSelected(null)}>{t('重选流程')}</Button>
        </div>
        <section className="m-sheet-card is-static">
          <Form form={form} layout="vertical">
            <Form.Item name="__title" label={t('审批标题（可选）')}>
              <Input placeholder={t('留空自动按流程名称生成')} maxLength={128} />
            </Form.Item>
            <BpmDynamicForm schema={selected.form_schema} />
            <Button type="primary" block loading={submitting} onClick={() => void onSubmit()}>
              {t('提交审批')}
            </Button>
          </Form>
        </section>
      </main>
    )
  }

  return (
    <main className="m-page">
      <div className="m-page-head">
        <div className="m-page-titles">
          <p className="m-page-summary">{t('选择要发起的流程')}</p>
        </div>
        <GlassButton
          size="sm"
          material="tinted"
          aria-label={t('刷新')}
          className={`!h-10 !w-10 !px-0 ${MOBILE_GLASS_SECONDARY}`}
          onClick={() => void load()}
        >
          <ReloadOutlined />
        </GlassButton>
      </div>
      {loading ? (
        <div className="m-row is-static"><span className="m-skel" /></div>
      ) : defs.length === 0 ? (
        <div className="m-empty">{t('暂无配置了在线表单的已发布流程')}</div>
      ) : (
        <div className="m-list">
          {defs.map((d) => (
            <button
              key={d.id}
              type="button"
              className="m-row"
              onClick={() => {
                form.resetFields()
                setSelected(d)
              }}
            >
              <strong>{d.name}</strong>
              <p>{d.remark || d.key}</p>
            </button>
          ))}
        </div>
      )}
    </main>
  )
}
