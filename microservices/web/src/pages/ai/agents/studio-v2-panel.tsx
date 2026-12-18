import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Alert,
  Button,
  Card,
  Col,
  Collapse,
  Input,
  Row,
  Select,
  Slider,
  Space,
  Spin,
  Switch,
  Tag,
  Tooltip,
  Typography,
} from 'antd'
import {
  ApiOutlined,
  BranchesOutlined,
  DiffOutlined,
  ExperimentOutlined,
  PlayCircleOutlined,
  SaveOutlined,
} from '@ant-design/icons'
import {
  compareAgentVersions,
  getAgentA2ACard,
  getAgentDefinition,
  getAgentReleaseChannel,
  runAgentPlayground,
  setAgentReleaseChannel,
  type A2AAgentCard,
  type AgentDefinition,
  type AgentPlaygroundResult,
  type AgentReleaseChannel,
  type AgentToolDefinition,
  type AgentVersion,
  type AgentVersionDiff,
} from '@/api/ai/agent'
import type { AIModel } from '@/api/ai/model'
import { message } from '@/utils/feedback'

interface StudioV2PanelProps {
  agents: AgentDefinition[]
  models: AIModel[]
  tools: AgentToolDefinition[]
  canWrite: boolean
  canRun: boolean
}

export default function AgentStudioV2Panel({
  agents,
  models,
  tools,
  canWrite,
  canRun,
}: StudioV2PanelProps) {
  const { t } = useTranslation()
  const [selectedAgentId, setSelectedAgentId] = useState<number | undefined>(() => agents[0]?.id)
  const effectiveAgentId = selectedAgentId ?? agents[0]?.id
  const [versions, setVersions] = useState<AgentVersion[]>([])
  const [channel, setChannel] = useState<AgentReleaseChannel | null>(null)
  const [a2aCard, setA2aCard] = useState<A2AAgentCard | null>(null)
  const [loadingAgent, setLoadingAgent] = useState(false)
  const [savingChannel, setSavingChannel] = useState(false)

  // Version Diff state
  const [diffFromId, setDiffFromId] = useState<number | undefined>(undefined)
  const [diffToId, setDiffToId] = useState<number | undefined>(undefined)
  const [diffResult, setDiffResult] = useState<AgentVersionDiff | null>(null)
  const [diffLoading, setDiffLoading] = useState(false)

  // Prompt Playground state
  const [pgModelId, setPgModelId] = useState<number | undefined>(() => models[0]?.id)
  const effectivePgModelId = pgModelId ?? models[0]?.id
  const [pgInstructions, setPgInstructions] = useState(() => t('你是一位专业、简洁的企业智能助手，请基于事实准确回答用户问题。'))
  const [pgTools, setPgTools] = useState<string[]>([])
  const [pgInput, setPgInput] = useState('')
  const [pgDryRun, setPgDryRun] = useState(true)
  const [pgRunning, setPgRunning] = useState(false)
  const [pgResult, setPgResult] = useState<AgentPlaygroundResult | null>(null)

  const modelNameById = useMemo(() => {
    const map = new Map<number, string>()
    for (const m of models) map.set(m.id, m.display_name || m.name)
    return map
  }, [models])

  const loadAgentGovernance = useCallback(async (agentId: number) => {
    setLoadingAgent(true)
    setDiffResult(null)
    try {
      const [detailRes, chRes, cardRes] = await Promise.all([
        getAgentDefinition(agentId),
        getAgentReleaseChannel(agentId).catch(() => null),
        getAgentA2ACard(agentId).catch(() => null),
      ])
      const vers = Array.isArray(detailRes.versions) ? detailRes.versions : []
      setVersions(vers)
      setChannel(chRes ?? { agent_definition_id: agentId, canary_weight: 0 })
      setA2aCard(cardRes)
      if (vers.length >= 2) {
        setDiffFromId(vers[1].id)
        setDiffToId(vers[0].id)
      } else if (vers.length === 1) {
        setDiffFromId(vers[0].id)
        setDiffToId(vers[0].id)
      }
      if (vers.length > 0) {
        setPgInstructions(vers[0].instructions)
        setPgModelId(vers[0].model_id)
        setPgTools(vers[0].tools ?? [])
      }
    } catch {
      // 拦截器已提示
    } finally {
      setLoadingAgent(false)
    }
  }, [])

  useEffect(() => {
    if (!effectiveAgentId) return
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void loadAgentGovernance(effectiveAgentId)
    })
    return () => {
      alive = false
    }
  }, [effectiveAgentId, loadAgentGovernance])

  const handleSaveChannel = async () => {
    if (!effectiveAgentId || !channel) return
    setSavingChannel(true)
    try {
      const saved = await setAgentReleaseChannel(effectiveAgentId, {
        stable_version_id: channel.stable_version_id,
        canary_version_id: channel.canary_version_id,
        canary_weight: channel.canary_weight,
        draft_version_id: channel.draft_version_id,
      })
      setChannel(saved)
      message.success(t('发布通道与灰度权重已保存'))
    } catch {
      // 拦截器已提示
    } finally {
      setSavingChannel(false)
    }
  }

  const handleRunDiff = async () => {
    if (!effectiveAgentId || !diffFromId || !diffToId) return
    setDiffLoading(true)
    try {
      const res = await compareAgentVersions(effectiveAgentId, diffFromId, diffToId)
      setDiffResult(res)
    } catch {
      // 拦截器已提示
    } finally {
      setDiffLoading(false)
    }
  }

  const handleRunPlayground = async () => {
    if (!effectivePgModelId || !pgInstructions.trim() || !pgInput.trim()) {
      message.warning(t('请填写模型、草稿指令和测试输入'))
      return
    }
    setPgRunning(true)
    setPgResult(null)
    try {
      const res = await runAgentPlayground({
        model_id: effectivePgModelId,
        instructions: pgInstructions,
        tools: pgTools,
        input: pgInput,
        dry_run_tools: pgDryRun,
      })
      setPgResult(res)
    } catch {
      // 拦截器已提示
    } finally {
      setPgRunning(false)
    }
  }

  const versionOptions = versions.map((v) => ({
    value: v.id,
    label: `v${v.version} · ${modelNameById.get(v.model_id) || `#${v.model_id}`}`,
  }))

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      <Row gutter={[16, 16]}>
        {/* 左侧：线上版本与灰度分流 */}
        <Col xs={24} lg={12}>
          <Card
            size="small"
            title={
              <Space>
                <BranchesOutlined style={{ color: '#2563eb' }} />
                <span>{t('线上版本与灰度分流')}</span>
              </Space>
            }
            extra={
              <Select
                size="small"
                style={{ width: 200 }}
                placeholder={t('选择智能体')}
                value={effectiveAgentId}
                onChange={setSelectedAgentId}
                options={agents.map((a) => ({ value: a.id, label: a.name }))}
              />
            }
          >
            <Spin spinning={loadingAgent}>
              {channel ? (
                <Space orientation="vertical" size={12} style={{ width: '100%' }}>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {t('指定默认对外服务的稳定版本，并可按比例将部分请求切分给新版本做小流量灰度验证。')}
                  </Typography.Text>
                  <Row gutter={12}>
                    <Col span={12}>
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        {t('稳定版（默认对外）')}
                      </Typography.Text>
                      <Select
                        allowClear
                        style={{ width: '100%', marginTop: 4 }}
                        value={channel.stable_version_id}
                        onChange={(v) => setChannel({ ...channel, stable_version_id: v })}
                        options={versionOptions}
                      />
                    </Col>
                    <Col span={12}>
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        {t('灰度版（小流量试用）')}
                      </Typography.Text>
                      <Select
                        allowClear
                        style={{ width: '100%', marginTop: 4 }}
                        value={channel.canary_version_id}
                        onChange={(v) => setChannel({ ...channel, canary_version_id: v })}
                        options={versionOptions}
                      />
                    </Col>
                  </Row>
                  <div>
                    <Space style={{ width: '100%', justifyContent: 'space-between' }}>
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        {t('灰度流量占比')}
                      </Typography.Text>
                      <Tag color={channel.canary_weight > 0 ? 'processing' : 'default'}>
                        {t('{{canary}}% 灰度 / {{stable}}% 稳定', {
                          canary: channel.canary_weight,
                          stable: 100 - channel.canary_weight,
                        })}
                      </Tag>
                    </Space>
                    <Slider
                      min={0}
                      max={100}
                      step={5}
                      value={channel.canary_weight}
                      onChange={(w) => setChannel({ ...channel, canary_weight: w })}
                      disabled={!canWrite || !channel.canary_version_id}
                    />
                  </div>
                  {canWrite && (
                    <Button
                      type="primary"
                      size="small"
                      icon={<SaveOutlined />}
                      loading={savingChannel}
                      onClick={() => void handleSaveChannel()}
                    >
                      {t('保存分流配置')}
                    </Button>
                  )}

                  {a2aCard && (
                    <Collapse
                      ghost
                      size="small"
                      items={[
                        {
                          key: 'a2a',
                          label: (
                            <Space size={6}>
                              <ApiOutlined style={{ color: '#0ea5e9' }} />
                              <span>{t('外部系统对接信息（A2A 协议卡片）')}</span>
                            </Space>
                          ),
                          children: (
                            <Space orientation="vertical" size={6} style={{ width: '100%' }}>
                              <Space size={6} wrap>
                                <Tag color="cyan">{a2aCard.version}</Tag>
                                <Tag>{`A2A v${a2aCard.protocolVersion}`}</Tag>
                              </Space>
                              <Typography.Text copyable type="secondary" style={{ fontSize: 12 }}>
                                {a2aCard.url}
                              </Typography.Text>
                              <Space size={[4, 4]} wrap>
                                {a2aCard.skills.map((sk) => (
                                  <Tag key={sk.id} style={{ margin: 0, fontSize: 11 }}>
                                    {sk.name}
                                  </Tag>
                                ))}
                              </Space>
                            </Space>
                          ),
                        },
                      ]}
                    />
                  )}
                </Space>
              ) : (
                <Typography.Text type="secondary">{t('请先创建并选择智能体')}</Typography.Text>
              )}
            </Spin>
          </Card>
        </Col>

        {/* 右侧：版本变更对比 */}
        <Col xs={24} lg={12}>
          <Card
            size="small"
            title={
              <Space>
                <DiffOutlined style={{ color: '#7c3aed' }} />
                <span>{t('版本变更对比')}</span>
              </Space>
            }
          >
            <Space wrap style={{ marginBottom: 12 }}>
              <Select
                size="small"
                style={{ width: 175 }}
                placeholder={t('变更前版本')}
                value={diffFromId}
                onChange={setDiffFromId}
                options={versionOptions}
              />
              <span>→</span>
              <Select
                size="small"
                style={{ width: 175 }}
                placeholder={t('变更后版本')}
                value={diffToId}
                onChange={setDiffToId}
                options={versionOptions}
              />
              <Button
                size="small"
                type="primary"
                loading={diffLoading}
                disabled={!diffFromId || !diffToId}
                onClick={() => void handleRunDiff()}
              >
                {t('查看差异')}
              </Button>
            </Space>

            {diffResult ? (
              <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                <Space wrap size={6}>
                  {diffResult.model_changed && (
                    <Tag color="orange">
                      {t('切换模型')}: {modelNameById.get(diffResult.from_version.model_id) || `#${diffResult.from_version.model_id}`} →{' '}
                      {modelNameById.get(diffResult.to_version.model_id) || `#${diffResult.to_version.model_id}`}
                    </Tag>
                  )}
                  {diffResult.tools_added.map((tool) => (
                    <Tag key={`add-${tool}`} color="green">+{tool}</Tag>
                  ))}
                  {diffResult.tools_removed.map((tool) => (
                    <Tag key={`rm-${tool}`} color="red">-{tool}</Tag>
                  ))}
                  {diffResult.config_changes.map((c) => (
                    <Tag key={c.field} color="blue">
                      {c.field}: {String(c.from)} → {String(c.to)}
                    </Tag>
                  ))}
                </Space>
                <pre
                  style={{
                    margin: 0,
                    padding: 10,
                    maxHeight: 220,
                    overflow: 'auto',
                    fontSize: 12,
                    borderRadius: 8,
                    background: 'var(--surface-subtle, rgba(148,163,184,0.08))',
                    border: '1px solid var(--border-subtle, rgba(148,163,184,0.18))',
                  }}
                >
                  {diffResult.instructions_diff.map((line, i) => (
                    <div
                      key={`${line.kind}-${line.line_no}-${i}`}
                      style={{
                        color:
                          line.kind === 'add'
                            ? '#16a34a'
                            : line.kind === 'remove'
                              ? '#dc2626'
                              : undefined,
                      }}
                    >
                      {line.kind === 'add' ? '+ ' : line.kind === 'remove' ? '- ' : '  '}
                      {line.text}
                    </div>
                  ))}
                </pre>
              </Space>
            ) : (
              <Typography.Text type="secondary" style={{ fontSize: 12.5 }}>
                {t('选择两个已发布版本后点击「查看差异」，即可核对提示词、模型和授权工具的前后变化。')}
              </Typography.Text>
            )}
          </Card>
        </Col>
      </Row>

      {/* 下方：在线草稿调试（安全沙箱） */}
      <Card
        size="small"
        title={
          <Space>
            <ExperimentOutlined style={{ color: '#059669' }} />
            <span>{t('在线草稿调试（安全沙箱）')}</span>
          </Space>
        }
        extra={
          <Tooltip title={t('开启后，涉及修改数据的写工具仅模拟返回，不会真正改动业务数据')}>
            <Space>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {t('保护模式（写工具仅模拟）')}
              </Typography.Text>
              <Switch size="small" checked={pgDryRun} onChange={setPgDryRun} />
            </Space>
          </Tooltip>
        }
      >
        <Row gutter={[16, 16]}>
          <Col xs={24} lg={12}>
            <Space orientation="vertical" size={10} style={{ width: '100%' }}>
              <Row gutter={8}>
                <Col span={12}>
                  <Select
                    size="small"
                    style={{ width: '100%' }}
                    placeholder={t('选择试跑模型')}
                    value={effectivePgModelId}
                    onChange={setPgModelId}
                    options={models.map((m) => ({ value: m.id, label: m.display_name || m.name }))}
                  />
                </Col>
                <Col span={12}>
                  <Select
                    size="small"
                    mode="multiple"
                    allowClear
                    style={{ width: '100%' }}
                    placeholder={t('勾选沙箱工具（可选）')}
                    value={pgTools}
                    onChange={setPgTools}
                    options={tools.map((tl) => ({ value: tl.name, label: `${tl.name} · ${tl.description}` }))}
                  />
                </Col>
              </Row>
              <Input.TextArea
                rows={4}
                value={pgInstructions}
                onChange={(e) => setPgInstructions(e.target.value)}
                placeholder={t('在这里随意调整角色提示词，不会影响线上正式版本…')}
              />
              <Input.TextArea
                rows={3}
                value={pgInput}
                onChange={(e) => setPgInput(e.target.value)}
                placeholder={t('输入一条测试问题或任务，观察智能体表现…')}
              />
              <Button
                type="primary"
                icon={<PlayCircleOutlined />}
                loading={pgRunning}
                disabled={!canRun}
                onClick={() => void handleRunPlayground()}
              >
                {t('立即试跑')}
              </Button>
            </Space>
          </Col>

          <Col xs={24} lg={12}>
            {pgResult ? (
              <Space orientation="vertical" size={10} style={{ width: '100%' }}>
                <Space wrap size={6}>
                  <Tag color="blue">{pgResult.duration_ms}ms</Tag>
                  <Tag color="purple">
                    Tokens: {pgResult.total_input_tokens}/{pgResult.total_output_tokens}
                  </Tag>
                  {pgResult.total_cost > 0 && <Tag color="gold">${pgResult.total_cost.toFixed(4)}</Tag>}
                  <Tag color="green">{t('步骤 {{n}}', { n: pgResult.steps.length })}</Tag>
                </Space>
                <Alert
                  type="success"
                  showIcon
                  title={t('试跑结果')}
                  description={<div style={{ whiteSpace: 'pre-wrap' }}>{pgResult.output || '—'}</div>}
                />
                {pgResult.steps.length > 0 && (
                  <Space orientation="vertical" size={6} style={{ width: '100%' }}>
                    {pgResult.steps.map((st, idx) => (
                      <div
                        key={`${st.kind}-${idx}`}
                        style={{
                          padding: '6px 10px',
                          borderRadius: 8,
                          fontSize: 12,
                          border: '1px solid var(--border-subtle, rgba(148,163,184,0.2))',
                        }}
                      >
                        <Space size={6} wrap>
                          <Tag color={st.kind === 'model' ? 'blue' : st.dry_run ? 'orange' : 'green'}>
                            {st.kind === 'model' ? t('模型思考') : st.dry_run ? t('工具模拟') : t('工具调用')}
                          </Tag>
                          <Typography.Text strong>{st.name}</Typography.Text>
                          <Typography.Text type="secondary">{st.duration_ms}ms</Typography.Text>
                        </Space>
                      </div>
                    ))}
                  </Space>
                )}
              </Space>
            ) : (
              <div style={{ padding: 24, textAlign: 'center', opacity: 0.72 }}>
                <Typography.Text type="secondary">
                  {t('在左侧自由修改草稿指令并点击「立即试跑」，无需发布正式版本即可实时预览回复效果与耗时消耗。')}
                </Typography.Text>
              </div>
            )}
          </Col>
        </Row>
      </Card>
    </Space>
  )
}
