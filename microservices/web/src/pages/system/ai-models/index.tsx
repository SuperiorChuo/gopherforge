import React, { useState, useEffect, useCallback, useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import {
  AutoComplete,
  Button,
  Checkbox,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
  Tooltip,
} from 'antd';
import { message } from '@/utils/feedback';
import { FluidToggle } from '@/components/dinggao';
import {
  ApiOutlined,
  CloudDownloadOutlined,
  DeleteOutlined,
  EditOutlined,
  EyeInvisibleOutlined,
  EyeOutlined,
  PlusOutlined,
  ReloadOutlined,
  SearchOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';
import GlassEmpty from '@/components/common/GlassEmpty';
import ListPageShell from '@/components/common/ListPageShell';
import TableToolbar from '@/components/common/TableToolbar';
import TableRowActions from '@/components/common/TableRowActions';
import {
  batchImportAIModels,
  createAIModel,
  deleteAIModel,
  discoverAIModels,
  getAIModelList,
  testAIModel,
  updateAIModel,
  type AIModel,
  type DiscoveredAIModel,
} from '@/api/ai/model';
import AIGatewayKeysPanel from './AIGatewayKeysPanel';

const HYBRID_PRESET_CAPABILITIES = ['chat', 'image', 'code', 'tools'];

const CAPABILITY_COLORS: Record<string, string> = {
  chat: 'cyan',
  image: 'purple',
  tools: 'blue',
  code: 'geekblue',
  vision: 'gold',
  embed: 'green',
  rerank: 'orange',
};

function isHybridCapabilities(caps?: string[]): boolean {
  if (!caps || caps.length < 2) return false;
  return new Set(caps.map((c) => c.trim().toLowerCase()).filter(Boolean)).size >= 2;
}

interface DiscoverDraftRow extends DiscoveredAIModel {
  draftCapabilities: string[];
  draftStatus: number;
  draftDisplayName: string;
}

const AIModelManagement: React.FC = () => {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(false);
  const [dataSource, setDataSource] = useState<AIModel[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [statusFilter, setStatusFilter] = useState<'all' | 'enabled' | 'disabled'>('all');
  const [capFilter, setCapFilter] = useState<string>('all');
  const [modalVisible, setModalVisible] = useState(false);
  const [editingModel, setEditingModel] = useState<AIModel | null>(null);
  const [testingId, setTestingId] = useState<number | null>(null);
  const [togglingId, setTogglingId] = useState<number | null>(null);
  const [showApiKey, setShowApiKey] = useState<Record<number, boolean>>({});
  const [activeTab, setActiveTab] = useState<'models' | 'gateway'>('models');
  const [form] = Form.useForm();
  const watchedProvider = Form.useWatch('provider', form);
  const watchedCapabilities = Form.useWatch('capabilities', form) as string[] | undefined;

  // 单模型表单内联「获取模型列表」状态
  const [inlineDiscoverLoading, setInlineDiscoverLoading] = useState(false);
  const [inlineDiscovered, setInlineDiscovered] = useState<DiscoveredAIModel[]>([]);

  // 批量「获取模型列表」弹窗状态
  const [discoverVisible, setDiscoverVisible] = useState(false);
  const [discoverLoading, setDiscoverLoading] = useState(false);
  const [importing, setImporting] = useState(false);
  const [discoverSourceModelId, setDiscoverSourceModelId] = useState<number | undefined>(undefined);
  const [discoverProvider, setDiscoverProvider] = useState<string>('openai');
  const [discoverBaseUrl, setDiscoverBaseUrl] = useState<string>('');
  const [discoverApiKey, setDiscoverApiKey] = useState<string>('');
  const [discoverApiVersion, setDiscoverApiVersion] = useState<string>('');
  const [discoverRows, setDiscoverRows] = useState<DiscoverDraftRow[]>([]);
  const [discoverSelectedIds, setDiscoverSelectedIds] = useState<string[]>([]);
  const [discoverKeyword, setDiscoverKeyword] = useState('');
  const [discoverCapFilter, setDiscoverCapFilter] = useState<string>('all');
  const [updateExisting, setUpdateExisting] = useState(false);

  const capabilityOptions = useMemo(
    () => [
      { value: 'chat', label: t('Chat（对话）') },
      { value: 'image', label: t('Image（图片生成）') },
      { value: 'tools', label: t('Tools（工具调用）') },
      { value: 'code', label: t('Code（代码预览）') },
      { value: 'vision', label: t('Vision（视觉理解）') },
      { value: 'embed', label: t('Embed（向量）') },
      { value: 'rerank', label: t('Rerank（重排）') },
    ],
    [t],
  );

  // 加载数据
  const loadData = useCallback(async () => {
    setLoading(true);
    try {
      const statusParam = statusFilter === 'enabled' ? 1 : statusFilter === 'disabled' ? 0 : undefined;
      const res = await getAIModelList({ page, page_size: pageSize, status: statusParam });
      setDataSource(res.list || []);
      setTotal(res.total || 0);
    } catch (error) {
      message.error(error instanceof Error ? error.message : t('加载失败'));
    } finally {
      setLoading(false);
    }
  }, [page, pageSize, statusFilter, t]);

  useEffect(() => {
    let active = true;
    void Promise.resolve().then(() => {
      if (active) void loadData();
    });
    return () => {
      active = false;
    };
  }, [loadData]);

  // 混合状态协同总览计算
  const hybridOverview = useMemo(() => {
    const enabled = dataSource.filter((m) => m.status === 1);
    const disabledCount = dataSource.length - enabled.length;
    const findFirst = (cap: string) =>
      enabled.find((m) =>
        cap === 'chat'
          ? !m.capabilities?.length || m.capabilities.includes('chat')
          : m.capabilities?.includes(cap),
      );
    const chatModel = findFirst('chat');
    const imageModel = findFirst('image');
    const toolsModel = findFirst('tools') || chatModel;
    const embedModel = findFirst('embed');
    const hybridCount = enabled.filter((m) => isHybridCapabilities(m.capabilities)).length;
    const hasMixedToggleState = enabled.length > 0 && disabledCount > 0;
    const hasHybridCapability =
      hybridCount > 0 ||
      [chatModel, imageModel, embedModel].filter(Boolean).length >= 2;
    return {
      enabledCount: enabled.length,
      disabledCount,
      hybridCount,
      hasMixedToggleState,
      hasHybridCapability,
      chatModel,
      imageModel,
      toolsModel,
      embedModel,
    };
  }, [dataSource]);

  const filteredDataSource = useMemo(() => {
    if (capFilter === 'all') return dataSource;
    if (capFilter === 'hybrid') {
      return dataSource.filter((m) => isHybridCapabilities(m.capabilities));
    }
    return dataSource.filter((m) =>
      capFilter === 'chat'
        ? !m.capabilities?.length || m.capabilities.includes('chat')
        : m.capabilities?.includes(capFilter),
    );
  }, [capFilter, dataSource]);

  // 打开新增/编辑模态框
  const handleOpenModal = (record?: AIModel) => {
    setEditingModel(record || null);
    setInlineDiscovered([]);
    if (record) {
      const cfg = (record.model_config || {}) as Record<string, unknown>;
      form.setFieldsValue({
        ...record,
        status: record.status === 1,
        api_key: record.api_key === '********' ? '' : record.api_key,
        cfg_temperature: typeof cfg.temperature === 'number' ? cfg.temperature : undefined,
        cfg_max_tokens: typeof cfg.max_tokens === 'number' ? cfg.max_tokens : undefined,
        cfg_fallback_model_id: typeof cfg.fallback_model_id === 'number' ? cfg.fallback_model_id : undefined,
        cfg_api_version: typeof cfg.api_version === 'string' ? cfg.api_version : undefined,
        cfg_deployment: typeof cfg.deployment === 'string' ? cfg.deployment : undefined,
      });
    } else {
      form.resetFields();
      form.setFieldsValue({
        provider: 'openai',
        status: true,
        sort: 0,
        capabilities: ['chat', 'tools', 'code'],
        cost_per_1k_input: 0,
        cost_per_1k_output: 0,
        cost_per_image: 0,
      });
    }
    setModalVisible(true);
  };

  // 单模型表单内联获取上游模型列表
  const handleInlineDiscover = async () => {
    const provider = (form.getFieldValue('provider') as string) || 'openai';
    const base_url = ((form.getFieldValue('base_url') as string) || '').trim();
    const api_key = ((form.getFieldValue('api_key') as string) || '').trim();
    const api_version = ((form.getFieldValue('cfg_api_version') as string) || '').trim();

    if (!api_key && !base_url && !editingModel?.id) {
      message.warning(t('请先填写 Base URL 或 API Key'));
      return;
    }

    setInlineDiscoverLoading(true);
    try {
      const res = await discoverAIModels({
        provider,
        base_url: base_url || undefined,
        api_key: api_key || undefined,
        api_version: api_version || undefined,
        model_id: editingModel?.id,
      });
      const list = res.models || [];
      setInlineDiscovered(list);
      if (list.length === 0) {
        message.info(t('上游未返回可用模型'));
      } else {
        message.success(t('已获取 {{n}} 个上游模型，可在模型标识下拉框中选择', { n: list.length }));
      }
    } catch (error) {
      message.error(error instanceof Error ? error.message : t('获取模型列表失败'));
    } finally {
      setInlineDiscoverLoading(false);
    }
  };

  // 选中单模型内联发现项时自动回填显示名与能力
  const handleSelectInlineDiscovered = (modelId: string) => {
    const hit = inlineDiscovered.find((m) => m.id === modelId);
    if (!hit) return;
    const currentDisplay = (form.getFieldValue('display_name') as string) || '';
    form.setFieldsValue({
      name: hit.id,
      display_name: currentDisplay.trim() ? currentDisplay : hit.display_name || hit.id,
      capabilities: hit.capabilities.length > 0 ? hit.capabilities : ['chat'],
    });
  };

  // 提交表单
  const handleSubmit = async () => {
    try {
      const values = await form.validateFields();
      const {
        cfg_temperature,
        cfg_max_tokens,
        cfg_fallback_model_id,
        cfg_api_version,
        cfg_deployment,
        ...rest
      } = values;
      const modelConfig: Record<string, unknown> = {
        ...((editingModel?.model_config || {}) as Record<string, unknown>),
      };
      if (cfg_temperature !== undefined && cfg_temperature !== null && cfg_temperature !== '') {
        modelConfig.temperature = cfg_temperature;
      } else {
        delete modelConfig.temperature;
      }
      if (cfg_max_tokens !== undefined && cfg_max_tokens !== null && cfg_max_tokens !== '') {
        modelConfig.max_tokens = cfg_max_tokens;
      } else {
        delete modelConfig.max_tokens;
      }
      if (cfg_fallback_model_id) {
        modelConfig.fallback_model_id = cfg_fallback_model_id;
      } else {
        delete modelConfig.fallback_model_id;
      }
      if (cfg_api_version) {
        modelConfig.api_version = String(cfg_api_version).trim();
      } else {
        delete modelConfig.api_version;
      }
      if (cfg_deployment) {
        modelConfig.deployment = String(cfg_deployment).trim();
      } else {
        delete modelConfig.deployment;
      }

      const payload = {
        ...rest,
        status: rest.status ? 1 : 0,
        model_config: modelConfig,
      };

      // 如果 API Key 为空且是编辑，则不提交该字段
      if (editingModel && !payload.api_key) {
        delete payload.api_key;
      }

      if (editingModel) {
        await updateAIModel(editingModel.id, payload);
        message.success(t('更新成功'));
      } else {
        await createAIModel(payload);
        message.success(t('创建成功'));
      }

      setModalVisible(false);
      loadData();
    } catch (error) {
      if (error && typeof error === 'object' && 'errorFields' in error) {
        return; // 表单验证错误
      }
      message.error(error instanceof Error ? error.message : t('操作失败'));
    }
  };

  // 行内快捷切换启用/禁用状态（支持自由组合混合启停状态）
  const handleToggleStatus = async (record: AIModel, checked: boolean) => {
    setTogglingId(record.id);
    const nextStatus = checked ? 1 : 0;
    try {
      await updateAIModel(record.id, { status: nextStatus });
      setDataSource((prev) =>
        prev.map((m) => (m.id === record.id ? { ...m, status: nextStatus } : m)),
      );
      message.success(checked ? t('模型已启用') : t('模型已禁用'));
    } catch (error) {
      message.error(error instanceof Error ? error.message : t('操作失败'));
    } finally {
      setTogglingId(null);
    }
  };

  // 实时连通性探针
  const handleTestModel = async (record: AIModel) => {
    setTestingId(record.id);
    try {
      const res = await testAIModel(record.id);
      if (res.ok) {
        const detail = res.capability === 'embed'
          ? t('向量维度 {{dim}}', { dim: res.vector_dim ?? 0 })
          : (res.reply_preview || 'OK');
        message.success(t('连通正常（{{ms}}ms）：{{detail}}', { ms: res.latency_ms, detail }));
      } else {
        message.error(t('连通失败（{{ms}}ms）：{{err}}', { ms: res.latency_ms, err: res.error || t('未知错误') }));
      }
    } catch (error) {
      message.error(error instanceof Error ? error.message : t('测试失败'));
    } finally {
      setTestingId(null);
    }
  };

  // 删除模型
  const handleDelete = async (id: number) => {
    try {
      await deleteAIModel(id);
      message.success(t('删除成功'));
      loadData();
    } catch (error) {
      message.error(error instanceof Error ? error.message : t('删除失败'));
    }
  };

  // 切换 API Key 显示
  const toggleApiKeyVisibility = (id: number) => {
    setShowApiKey((prev) => ({ ...prev, [id]: !prev[id] }));
  };

  // 打开批量获取模型列表弹窗
  const handleOpenDiscoverModal = () => {
    const firstModel = dataSource[0];
    if (firstModel) {
      setDiscoverSourceModelId(firstModel.id);
      setDiscoverProvider(firstModel.provider || 'openai');
      setDiscoverBaseUrl(firstModel.base_url || '');
    } else {
      setDiscoverSourceModelId(undefined);
      setDiscoverProvider('openai');
      setDiscoverBaseUrl('');
    }
    setDiscoverApiKey('');
    setDiscoverApiVersion('');
    setDiscoverRows([]);
    setDiscoverSelectedIds([]);
    setDiscoverKeyword('');
    setDiscoverCapFilter('all');
    setUpdateExisting(false);
    setDiscoverVisible(true);
  };

  const handleSelectDiscoverSource = (modelId?: number) => {
    setDiscoverSourceModelId(modelId);
    if (!modelId) return;
    const hit = dataSource.find((m) => m.id === modelId);
    if (!hit) return;
    setDiscoverProvider(hit.provider || 'openai');
    setDiscoverBaseUrl(hit.base_url || '');
    const cfg = (hit.model_config || {}) as Record<string, unknown>;
    setDiscoverApiVersion(typeof cfg.api_version === 'string' ? cfg.api_version : '');
  };

  const handleFetchUpstreamModels = async () => {
    if (!discoverSourceModelId && !discoverApiKey.trim() && !discoverBaseUrl.trim()) {
      message.warning(t('请选择已有模型凭据，或填写 Base URL 与 API Key'));
      return;
    }
    setDiscoverLoading(true);
    try {
      const res = await discoverAIModels({
        provider: discoverProvider,
        base_url: discoverBaseUrl.trim() || undefined,
        api_key: discoverApiKey.trim() || undefined,
        api_version: discoverApiVersion.trim() || undefined,
        model_id: discoverSourceModelId,
      });
      const rows: DiscoverDraftRow[] = (res.models || []).map((m) => ({
        ...m,
        draftCapabilities:
          m.configured_capabilities && m.configured_capabilities.length > 0
            ? [...m.configured_capabilities]
            : m.capabilities.length > 0
              ? [...m.capabilities]
              : ['chat'],
        draftStatus: m.configured_status ?? 1,
        draftDisplayName: m.display_name || m.id,
      }));
      setDiscoverRows(rows);
      // 默认勾选未配置的前 10 个，若均已配置则保持空选由用户自选
      const defaultSelected = rows
        .filter((r) => !r.already_configured)
        .slice(0, 10)
        .map((r) => r.id);
      setDiscoverSelectedIds(defaultSelected);
      if (rows.length === 0) {
        message.info(t('上游未返回可用模型'));
      } else {
        message.success(t('成功获取 {{n}} 个上游模型', { n: rows.length }));
      }
    } catch (error) {
      message.error(error instanceof Error ? error.message : t('获取模型列表失败'));
    } finally {
      setDiscoverLoading(false);
    }
  };

  const filteredDiscoverRows = useMemo(() => {
    const kw = discoverKeyword.trim().toLowerCase();
    return discoverRows.filter((row) => {
      if (kw && !row.id.toLowerCase().includes(kw) && !row.draftDisplayName.toLowerCase().includes(kw)) {
        return false;
      }
      if (discoverCapFilter === 'hybrid') {
        return isHybridCapabilities(row.draftCapabilities);
      }
      if (discoverCapFilter !== 'all') {
        return row.draftCapabilities.includes(discoverCapFilter);
      }
      return true;
    });
  }, [discoverCapFilter, discoverKeyword, discoverRows]);

  const handleApplyHybridToSelected = () => {
    if (discoverSelectedIds.length === 0) {
      message.warning(t('请先勾选需要设置的模型'));
      return;
    }
    const selectedSet = new Set(discoverSelectedIds);
    setDiscoverRows((prev) =>
      prev.map((row) =>
        selectedSet.has(row.id)
          ? { ...row, draftCapabilities: [...HYBRID_PRESET_CAPABILITIES] }
          : row,
      ),
    );
    message.success(t('已将 {{n}} 个选中模型设为混合能力（对话+生图+代码+工具）', { n: discoverSelectedIds.length }));
  };

  const handleBatchImport = async () => {
    if (discoverSelectedIds.length === 0) {
      message.warning(t('请至少勾选一个模型'));
      return;
    }
    const selectedSet = new Set(discoverSelectedIds);
    const items = discoverRows
      .filter((row) => selectedSet.has(row.id))
      .map((row, idx) => ({
        name: row.id,
        display_name: row.draftDisplayName || row.id,
        capabilities: row.draftCapabilities.length > 0 ? row.draftCapabilities : ['chat'],
        status: row.draftStatus,
        sort: idx,
        ...(discoverProvider === 'azure' && discoverApiVersion.trim()
          ? { model_config: { api_version: discoverApiVersion.trim() } }
          : {}),
      }));

    setImporting(true);
    try {
      const res = await batchImportAIModels({
        provider: discoverProvider,
        base_url: discoverBaseUrl.trim() || undefined,
        api_key: discoverApiKey.trim() || undefined,
        source_model_id: discoverSourceModelId,
        update_existing: updateExisting,
        models: items,
      });
      message.success(
        t('批量导入完成：新增 {{created}} 个，更新 {{updated}} 个，跳过 {{skipped}} 个', {
          created: res.created,
          updated: res.updated,
          skipped: res.skipped,
        }),
      );
      if (res.errors && res.errors.length > 0) {
        message.warning(res.errors[0]);
      }
      setDiscoverVisible(false);
      loadData();
    } catch (error) {
      message.error(error instanceof Error ? error.message : t('批量导入失败'));
    } finally {
      setImporting(false);
    }
  };

  const columns: ColumnsType<AIModel> = [
    {
      title: 'ID',
      dataIndex: 'id',
      width: 56,
      responsive: ['lg'],
    },
    {
      title: t('模型名称'),
      dataIndex: 'display_name',
      width: 172,
      ellipsis: true,
      render: (text, record) => (
        <div>
          <div style={{ fontWeight: 500 }}>{text}</div>
          <div style={{ fontSize: 12, color: 'var(--text-tertiary)' }}>{record.name}</div>
        </div>
      ),
    },
    {
      title: t('供应商'),
      dataIndex: 'provider',
      width: 96,
      responsive: ['sm'],
      render: (provider) => {
        const colorMap: Record<string, string> = {
          openai: 'green',
          anthropic: 'blue',
          azure: 'orange',
          custom: 'purple',
        };
        return <Tag color={colorMap[provider] || 'default'}>{provider.toUpperCase()}</Tag>;
      },
    },
    {
      title: 'API Key',
      dataIndex: 'api_key',
      width: 132,
      responsive: ['md'],
      render: (key, record) => {
        if (!key) {
          return <span style={{ color: 'var(--text-tertiary)' }}>{t('未配置')}</span>;
        }
        if (key === '********') {
          return <Tag color="green">{t('已配置')}</Tag>;
        }
        const visible = showApiKey[record.id];
        return (
          <Space>
            <span style={{ fontFamily: 'monospace' }}>
              {visible ? key : '••••••••••••••••'}
            </span>
            <Button
              type="text"
              size="small"
              icon={visible ? <EyeInvisibleOutlined /> : <EyeOutlined />}
              onClick={() => toggleApiKeyVisibility(record.id)}
            />
          </Space>
        );
      },
    },
    {
      title: t('能力 / 模式'),
      dataIndex: 'capabilities',
      width: 210,
      responsive: ['md'],
      render: (capabilities: string[]) => {
        const hybrid = isHybridCapabilities(capabilities);
        return (
          <Space size={4} wrap>
            {hybrid && (
              <Tag color="processing" style={{ margin: 0, fontWeight: 500 }}>
                {t('混合')}
              </Tag>
            )}
            {capabilities?.map((cap) => (
              <Tag key={cap} color={CAPABILITY_COLORS[cap] || 'cyan'} style={{ margin: 0 }}>
                {cap}
              </Tag>
            ))}
          </Space>
        );
      },
    },
    {
      title: t('费用（元/1K tokens）'),
      width: 156,
      responsive: ['lg'],
      render: (_, record) => (
        <div style={{ fontSize: 12 }}>
          <div>{t('输入')}: ¥{record.cost_per_1k_input.toFixed(4)}</div>
          <div>{t('输出')}: ¥{record.cost_per_1k_output.toFixed(4)}</div>
          {(record.cost_per_image ?? 0) > 0 && (
            <div>{t('生图')}: ¥{(record.cost_per_image ?? 0).toFixed(4)}</div>
          )}
        </div>
      ),
    },
    {
      title: t('每日限额'),
      dataIndex: 'daily_limit',
      width: 92,
      responsive: ['lg'],
      render: (limit) => (limit ? t('{{n}} 次', { n: limit.toLocaleString() }) : t('不限')),
    },
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 108,
      responsive: ['sm'],
      render: (status, record) => (
        <Space size={6} align="center">
          <FluidToggle
            size="sm"
            checked={status === 1}
            disabled={togglingId === record.id}
            ariaLabel={status === 1 ? t('启用') : t('禁用')}
            onChange={(checked) => { void handleToggleStatus(record, checked); }}
          />
          <Tag color={status === 1 ? 'success' : 'default'} style={{ margin: 0 }}>
            {status === 1 ? t('启用') : t('禁用')}
          </Tag>
        </Space>
      ),
    },
    {
      title: t('排序'),
      dataIndex: 'sort',
      width: 68,
      responsive: ['lg'],
    },
    {
      title: t('操作'),
      key: 'action',
      fixed: 'right',
      width: 112,
      align: 'center' as const,
      render: (_, record) => (
        <TableRowActions
          maxInline={3}
          actions={[
            {
              key: 'test',
              label: t('测试连通'),
              icon: <ApiOutlined />,
              loading: testingId === record.id,
              onClick: () => { void handleTestModel(record); },
            },
            {
              key: 'edit',
              label: t('编辑'),
              icon: <EditOutlined />,
              onClick: () => handleOpenModal(record),
            },
            {
              key: 'delete',
              label: t('删除'),
              icon: <DeleteOutlined />,
              danger: true,
              confirm: t('确认删除该模型？'),
              onClick: () => { void handleDelete(record.id); },
            },
          ]}
        />
      ),
    },
  ];

  const discoverColumns: ColumnsType<DiscoverDraftRow> = [
    {
      title: t('上游模型 ID'),
      dataIndex: 'id',
      width: 240,
      render: (id: string, row) => (
        <div>
          <Space size={6} wrap>
            <span style={{ fontWeight: 500, fontFamily: 'monospace', fontSize: 12.5 }}>{id}</span>
            {row.already_configured && <Tag color="green" style={{ margin: 0 }}>{t('已配置')}</Tag>}
          </Space>
          {row.owned_by && (
            <div style={{ fontSize: 11.5, color: 'var(--text-tertiary)' }}>{row.owned_by}</div>
          )}
        </div>
      ),
    },
    {
      title: t('能力标识（支持混合）'),
      dataIndex: 'draftCapabilities',
      width: 280,
      render: (caps: string[], row) => (
        <Space size={6} align="center" style={{ width: '100%' }}>
          {isHybridCapabilities(caps) && (
            <Tag color="processing" style={{ margin: 0, flexShrink: 0 }}>{t('混合')}</Tag>
          )}
          <Select
            mode="multiple"
            size="small"
            style={{ minWidth: 200, flex: 1 }}
            value={caps}
            options={capabilityOptions}
            onChange={(nextCaps) => {
              setDiscoverRows((prev) =>
                prev.map((item) => (item.id === row.id ? { ...item, draftCapabilities: nextCaps } : item)),
              );
            }}
          />
        </Space>
      ),
    },
    {
      title: t('导入状态'),
      dataIndex: 'draftStatus',
      width: 108,
      render: (st: number, row) => (
        <Space size={6}>
          <FluidToggle
            size="sm"
            checked={st === 1}
            ariaLabel={st === 1 ? t('启用') : t('禁用')}
            onChange={(checked) => {
              setDiscoverRows((prev) =>
                prev.map((item) => (item.id === row.id ? { ...item, draftStatus: checked ? 1 : 0 } : item)),
              );
            }}
          />
          <span style={{ fontSize: 12 }}>{st === 1 ? t('启用') : t('禁用')}</span>
        </Space>
      ),
    },
  ];

  const allVisibleIds = filteredDiscoverRows.map((r) => r.id);
  const selectedVisibleCount = allVisibleIds.filter((id) => discoverSelectedIds.includes(id)).length;
  const allVisibleSelected = allVisibleIds.length > 0 && selectedVisibleCount === allVisibleIds.length;
  const someVisibleSelected = selectedVisibleCount > 0 && selectedVisibleCount < allVisibleIds.length;

  return (
    <>
      <ListPageShell
        className="ai-model-page"
        toolbar={(
          <TableToolbar
            title="AI 模型配置"
            total={activeTab === 'models' ? total : undefined}
            extra={
              activeTab === 'models' ? (
                <Space size={8}>
                  <Button icon={<CloudDownloadOutlined />} onClick={handleOpenDiscoverModal}>
                    {t('获取模型列表')}
                  </Button>
                  <Button type="primary" icon={<PlusOutlined />} onClick={() => handleOpenModal()}>
                    {t('新增模型')}
                  </Button>
                </Space>
              ) : null
            }
          />
        )}
      >
        <Tabs
          activeKey={activeTab}
          onChange={(k) => setActiveTab(k as 'models' | 'gateway')}
          style={{ marginBottom: 8 }}
          items={[
            {
              key: 'models',
              label: t('模型目录与路由'),
              children: (
                <>
                  {/* 混合状态协同总览与筛选条 */}
                  <div className="ai-hybrid-bar">
                    <div className="ai-hybrid-bar-left">
                      <Tag
                        color={hybridOverview.hasHybridCapability ? 'processing' : 'default'}
                        icon={<ThunderboltOutlined />}
                        style={{ margin: 0, fontWeight: 500 }}
                      >
                        {hybridOverview.hasHybridCapability
                          ? t('混合状态 · 多能力协同中')
                          : t('标准状态 · 可扩展混合能力')}
                      </Tag>
                      {hybridOverview.hasMixedToggleState && (
                        <Tag color="gold" style={{ margin: 0 }}>
                          {t('混合启停')}
                        </Tag>
                      )}
                      <div className="ai-hybrid-slots">
                        <span className="ai-hybrid-slot">
                          <span className="ai-hybrid-slot-label">{t('对话')}:</span>
                          <span
                            className={`ai-hybrid-slot-value ${!hybridOverview.chatModel ? 'ai-hybrid-slot-empty' : ''}`}
                          >
                            {hybridOverview.chatModel?.display_name || hybridOverview.chatModel?.name || t('未配置')}
                          </span>
                        </span>
                        <span className="ai-hybrid-slot">
                          <span className="ai-hybrid-slot-label">{t('生图')}:</span>
                          <span
                            className={`ai-hybrid-slot-value ${!hybridOverview.imageModel ? 'ai-hybrid-slot-empty' : ''}`}
                          >
                            {hybridOverview.imageModel?.display_name || hybridOverview.imageModel?.name || t('未配置')}
                          </span>
                        </span>
                        <span className="ai-hybrid-slot">
                          <span className="ai-hybrid-slot-label">{t('工具')}:</span>
                          <span
                            className={`ai-hybrid-slot-value ${!hybridOverview.toolsModel ? 'ai-hybrid-slot-empty' : ''}`}
                          >
                            {hybridOverview.toolsModel?.display_name || hybridOverview.toolsModel?.name || t('未配置')}
                          </span>
                        </span>
                        <span className="ai-hybrid-slot">
                          <span className="ai-hybrid-slot-label">{t('向量')}:</span>
                          <span
                            className={`ai-hybrid-slot-value ${!hybridOverview.embedModel ? 'ai-hybrid-slot-empty' : ''}`}
                          >
                            {hybridOverview.embedModel?.display_name || hybridOverview.embedModel?.name || t('未配置')}
                          </span>
                        </span>
                      </div>
                    </div>

                    <Space size={8} wrap>
                      <Select
                        size="small"
                        value={statusFilter}
                        style={{ width: 118 }}
                        onChange={(v) => {
                          setPage(1);
                          setStatusFilter(v);
                        }}
                        options={[
                          { value: 'all', label: t('全部状态') },
                          { value: 'enabled', label: t('仅启用') },
                          { value: 'disabled', label: t('仅禁用') },
                        ]}
                      />
                      <Select
                        size="small"
                        value={capFilter}
                        style={{ width: 136 }}
                        onChange={setCapFilter}
                        options={[
                          { value: 'all', label: t('全部能力') },
                          { value: 'hybrid', label: t('仅混合模型') },
                          ...capabilityOptions,
                        ]}
                      />
                    </Space>
                  </div>

                  <Table
                    loading={loading}
                    className="list-table"
                    dataSource={filteredDataSource}
                    columns={columns}
                    rowKey="id"
                    locale={{ emptyText: <GlassEmpty text={t('暂无模型，点右上角新增')} compact /> }}
                    pagination={{
                      current: page,
                      pageSize,
                      total,
                      showSizeChanger: true,
                      showQuickJumper: true,
                      showTotal: (n) => t('共 {{n}} 条', { n }),
                      onChange: (nextPage, nextPageSize) => {
                        setPage(nextPage);
                        setPageSize(nextPageSize);
                      },
                    }}
                    scroll={{ x: 'max-content' }}
                  />
                </>
              ),
            },
            {
              key: 'gateway',
              label: t('AI Gateway 密钥 (sk-gf-*)'),
              children: <AIGatewayKeysPanel models={dataSource} />,
            },
          ]}
        />
      </ListPageShell>

      {/* 批量获取上游模型列表模态框 */}
      <Modal
        title={t('获取上游模型列表（支持混合能力批量导入）')}
        open={discoverVisible}
        onCancel={() => setDiscoverVisible(false)}
        width="min(920px, calc(100vw - 32px))"
        destroyOnHidden
        footer={(
          <Space style={{ width: '100%', justifyContent: 'space-between' }} wrap>
            <Checkbox checked={updateExisting} onChange={(e) => setUpdateExisting(e.target.checked)}>
              {t('覆盖更新已存在的同名模型')}
            </Checkbox>
            <Space>
              <Button onClick={() => setDiscoverVisible(false)}>{t('取消')}</Button>
              <Button
                type="primary"
                loading={importing}
                disabled={discoverSelectedIds.length === 0}
                onClick={() => { void handleBatchImport(); }}
              >
                {t('导入选中模型 ({{n}})', { n: discoverSelectedIds.length })}
              </Button>
            </Space>
          </Space>
        )}
      >
        <Space orientation="vertical" size={12} style={{ width: '100%', marginTop: 8 }}>
          {dataSource.length > 0 && (
            <Space wrap align="center" style={{ width: '100%' }}>
              <span style={{ fontSize: 13, color: 'var(--text-secondary)' }}>{t('复用已有模型凭据')}:</span>
              <Select
                allowClear
                placeholder={t('可选择已有模型自动带出端点与密钥')}
                style={{ minWidth: 280 }}
                value={discoverSourceModelId}
                onChange={handleSelectDiscoverSource}
                options={dataSource.map((m) => ({
                  value: m.id,
                  label: `${m.display_name} (${m.provider.toUpperCase()} · ${m.base_url || 'default'})`,
                }))}
              />
            </Space>
          )}

          <Space wrap style={{ width: '100%' }} size={8}>
            <Select
              value={discoverProvider}
              onChange={setDiscoverProvider}
              style={{ width: 130 }}
              options={[
                { value: 'openai', label: 'OpenAI' },
                { value: 'anthropic', label: 'Anthropic' },
                { value: 'azure', label: 'Azure' },
                { value: 'custom', label: t('自定义') },
              ]}
            />
            <Input
              value={discoverBaseUrl}
              onChange={(e) => setDiscoverBaseUrl(e.target.value)}
              placeholder="Base URL (https://api.openai.com)"
              style={{ width: 280 }}
            />
            <Input.Password
              value={discoverApiKey}
              onChange={(e) => setDiscoverApiKey(e.target.value)}
              placeholder={discoverSourceModelId ? t('留空复用已选模型密钥') : 'API Key (sk-...)'}
              autoComplete="new-password"
              style={{ width: 220 }}
            />
            {discoverProvider === 'azure' && (
              <Input
                value={discoverApiVersion}
                onChange={(e) => setDiscoverApiVersion(e.target.value)}
                placeholder="2024-06-01"
                style={{ width: 120 }}
              />
            )}
            <Button
              type="primary"
              icon={<ReloadOutlined />}
              loading={discoverLoading}
              onClick={() => { void handleFetchUpstreamModels(); }}
            >
              {t('拉取模型列表')}
            </Button>
          </Space>

          {discoverRows.length > 0 && (
            <>
              <div className="ai-discover-toolbar">
                <Space wrap size={8}>
                  <Checkbox
                    checked={allVisibleSelected}
                    indeterminate={someVisibleSelected}
                    onChange={(e) => {
                      if (e.target.checked) {
                        setDiscoverSelectedIds((prev) => Array.from(new Set([...prev, ...allVisibleIds])));
                      } else {
                        const visibleSet = new Set(allVisibleIds);
                        setDiscoverSelectedIds((prev) => prev.filter((id) => !visibleSet.has(id)));
                      }
                    }}
                  >
                    {someVisibleSelected
                      ? t('混合选中 ({{selected}}/{{total}})', { selected: selectedVisibleCount, total: allVisibleIds.length })
                      : t('全选当前 ({{n}})', { n: allVisibleIds.length })}
                  </Checkbox>
                  <Button size="small" icon={<ThunderboltOutlined />} onClick={handleApplyHybridToSelected}>
                    {t('设为混合能力')}
                  </Button>
                </Space>

                <Space wrap size={8}>
                  <Input
                    size="small"
                    allowClear
                    prefix={<SearchOutlined />}
                    placeholder={t('筛选模型标识')}
                    value={discoverKeyword}
                    onChange={(e) => setDiscoverKeyword(e.target.value)}
                    style={{ width: 190 }}
                  />
                  <Select
                    size="small"
                    value={discoverCapFilter}
                    onChange={setDiscoverCapFilter}
                    style={{ width: 130 }}
                    options={[
                      { value: 'all', label: t('全部能力') },
                      { value: 'hybrid', label: t('仅混合模型') },
                      ...capabilityOptions,
                    ]}
                  />
                </Space>
              </div>

              <Table
                size="small"
                rowKey="id"
                dataSource={filteredDiscoverRows}
                columns={discoverColumns}
                pagination={{ pageSize: 8, showSizeChanger: false, showTotal: (n) => t('共 {{n}} 条', { n }) }}
                rowSelection={{
                  selectedRowKeys: discoverSelectedIds,
                  onChange: (keys) => setDiscoverSelectedIds(keys.map(String)),
                }}
                scroll={{ x: 'max-content', y: 340 }}
              />
            </>
          )}
        </Space>
      </Modal>

      {/* 新增/编辑模态框 */}
      <Modal
        title={editingModel ? t('编辑模型') : t('新增模型')}
        open={modalVisible}
        onOk={handleSubmit}
        onCancel={() => setModalVisible(false)}
        width="min(720px, calc(100vw - 32px))"
        destroyOnHidden
      >
        <Form form={form} layout="vertical" style={{ marginTop: 16 }}>
          <Form.Item
            label={t('供应商')}
            name="provider"
            rules={[{ required: true, message: t('请选择供应商') }]}
          >
            <Select>
              <Select.Option value="openai">OpenAI</Select.Option>
              <Select.Option value="anthropic">Anthropic</Select.Option>
              <Select.Option value="azure">Azure</Select.Option>
              <Select.Option value="custom">{t('自定义')}</Select.Option>
            </Select>
          </Form.Item>

          <Form.Item
            label="Base URL"
            name="base_url"
            tooltip={t('自定义端点（如 Azure 或私有部署），留空使用默认')}
          >
            <Input placeholder="https://api.openai.com" />
          </Form.Item>

          <Form.Item
            label="API Key"
            name="api_key"
            rules={[
              { required: !editingModel, message: t('请输入 API Key') },
            ]}
            tooltip={editingModel ? t('留空则不修改现有密钥') : undefined}
          >
            <Input.Password
              placeholder={editingModel ? t('留空不修改') : 'sk-proj-xxx'}
              autoComplete="new-password"
            />
          </Form.Item>

          <Form.Item
            label={(
              <Space size={8}>
                <span>{t('模型标识')}</span>
                <Button
                  type="link"
                  size="small"
                  icon={<CloudDownloadOutlined />}
                  loading={inlineDiscoverLoading}
                  onClick={() => { void handleInlineDiscover(); }}
                  style={{ padding: 0, height: 'auto' }}
                >
                  {t('获取模型列表')}
                </Button>
              </Space>
            )}
            name="name"
            rules={[{ required: true, message: t('请输入模型标识') }]}
            tooltip={t('如：gpt-4o、claude-3-5-sonnet-20241022；支持点击上方按钮自动拉取上游模型列表')}
          >
            <AutoComplete
              placeholder="gpt-4o"
              options={inlineDiscovered.map((m) => ({
                value: m.id,
                label: (
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
                    <span style={{ fontFamily: 'monospace', fontSize: 12.5 }}>{m.id}</span>
                    <Space size={4}>
                      {m.is_hybrid && <Tag color="processing" style={{ margin: 0 }}>{t('混合')}</Tag>}
                      {m.capabilities.slice(0, 3).map((cap) => (
                        <Tag key={cap} color={CAPABILITY_COLORS[cap] || 'cyan'} style={{ margin: 0 }}>{cap}</Tag>
                      ))}
                    </Space>
                  </div>
                ),
              }))}
              filterOption={(inputValue, option) =>
                String(option?.value ?? '').toLowerCase().includes(inputValue.toLowerCase())
              }
              onSelect={handleSelectInlineDiscovered}
            />
          </Form.Item>

          <Form.Item
            label={t('显示名称')}
            name="display_name"
            rules={[{ required: true, message: t('请输入显示名称') }]}
          >
            <Input placeholder="GPT-4o" />
          </Form.Item>

          <Form.Item
            label={(
              <Space size={8}>
                <span>{t('能力标识')}</span>
                {isHybridCapabilities(watchedCapabilities) && (
                  <Tag color="processing" style={{ margin: 0 }}>{t('混合模式')}</Tag>
                )}
                <Tooltip title={t('同时启用对话、图片生成、代码预览与工具调用')}>
                  <Button
                    type="link"
                    size="small"
                    icon={<ThunderboltOutlined />}
                    style={{ padding: 0, height: 'auto' }}
                    onClick={() => form.setFieldValue('capabilities', [...HYBRID_PRESET_CAPABILITIES])}
                  >
                    {t('一键设为混合能力')}
                  </Button>
                </Tooltip>
              </Space>
            )}
            name="capabilities"
            rules={[{ required: true, message: t('请选择能力标识') }]}
          >
            <Select mode="multiple" options={capabilityOptions} />
          </Form.Item>

          <Form.Item label={t('费用配置（元/1K tokens）')} style={{ marginBottom: 0 }}>
            <Space wrap>
              <Form.Item
                name="cost_per_1k_input"
                rules={[{ required: true, message: t('请输入') }]}
              >
                <InputNumber
                  min={0}
                  step={0.001}
                  precision={6}
                  placeholder={t('输入 token')}
                  style={{ width: 150 }}
                />
              </Form.Item>
              <Form.Item
                name="cost_per_1k_output"
                rules={[{ required: true, message: t('请输入') }]}
              >
                <InputNumber
                  min={0}
                  step={0.001}
                  precision={6}
                  placeholder={t('输出 token')}
                  style={{ width: 150 }}
                />
              </Form.Item>
              {watchedCapabilities?.includes('image') && (
                <Form.Item name="cost_per_image">
                  <InputNumber
                    min={0}
                    step={0.01}
                    precision={4}
                    placeholder={t('单图费用（元/张）')}
                    style={{ width: 160 }}
                  />
                </Form.Item>
              )}
            </Space>
          </Form.Item>

          {watchedProvider === 'azure' && (
            <Space style={{ width: '100%' }} size={12} align="start">
              <Form.Item
                label={t('Azure 部署名 (Deployment)')}
                name="cfg_deployment"
                tooltip={t('留空默认使用模型标识')}
                style={{ flex: 1 }}
              >
                <Input placeholder="gpt-4o-prod" />
              </Form.Item>
              <Form.Item
                label={t('Azure API 版本')}
                name="cfg_api_version"
                tooltip={t('默认 2024-06-01')}
                style={{ flex: 1 }}
              >
                <Input placeholder="2024-06-01" />
              </Form.Item>
            </Space>
          )}

          <Form.Item label={t('生成参数与容错路由')} style={{ marginBottom: 0 }}>
            <Space wrap size={12}>
              <Form.Item name="cfg_temperature" label={t('温度 (Temperature)')}>
                <InputNumber min={0} max={2} step={0.1} precision={2} placeholder="0.7" style={{ width: 130 }} />
              </Form.Item>
              <Form.Item name="cfg_max_tokens" label={t('最大输出 Tokens')}>
                <InputNumber min={1} max={128000} step={256} placeholder="4096" style={{ width: 150 }} />
              </Form.Item>
              <Form.Item
                name="cfg_fallback_model_id"
                label={t('熔断备选模型')}
                tooltip={t('主模型 429/5xx 或熔断时自动切换')}
              >
                <Select
                  allowClear
                  placeholder={t('无（不自动切换）')}
                  style={{ width: 220 }}
                  options={dataSource
                    .filter((m) => !editingModel || m.id !== editingModel.id)
                    .map((m) => ({ value: m.id, label: `${m.display_name} (${m.name})` }))}
                />
              </Form.Item>
            </Space>
          </Form.Item>

          <Form.Item label={t('每日调用上限')} name="daily_limit" tooltip={t('0 或空表示不限')}>
            <InputNumber min={0} placeholder="0" style={{ width: '100%' }} />
          </Form.Item>

          <Form.Item label={t('描述')} name="description">
            <Input.TextArea rows={3} placeholder={t('模型描述')} />
          </Form.Item>

          <Form.Item label={t('排序权重')} name="sort" tooltip={t('数字越小越靠前')}>
            <InputNumber min={0} style={{ width: '100%' }} />
          </Form.Item>

          <Form.Item label={t('状态')} name="status" valuePropName="checked">
            <FluidToggle size="md" ariaLabel={t('状态')} />
          </Form.Item>
        </Form>
      </Modal>
    </>
  );
};

export default AIModelManagement;
