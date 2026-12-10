import { BaseEdge, EdgeLabelRenderer, getBezierPath, type EdgeProps } from '@xyflow/react'

export interface HybridOrgEdgeData {
  edgeKind?: 'top-down' | 'left-spine' | 'horizontal-smooth' | 'back-loop'
  variant?: 'solid' | 'dashed' | 'default' | 'success' | 'danger' | 'warning' | 'muted'
  busY?: number
  label?: string
  [key: string]: unknown
}

const STROKE_MAP: Record<string, string> = {
  solid: 'var(--canvas-edge-stroke)',
  default: 'var(--canvas-edge-stroke)',
  dashed: 'var(--canvas-edge-dashed)',
  success: 'var(--canvas-edge-success)',
  danger: 'var(--canvas-edge-danger)',
  warning: 'var(--canvas-edge-warning)',
  muted: 'var(--canvas-edge-muted)',
}

/** 构造带微圆角的自上而下正交折线路径（共享 busY 母线） */
function buildTopDownPath(sx: number, sy: number, tx: number, ty: number, busY?: number): [string, number, number] {
  const midY = busY ?? (sy + ty) / 2
  const dx = tx - sx
  if (Math.abs(dx) < 1) {
    return [`M ${sx} ${sy} L ${tx} ${ty}`, sx, (sy + ty) / 2]
  }
  const r = Math.min(5, Math.abs(dx) / 2, Math.abs(midY - sy) / 2, Math.abs(ty - midY) / 2)
  const dir = dx > 0 ? 1 : -1
  const path = [
    `M ${sx} ${sy}`,
    `L ${sx} ${midY - r}`,
    `Q ${sx} ${midY} ${sx + dir * r} ${midY}`,
    `L ${tx - dir * r} ${midY}`,
    `Q ${tx} ${midY} ${tx} ${midY + r}`,
    `L ${tx} ${ty}`,
  ].join(' ')
  return [path, (sx + tx) / 2, midY]
}

/** 构造左侧挂垂线 L 型路径（用于末级小组人员/页面列表） */
function buildLeftSpinePath(sx: number, sy: number, tx: number, ty: number): [string, number, number] {
  const dx = tx - sx
  const dy = ty - sy
  const r = Math.min(4, Math.abs(dx) / 2, Math.abs(dy) / 2)
  if (r < 1) {
    return [`M ${sx} ${sy} L ${sx} ${ty} L ${tx} ${ty}`, (sx + tx) / 2, ty]
  }
  const dirX = dx >= 0 ? 1 : -1
  const dirY = dy >= 0 ? 1 : -1
  const path = [
    `M ${sx} ${sy}`,
    `L ${sx} ${ty - dirY * r}`,
    `Q ${sx} ${ty} ${sx + dirX * r} ${ty}`,
    `L ${tx} ${ty}`,
  ].join(' ')
  return [path, (sx + tx) / 2, ty]
}

/** 构造回环虚线弧（如 IVR 子菜单回指上级菜单） */
function buildBackLoopPath(sx: number, sy: number, tx: number, ty: number): [string, number, number] {
  const drop = Math.max(sy, ty) + 46
  const path = `M ${sx} ${sy} C ${sx} ${drop}, ${tx} ${drop}, ${tx} ${ty}`
  return [path, (sx + tx) / 2, drop - 8]
}

export default function HybridOrgEdge({
  id,
  sourceX,
  sourceY,
  targetX,
  targetY,
  sourcePosition,
  targetPosition,
  data,
  markerEnd,
  style,
}: EdgeProps) {
  const edgeData = (data ?? {}) as HybridOrgEdgeData
  const kind = edgeData.edgeKind ?? 'top-down'
  const variant = edgeData.variant ?? 'solid'

  let edgePath = ''
  let labelX = (sourceX + targetX) / 2
  let labelY = (sourceY + targetY) / 2

  if (kind === 'left-spine') {
    ;[edgePath, labelX, labelY] = buildLeftSpinePath(sourceX, sourceY, targetX, targetY)
  } else if (kind === 'horizontal-smooth') {
    ;[edgePath, labelX, labelY] = getBezierPath({
      sourceX,
      sourceY,
      sourcePosition,
      targetX,
      targetY,
      targetPosition,
      curvature: 0.35,
    })
  } else if (kind === 'back-loop') {
    ;[edgePath, labelX, labelY] = buildBackLoopPath(sourceX, sourceY, targetX, targetY)
  } else {
    ;[edgePath, labelX, labelY] = buildTopDownPath(sourceX, sourceY, targetX, targetY, edgeData.busY)
  }

  const isDashed = variant === 'dashed' || kind === 'back-loop'
  const stroke = STROKE_MAP[variant] ?? STROKE_MAP.solid

  return (
    <>
      <BaseEdge
        id={id}
        path={edgePath}
        markerEnd={markerEnd}
        style={{
          stroke,
          strokeWidth: variant === 'success' || variant === 'danger' ? 2 : 1.5,
          strokeDasharray: isDashed ? '5 4' : undefined,
          ...style,
        }}
      />
      {edgeData.label && (
        <EdgeLabelRenderer>
          <div
            className={`canvas-edge-label is-${variant}`}
            style={{
              transform: `translate(-50%, -50%) translate(${labelX}px, ${labelY}px)`,
            }}
          >
            {edgeData.label}
          </div>
        </EdgeLabelRenderer>
      )}
    </>
  )
}
