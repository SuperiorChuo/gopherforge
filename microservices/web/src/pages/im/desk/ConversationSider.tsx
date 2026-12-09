import { memo } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge, Button, Layout, List, Select, Space, Tag } from 'antd'
import GlassEmpty from '@/components/common/GlassEmpty'
import GlassSegmented from '@/components/common/GlassSegmented'
import type { ImConversation, ImSkillGroup } from '@/api/im'
import { statusColor, type Scope } from './helpers'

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
  const sgName = (id?: number) => skillGroups.find((g) => g.id === id)?.name || (id ? `#${id}` : '—')

  return (
    /* 窄屏（<992px）自动折叠收起，避免 280px 侧栏把内容区挤到视口外 */
    <Sider width={280} className="im-desk-sider" collapsible breakpoint="lg" collapsedWidth={0}>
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
            { label: t('已结束'), value: 'closed' },
          ]}
        />
        <Select
          allowClear
          placeholder={t('按技能组筛选')}
          style={{ width: '100%' }}
          value={filterSg}
          onChange={(v) => onFilterSgChange(v)}
          options={skillGroups.map((g) => ({ label: `${g.name} (${g.code})`, value: g.id }))}
        />
        <Button block onClick={onRefresh}>
          {t('刷新会话')}
        </Button>
      </div>
      <List
        dataSource={list}
        locale={{ emptyText: <GlassEmpty text="暂无会话" compact /> }}
        renderItem={(item) => (
          <List.Item
            className={`im-conv-li${activePublicId === item.public_id ? ' is-active' : ''}`}
            onClick={() => onSelect(item)}
          >
            <List.Item.Meta
              title={
                <Space wrap size={4}>
                  <span className="cell-mono im-conv-id">{item.public_id.slice(0, 8)}</span>
                  <Tag variant="filled" color={statusColor(item.status)}>
                    {item.status}
                  </Tag>
                  {item.skill_group_id ? (
                    <Tag variant="filled">{sgName(item.skill_group_id)}</Tag>
                  ) : null}
                  {item.agent_user_id && item.agent_user_id === myUserId ? (
                    <Tag variant="filled" color="purple">
                      {t('我')}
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
              description={item.last_message_preview || t('（尚无消息）')}
            />
          </List.Item>
        )}
      />
    </Sider>
  )
})

export default ConversationSider
