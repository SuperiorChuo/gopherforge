import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Space, Tag, Tooltip, Typography } from 'antd'
import { ArrowRightOutlined, StarFilled } from '@ant-design/icons'
import {
  PRIORITY_META,
  SOURCE_META,
  STATUS_META,
  type Ticket,
  type TicketStatus,
} from '@/api/ticket'
import { isTicketOverdue } from '@/components/ticket/ticketMeta'
import { displayUserName } from '@/hooks/useUserNameMap'
import { formatDateTime } from '@/utils/format'

const { Text } = Typography

const KANBAN_COLUMNS: { status: TicketStatus; accent: string; next?: TicketStatus; nextLabel?: string }[] = [
  { status: 'open', accent: '#2563eb', next: 'in_progress', nextLabel: '开始处理' },
  { status: 'in_progress', accent: '#d97706', next: 'resolved', nextLabel: '标记解决' },
  { status: 'resolved', accent: '#059669', next: 'closed', nextLabel: '关闭' },
  { status: 'closed', accent: '#64748b' },
]

interface TicketKanbanBoardProps {
  tickets: Ticket[]
  userMap: Record<number, string>
  onOpenDetail: (t: Ticket) => void
  onMoveStatus: (ticketId: number, toStatus: TicketStatus) => Promise<void>
}

export default function TicketKanbanBoard({
  tickets,
  userMap,
  onOpenDetail,
  onMoveStatus,
}: TicketKanbanBoardProps) {
  const { t } = useTranslation()
  const [dragId, setDragId] = useState<number | null>(null)
  const [dragOverStatus, setDragOverStatus] = useState<string | null>(null)
  const [movingId, setMovingId] = useState<number | null>(null)

  const handleDrop = async (targetStatus: TicketStatus) => {
    const id = dragId
    setDragId(null)
    setDragOverStatus(null)
    if (!id) return
    const item = tickets.find((x) => x.id === id)
    if (!item || item.status === targetStatus) return
    setMovingId(id)
    try {
      await onMoveStatus(id, targetStatus)
    } finally {
      setMovingId(null)
    }
  }

  return (
    <div className="ticket-kanban" data-testid="ticket-kanban-board">
      {KANBAN_COLUMNS.map((col) => {
        const colItems = tickets.filter((x) => x.status === col.status)
        const sm = STATUS_META[col.status] || { label: col.status, color: 'default' }
        return (
          <div
            key={col.status}
            className={`ticket-kanban-col${dragOverStatus === col.status ? ' is-drag-over' : ''}`}
            onDragOver={(e) => {
              e.preventDefault()
              if (dragOverStatus !== col.status) setDragOverStatus(col.status)
            }}
            onDragLeave={() => {
              if (dragOverStatus === col.status) setDragOverStatus(null)
            }}
            onDrop={(e) => {
              e.preventDefault()
              void handleDrop(col.status)
            }}
          >
            <div className="ticket-kanban-col-head" style={{ borderTop: `3px solid ${col.accent}`, borderRadius: '14px 14px 0 0' }}>
              <Space size={6}>
                <span>{t(sm.label)}</span>
                <Tag color={sm.color} variant="filled">{colItems.length}</Tag>
              </Space>
            </div>

            <div className="ticket-kanban-col-body">
              {colItems.length === 0 ? (
                <Text type="secondary" style={{ fontSize: 12, textAlign: 'center', marginTop: 24 }}>
                  {t('拖拽工单到此列')}
                </Text>
              ) : (
                colItems.map((tk) => {
                  const pm = PRIORITY_META[tk.priority] || { label: tk.priority, color: 'default' }
                  const overdue = isTicketOverdue(tk)
                  return (
                    <div
                      key={tk.id}
                      draggable
                      onDragStart={() => setDragId(tk.id)}
                      onDragEnd={() => {
                        setDragId(null)
                        setDragOverStatus(null)
                      }}
                      className={`ticket-kanban-card${overdue ? ' is-overdue' : ''}`}
                      onClick={() => onOpenDetail(tk)}
                    >
                      <Space orientation="vertical" size={6} style={{ width: '100%' }}>
                        <Space style={{ width: '100%', justifyContent: 'space-between' }} wrap>
                          <Space size={4} wrap>
                            <Text code style={{ fontSize: 11.5 }}>{tk.ticket_no}</Text>
                            <Tag color={pm.color} variant="filled" style={{ marginInlineEnd: 0 }}>
                              {t(pm.label)}
                            </Tag>
                            {overdue ? <Tag color="red" variant="filled">{t('超时')}</Tag> : null}
                          </Space>
                          {tk.rating_score ? (
                            <Tag color="gold" variant="filled" style={{ marginInlineEnd: 0 }}>
                              <StarFilled /> {tk.rating_score}
                            </Tag>
                          ) : null}
                        </Space>

                        <Text strong ellipsis={{ tooltip: tk.title }} style={{ fontSize: 13.5 }}>
                          {tk.title}
                        </Text>

                        {(tk.category || (tk.tags && tk.tags.length > 0)) && (
                          <Space size={4} wrap>
                            {tk.category ? <Tag color="purple" variant="filled">{tk.category}</Tag> : null}
                            {(tk.tags || []).slice(0, 3).map((tg) => (
                              <Tag key={tg} variant="filled">{tg}</Tag>
                            ))}
                          </Space>
                        )}

                        <Space style={{ width: '100%', justifyContent: 'space-between' }} wrap>
                          <Text type="secondary" style={{ fontSize: 11.5 }}>
                            {tk.assignee_user_id ? displayUserName(userMap, tk.assignee_user_id) : t('未指派')}
                            {' · '}
                            {SOURCE_META[tk.source] ? t(SOURCE_META[tk.source]) : tk.source}
                          </Text>
                          {col.next && col.nextLabel ? (
                            <Tooltip title={t(col.nextLabel)}>
                              <Button
                                size="small"
                                type="link"
                                loading={movingId === tk.id}
                                icon={<ArrowRightOutlined />}
                                style={{ padding: '0 4px', height: 20, fontSize: 11.5 }}
                                onClick={(e) => {
                                  e.stopPropagation()
                                  setMovingId(tk.id)
                                  void onMoveStatus(tk.id, col.next!).finally(() => setMovingId(null))
                                }}
                              >
                                {t(col.nextLabel)}
                              </Button>
                            </Tooltip>
                          ) : null}
                        </Space>

                        {tk.due_at ? (
                          <Text
                            type="secondary"
                            style={{ fontSize: 11, color: overdue ? 'var(--c-error)' : undefined }}
                          >
                            {t('截止')} {formatDateTime(tk.due_at)}
                          </Text>
                        ) : null}
                      </Space>
                    </div>
                  )
                })
              )}
            </div>
          </div>
        )
      })}
    </div>
  )
}
