import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Button,
  Card,
  InputNumber,
  Progress,
  Segmented,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { ReloadOutlined, SaveOutlined, SafetyCertificateOutlined } from '@ant-design/icons'
import {
  listAcdAgentCapacity,
  parseAcdAgentStateEvent,
  updateMyAcdAgentState,
  type AcdAgentCapacity,
  type AcdAgentState,
} from '@/api/cc'
import GlassEmpty from '@/components/common/GlassEmpty'
import StatusPill, { type StatusTone } from '@/components/common/StatusPill'
import { FluidToggle } from '@/components/dinggao'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'
import { useSelector } from 'react-redux'
import type { RootState } from '@/store'
import { subscribeCcEvents, type CcCallEvent } from '@/utils/ccSocket'
import { message } from '@/utils/feedback'
import { formatDateTime } from '@/utils/format'

const { Text } = Typography

const ACD_AGENT_STATE_META: Record<
  AcdAgentState,
  { label: string; tone: StatusTone; color: string }
> = {
  ready: { label: '就绪', tone: 'success', color: 'success' },
  busy: { label: '通话中', tone: 'info', color: 'processing' },
  wrap_up: { label: '话后小结', tone: 'warning', color: 'purple' },
  break: { label: '小休', tone: 'warning', color: 'orange' },
  offline: { label: '离线', tone: 'muted', color: 'default' },
}

export default function OmnichannelAgentsTab() {
  const { t } = useTranslation()
  const userMap = useUserNameMap()
  const currentUserId = useSelector((s: RootState) => s.auth.userInfo?.id ?? 0)

  const [agents, setAgents] = useState<AcdAgentCapacity[]>([])
  const [loading, setLoading] = useState(false)
  const [savingMe, setSavingMe] = useState(false)

  // 我的全渠道状态表单态
  const [myState, setMyState] = useState<AcdAgentState>('ready')
  const [myMaxVoice, setMyMaxVoice] = useState<number>(1)
  const [myMaxIm, setMyMaxIm] = useState<number>(3)
  const [myVoiceBlocksIm, setMyVoiceBlocksIm] = useState<boolean>(true)
  const initializedRef = useRef(false)
  const reqIdRef = useRef(0)

  const syncMyFieldsFromList = useCallback(
    (list: AcdAgentCapacity[]) => {
      const mine = list.find((a) => currentUserId > 0 && a.user_id === currentUserId) ?? list[0]
      if (!mine || initializedRef.current) return
      initializedRef.current = true
      const st = (mine.state in ACD_AGENT_STATE_META ? mine.state : 'ready') as AcdAgentState
      setMyState(st)
      setMyMaxVoice(mine.max_voice_slots || 1)
      setMyMaxIm(mine.max_im_slots ?? 3)
      setMyVoiceBlocksIm(Boolean(mine.voice_blocks_im))
    },
    [currentUserId],
  )

  const loadCapacity = useCallback(async () => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const res = await listAcdAgentCapacity()
      if (reqId !== reqIdRef.current) return
      const list = res.list ?? []
      setAgents(list)
      syncMyFieldsFromList(list)
    } catch {
      if (reqId === reqIdRef.current) message.error(t('获取全渠道坐席状态失败'))
    } finally {
      if (reqId === reqIdRef.current) setLoading(false)
    }
  }, [syncMyFieldsFromList, t])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void loadCapacity()
    })
    return () => {
      alive = false
      reqIdRef.current += 1
    }
  }, [loadCapacity])

  useEffect(() => {
    const unsub = subscribeCcEvents((ev: CcCallEvent) => {
      if (ev.type !== 'acd.agent.state') return
      const cap = parseAcdAgentStateEvent(ev)
      if (!cap) return
      setAgents((prev) => {
        const idx = prev.findIndex((a) => a.user_id === cap.user_id)
        if (idx >= 0) {
          const next = prev.slice()
          next[idx] = { ...next[idx], ...cap }
          return next
        }
        return [...prev, cap]
      })
    })
    return unsub
  }, [])

  const applyMyState = async (nextState?: AcdAgentState) => {
    const targetState = nextState ?? myState
    setSavingMe(true)
    try {
      const updated = await updateMyAcdAgentState({
        state: targetState,
        max_voice_slots: myMaxVoice,
        max_im_slots: myMaxIm,
        voice_blocks_im: myVoiceBlocksIm,
      })
      setMyState(targetState)
      setAgents((prev) => {
        const idx = prev.findIndex((a) => a.user_id === updated.user_id)
        if (idx >= 0) {
          const next = prev.slice()
          next[idx] = { ...next[idx], ...updated }
          return next
        }
        return [updated, ...prev]
      })
      message.success(
        t('我的全渠道状态已切换为「{{state}}」', {
          state: t(ACD_AGENT_STATE_META[targetState].label),
        }),
      )
    } catch (e) {
      message.error((e as Error)?.message || t('更新我的全渠道状态失败'))
    } finally {
      setSavingMe(false)
    }
  }

  const columns: ColumnsType<AcdAgentCapacity> = [
    {
      title: t('坐席'),
      dataIndex: 'user_id',
      width: 190,
      render: (uid: number, row) => (
        <Space size={6} wrap>
          <Text strong>{displayUserName(userMap, uid)}</Text>
          {row.extension && (
            <Tag variant="filled" className="cell-mono" style={{ marginInlineEnd: 0 }}>
              {row.extension}
            </Tag>
          )}
        </Space>
      ),
    },
    {
      title: t('实时状态'),
      dataIndex: 'state',
      width: 130,
      render: (v: string) => {
        const meta = ACD_AGENT_STATE_META[v as AcdAgentState] ?? {
          label: v || '离线',
          tone: 'muted' as StatusTone,
          color: 'default',
        }
        return (
          <StatusPill
            tone={meta.tone}
            label={meta.label}
            pulse={meta.tone === 'success' || meta.tone === 'info'}
          />
        )
      },
    },
    {
      title: t('语音并发'),
      key: 'voice_slots',
      width: 185,
      render: (_, row) => {
        const max = Math.max(row.max_voice_slots || 1, 1)
        const active = Math.max(row.active_voice_slots || 0, 0)
        const pct = Math.min(100, Math.round((active / max) * 100))
        return (
          <div style={{ minWidth: 130 }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 12 }}>
              <span className="cell-dim">{t('语音槽位')}</span>
              <span className="cell-mono">
                {active} / {max}
              </span>
            </div>
            <Progress
              percent={pct}
              size="small"
              showInfo={false}
              status={active >= max ? 'exception' : 'active'}
            />
          </div>
        )
      },
    },
    {
      title: t('IM 并发'),
      key: 'im_slots',
      width: 210,
      render: (_, row) => {
        const max = Math.max(row.max_im_slots || 0, 0)
        const active = Math.max(row.active_im_slots || 0, 0)
        const pct = max > 0 ? Math.min(100, Math.round((active / max) * 100)) : 0
        const blockedByVoice = Boolean(row.voice_blocks_im && row.active_voice_slots > 0)
        return (
          <div style={{ minWidth: 145 }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 12, gap: 6 }}>
              <span className="cell-dim">{t('IM 槽位')}</span>
              <Space size={4}>
                <span className="cell-mono">
                  {active} / {max}
                </span>
                {blockedByVoice && (
                  <Tag color="warning" variant="filled" style={{ marginInlineEnd: 0, fontSize: 11 }}>
                    {t('通话互斥')}
                  </Tag>
                )}
              </Space>
            </div>
            <Progress
              percent={pct}
              size="small"
              showInfo={false}
              strokeColor={blockedByVoice ? '#f59e0b' : undefined}
            />
          </div>
        )
      },
    },
    {
      title: t('通话屏蔽 IM'),
      dataIndex: 'voice_blocks_im',
      width: 130,
      render: (v: boolean) =>
        v ? (
          <Tag color="gold" icon={<SafetyCertificateOutlined />} variant="filled">
            {t('通话屏蔽 IM')}
          </Tag>
        ) : (
          <Tag variant="filled">{t('允许并发')}</Tag>
        ),
    },
    {
      title: t('最近状态变更'),
      dataIndex: 'state_changed_at',
      width: 165,
      render: (v?: string) => (v ? formatDateTime(v) : <span className="cell-dim">—</span>),
    },
  ]

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      <Card
        size="small"
        variant="borderless"
        title={t('我的全渠道状态')}
        extra={
          <Space size={8}>
            <Button
              type="primary"
              size="small"
              icon={<SaveOutlined />}
              loading={savingMe}
              onClick={() => void applyMyState()}
            >
              {t('保存并发配置')}
            </Button>
            <Button size="small" icon={<ReloadOutlined />} onClick={() => void loadCapacity()}>
              {t('刷新')}
            </Button>
          </Space>
        }
        style={{ background: 'var(--surface-subtle)', border: '1px solid var(--border-hairline)' }}
      >
        <Space size={16} wrap align="center">
          <Segmented
            value={myState}
            disabled={savingMe}
            onChange={(val) => {
              const next = val as AcdAgentState
              setMyState(next)
              void applyMyState(next)
            }}
            options={Object.entries(ACD_AGENT_STATE_META).map(([value, meta]) => ({
              value,
              label: t(meta.label),
            }))}
          />
          <Space size={6}>
            <span className="cell-dim" style={{ fontSize: 12 }}>
              {t('语音上限')}
            </span>
            <InputNumber
              size="small"
              min={1}
              max={5}
              value={myMaxVoice}
              onChange={(v) => setMyMaxVoice(Number(v ?? 1))}
              style={{ width: 64 }}
            />
          </Space>
          <Space size={6}>
            <span className="cell-dim" style={{ fontSize: 12 }}>
              {t('IM 上限')}
            </span>
            <InputNumber
              size="small"
              min={0}
              max={20}
              value={myMaxIm}
              onChange={(v) => setMyMaxIm(Number(v ?? 3))}
              style={{ width: 64 }}
            />
          </Space>
          <Space size={6}>
            <span className="cell-dim" style={{ fontSize: 12 }}>
              {t('通话屏蔽 IM')}
            </span>
            <FluidToggle
              size="sm"
              checked={myVoiceBlocksIm}
              onChange={setMyVoiceBlocksIm}
              ariaLabel={t('通话屏蔽 IM')}
            />
          </Space>
        </Space>
      </Card>

      <Table<AcdAgentCapacity>
        rowKey="user_id"
        className="list-table"
        columns={columns}
        dataSource={agents}
        loading={loading}
        pagination={false}
        scroll={{ x: 960 }}
        locale={{ emptyText: <GlassEmpty text="暂无全渠道坐席容量数据" compact /> }}
      />
    </Space>
  )
}
