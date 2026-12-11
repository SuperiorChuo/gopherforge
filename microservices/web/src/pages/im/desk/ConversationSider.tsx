import { memo, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge, Button, Input, Layout, List, Select, Space, Tag, Tooltip } from 'antd'
import { ClockCircleOutlined, SearchOutlined } from '@ant-design/icons'
import GlassEmpty from '@/components/common/GlassEmpty'
import GlassSegmented from '@/components/common/GlassSegmented'
import type { ImConversation, ImSkillGroup } from '@/api/im'
import { formatDurationSec, statusColor, statusLabel, type Scope } from './helpers'

const { Sider } = Layout

type ConversationSiderProps = {
  scope: Scope
  onScopeChange: (scope: Scope) => void
  filterSg?: number
  onFilterSgChange: (id: number | undefined) => void
  skillGroups: ImSkillGroup[]
  list: ImConversation[]
  activePublicId?: string
  myUserId: number
  onRefresh: () => void
  onSelect: (conv: ImConversation) => void
}

function computeSlaWait(item: ImConversation, nowMs: number): { sec: number; level: 'ok' | 'warn' | 'breach'; kind: 'queue' | 'reply' } | null {
  if (item.status === 'closed' || item.status === 'bot_serving') return null
  if (item.status === 'queued') {
    const startStr = item.queued_at || item.created_at
    const sec = Math.max(0, Math.floor((nowMs - new Date(startStr).getTime()) / 1000))
    const limit = item.sla_queue_seconds || 60
    const level = sec >= limit ? 'breach' : sec >= Math.floor(limit * 0.7) ? 'warn' : 'ok'
    return { sec, level, kind: 'queue' }
  }
  if (item.status === 'assigned' && item.last_visitor_msg_at) {
    const sec = Math.max(0, Math.floor((nowMs - new Date(item.last_visitor_msg_at).getTime()) / 1000))
    const limit = item.sla_reply_seconds || 90
    const level = sec >= limit ? 'breach' : sec >= Math.floor(limit * 0.7) ? 'warn' : 'ok'
    return { sec, level, kind: 'reply' }
  }
  return null
}

const ConversationSider = memo(function ConversationSider({
  scope,
  onScopeChange,
  filterSg,
  onFilterSgChange,
  skillGroups,
  list,
  activePublicId,
  myUserId,
  onRefresh,
  onSelect,
}: ConversationSiderProps) {
  const { t } = useTranslation()
  const [keyword, setKeyword] = useState('')
  const [nowMs, setNowMs] = useState(() => Date.now())

  useEffect(() => {
    const timer = setInterval(() => setNowMs(Date.now()), 5000)
    return () => clearInterval(timer)
  }, [])

  const sgName = (id?: number) => skillGroups.find((g) => g.id === id)?.name || (id ? `#${id}` : '—')

  const filteredList = useMemo(() => {
    const kw = keyword.trim().toLowerCase()
    if (!kw) return list
    return list.filter((item) => {
      return (
        item.public_id.toLowerCase().includes(kw) ||
        (item.visitor_name || '').toLowerCase().includes(kw) ||
        (item.visitor_phone || '').toLowerCase().includes(kw) ||
        (item.visitor_tags || '').toLowerCase().includes(kw) ||
        (item.last_message_preview || '').toLowerCase().includes(kw)
      )
    })
  }, [keyword, list])

  return (
    /* 窄屏（<992px）自动折叠收起，避免 296px 侧栏把内容区挤到视口外 */
    <Sider width={296} className="im-desk-sider" collapsible breakpoint="lg" collapsedWidth={0}>
      <div style={{ padding: 12, display: 'flex', flexDirection: 'column', gap: 8 }}>
        <GlassSegmented
          block
          size="sm"
          aria-label={t('会话范围')}
          value={scope}
          onChange={(v) => onScopeChange(v as Scope)}
          options={[
            { label: t('全部'), value: 'all' },
            { label: t('我的'), value: 'mine' },
            { label: t('排队'), value: 'queue' },
            { label: t('机器人'), value: 'bot' },
            { label: t('离线'), value: 'offline' },
            { label: t('已结束'), value: 'closed' },
          ]}
        />
        <Input
          allowClear
          size="small"
          prefix={<SearchOutlined />}
          placeholder={t('按访客名 / 标签 / 摘要筛选')}
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
        />
        <Space size={6} style={{ width: '100%' }}>
          <Select
            allowClear
            size="small"
            placeholder={t('按技能组筛选')}
            style={{ flex: 1, minWidth: 0 }}
            value={filterSg}
            onChange={(v) => onFilterSgChange(v)}
            options={skillGroups.map((g) => ({ label: `${g.name} (${g.code})`, value: g.id }))}
          />
          <Button size="small" onClick={onRefresh}>
            {t('刷新')}
          </Button>
        </Space>
      </div>
      <List
        dataSource={filteredList}
        locale={{ emptyText: <GlassEmpty text="暂无会话" compact /> }}
        renderItem={(item) => {
          const sla = computeSlaWait(item, nowMs)
          return (
            <List.Item
              className={`im-conv-li${activePublicId === item.public_id ? ' is-active' : ''}${sla?.level === 'breach' ? ' is-sla-breach' : ''}`}
              onClick={() => onSelect(item)}
            >
              <List.Item.Meta
                title={
                  <Space wrap size={4}>
                    <span className="im-conv-visitor-name">
                      {item.visitor_name || t('访客 #{{id}}', { id: item.visitor_id })}
                    </span>
                    <span className="cell-mono im-conv-id">{item.public_id.slice(0, 8)}</span>
                    <Tag variant="filled" color={statusColor(item.status)}>
                      {statusLabel(item.status, t)}
                    </Tag>
                    {item.skill_group_id ? (
                      <Tag variant="filled">{sgName(item.skill_group_id)}</Tag>
                    ) : null}
                    {item.agent_user_id && item.agent_user_id === myUserId ? (
                      <Tag variant="filled" color="purple">
                        {t('我')}
                      </Tag>
                    ) : null}
                    {item.has_offline_message ? (
                      <Tag variant="filled" color="cyan">
                        {t('离线留言')}
                      </Tag>
                    ) : null}
                    {sla && sla.sec >= 5 ? (
                      <Tooltip
                        title={
                          sla.kind === 'queue'
                            ? t('排队等待已超过 {{t}}', { t: formatDurationSec(sla.sec) })
                            : t('访客已等待回复 {{t}}', { t: formatDurationSec(sla.sec) })
                        }
                      >
                        <Tag
                          variant="filled"
                          icon={<ClockCircleOutlined />}
                          color={sla.level === 'breach' ? 'red' : sla.level === 'warn' ? 'orange' : 'default'}
                        >
                          {formatDurationSec(sla.sec)}
                        </Tag>
                      </Tooltip>
                    ) : null}
                    {item.qa_risk_level === 'high' ? (
                      <Tag variant="filled" color="red">
                        {t('QA 高风险')}
                      </Tag>
                    ) : null}
                    {item.rating_score ? (
                      <Tag variant="filled" color="gold">
                        ★ {item.rating_score}
                      </Tag>
                    ) : null}
                    <Badge count={item.unread_count || 0} size="small" />
                  </Space>
                }
                description={
                  <span className="im-conv-preview">{item.last_message_preview || t('（尚无消息）')}</span>
                }
              />
            </List.Item>
          )
        }}
      />
    </Sider>
  )
})

export default ConversationSider
