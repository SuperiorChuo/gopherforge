import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Spin, Tooltip } from 'antd'
import {
  AimOutlined,
  CompassOutlined,
  DownloadOutlined,
  FullscreenExitOutlined,
  FullscreenOutlined,
  ZoomInOutlined,
  ZoomOutOutlined,
} from '@ant-design/icons'
import {
  Background,
  BackgroundVariant,
  MiniMap,
  ReactFlow,
  ReactFlowProvider,
  useReactFlow,
  useViewport,
  type Edge,
  type EdgeTypes,
  type Node,
  type NodeMouseHandler,
  type NodeTypes,
} from '@xyflow/react'
import '@xyflow/react/dist/style.css'
import GlassEmpty from '@/components/common/GlassEmpty'
import { useThemeMode } from '@/theme/ThemeContext'
import { message } from '@/utils/feedback'
import HybridOrgEdge from './HybridOrgEdge'
import { exportFlowToPng } from './exportImage'
import './styles.css'

export interface GraphCanvasProps {
  nodes: Node[]
  edges: Edge[]
  nodeTypes: NodeTypes
  edgeTypes?: EdgeTypes
  onNodeClick?: NodeMouseHandler
  loading?: boolean
  emptyText?: string
  height?: number | string
  className?: string
  toolbarLeft?: ReactNode
  toolbarRight?: ReactNode
  legend?: ReactNode
  exportFileName?: string
  /** 变更时自动触发一次 fitView（例如初次加载完成、切换根过滤条件） */
  fitViewKey?: string | number
  /** 指定需要平滑居中的节点 ID（搭配 focusNonce 触发重复聚焦同一节点） */
  focusNodeId?: string | null
  focusNonce?: number
  defaultMiniMap?: boolean
  minZoom?: number
  maxZoom?: number
}

const DEFAULT_EDGE_TYPES: EdgeTypes = {
  hybridOrg: HybridOrgEdge,
}

function GraphCanvasInner({
  nodes,
  edges,
  nodeTypes,
  edgeTypes,
  onNodeClick,
  loading = false,
  emptyText = '暂无图谱数据',
  height = 'calc(100vh - 220px)',
  className,
  toolbarLeft,
  toolbarRight,
  legend,
  exportFileName,
  fitViewKey,
  focusNodeId,
  focusNonce = 0,
  defaultMiniMap = false,
  minZoom = 0.2,
  maxZoom = 1.85,
}: GraphCanvasProps) {
  const { t } = useTranslation()
  const { mode } = useThemeMode()
  const { fitView, zoomIn, zoomOut, zoomTo } = useReactFlow()
  const { zoom } = useViewport()
  const containerRef = useRef<HTMLDivElement>(null)
  const [showMiniMap, setShowMiniMap] = useState(defaultMiniMap)
  const [fullscreen, setFullscreen] = useState(false)
  const [exporting, setExporting] = useState(false)

  const mergedEdgeTypes = useMemo<EdgeTypes>(
    () => (edgeTypes ? { ...DEFAULT_EDGE_TYPES, ...edgeTypes } : DEFAULT_EDGE_TYPES),
    [edgeTypes],
  )

  // @xyflow/react v13 keeps nodes `visibility: hidden` until measured or width/initialWidth
  // is present. Propagate numeric layout dimensions from `style` so sibling state updates
  // that recreate node objects never strand nodes hidden after ResizeObserver fired once.
  const normalizedNodes = useMemo<Node[]>(
    () =>
      nodes.map((n) => {
        const w =
          n.initialWidth ??
          n.width ??
          (typeof n.style?.width === 'number' ? n.style.width : undefined)
        const h =
          n.initialHeight ??
          n.height ??
          (typeof n.style?.height === 'number' ? n.style.height : undefined)
        if (w !== undefined && h !== undefined && (n.initialWidth === undefined || n.initialHeight === undefined)) {
          return { ...n, initialWidth: w, initialHeight: h }
        }
        return n
      }),
    [nodes],
  )

  const hasNodes = normalizedNodes.length > 0
  useEffect(() => {
    if (!hasNodes) return
    const timer = window.setTimeout(() => {
      void fitView({ padding: 0.16, duration: 280, maxZoom: 1.0 })
    }, 45)
    return () => window.clearTimeout(timer)
  }, [fitView, fitViewKey, hasNodes])

  useEffect(() => {
    if (!focusNodeId) return
    const timer = window.setTimeout(() => {
      void fitView({
        nodes: [{ id: focusNodeId }],
        duration: 360,
        padding: 0.7,
        maxZoom: 1.08,
      })
    }, 60)
    return () => window.clearTimeout(timer)
  }, [fitView, focusNodeId, focusNonce])

  useEffect(() => {
    if (!fullscreen) return
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setFullscreen(false)
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [fullscreen])

  const handleExport = useCallback(async () => {
    if (!containerRef.current || !normalizedNodes.length) return
    setExporting(true)
    try {
      await exportFlowToPng({
        container: containerRef.current,
        nodes: normalizedNodes,
        fileName: exportFileName || 'diagram',
        backgroundColor: mode === 'dark' ? '#0b0d18' : '#f5f8fd',
      })
      message.success(t('图片已导出'))
    } catch {
      message.error(t('导出图片失败'))
    } finally {
      setExporting(false)
    }
  }, [exportFileName, mode, normalizedNodes, t])

  const zoomPercent = Math.round(zoom * 100)
  const rootStyle = fullscreen
    ? undefined
    : { height: typeof height === 'number' ? `${height}px` : height, minHeight: 460 }

  return (
    <div
      ref={containerRef}
      className={[
        'graph-canvas-shell',
        fullscreen && 'is-fullscreen',
        mode === 'light' ? 'is-light' : 'is-dark',
        className,
      ]
        .filter(Boolean)
        .join(' ')}
      style={rootStyle}
    >
      <div className="graph-canvas-stage">
        {/* 顶部悬浮磨砂玻璃 HUD（不挤占画布结构高度） */}
        {(toolbarLeft || toolbarRight) && (
          <div className="graph-hud-top">
            {toolbarLeft && <div className="graph-hud-pill">{toolbarLeft}</div>}
            {toolbarRight && <div className="graph-hud-pill">{toolbarRight}</div>}
          </div>
        )}

        {/* 左下角悬浮极简图例胶囊 */}
        {legend && <div className="graph-hud-legend graph-hud-pill">{legend}</div>}

        {/* 右下角悬浮视口控制条 */}
        <div className="graph-hud-controls graph-hud-pill">
          <Tooltip title={t('缩小')}>
            <Button
              size="small"
              type="text"
              icon={<ZoomOutOutlined />}
              aria-label={t('缩小')}
              onClick={() => void zoomOut({ duration: 180 })}
            />
          </Tooltip>
          <Tooltip title={t('重置为 100%')}>
            <Button
              size="small"
              type="text"
              className="graph-canvas-zoom-btn"
              onClick={() => void zoomTo(1, { duration: 200 })}
            >
              {zoomPercent}%
            </Button>
          </Tooltip>
          <Tooltip title={t('放大')}>
            <Button
              size="small"
              type="text"
              icon={<ZoomInOutlined />}
              aria-label={t('放大')}
              onClick={() => void zoomIn({ duration: 180 })}
            />
          </Tooltip>
          <span className="graph-hud-divider" />
          <Tooltip title={t('适应画布')}>
            <Button
              size="small"
              type="text"
              icon={<AimOutlined />}
              aria-label={t('适应画布')}
              onClick={() => void fitView({ padding: 0.16, duration: 260, maxZoom: 1.0 })}
            />
          </Tooltip>
          <Tooltip title={showMiniMap ? t('隐藏缩略图') : t('显示缩略图')}>
            <Button
              size="small"
              type="text"
              className={showMiniMap ? 'is-hud-active' : undefined}
              icon={<CompassOutlined />}
              aria-label={t('缩略图')}
              onClick={() => setShowMiniMap((v) => !v)}
            />
          </Tooltip>
          {exportFileName && (
            <Tooltip title={t('导出 PNG 图片')}>
              <Button
                size="small"
                type="text"
                loading={exporting}
                disabled={!nodes.length}
                icon={<DownloadOutlined />}
                aria-label={t('导出 PNG 图片')}
                onClick={() => void handleExport()}
              />
            </Tooltip>
          )}
          <Tooltip title={fullscreen ? t('退出全屏 (Esc)') : t('全屏查看')}>
            <Button
              size="small"
              type="text"
              icon={fullscreen ? <FullscreenExitOutlined /> : <FullscreenOutlined />}
              aria-label={fullscreen ? t('退出全屏') : t('全屏查看')}
              onClick={() => setFullscreen((v) => !v)}
            />
          </Tooltip>
        </div>

        {loading && !nodes.length ? (
          <div className="graph-canvas-loading">
            <Spin size="large" />
          </div>
        ) : !nodes.length ? (
          <div className="graph-canvas-empty">
            <GlassEmpty text={emptyText} compact />
          </div>
        ) : (
          <ReactFlow
            nodes={normalizedNodes}
            edges={edges}
            nodeTypes={nodeTypes}
            edgeTypes={mergedEdgeTypes}
            onNodeClick={onNodeClick}
            minZoom={minZoom}
            maxZoom={maxZoom}
            nodesDraggable={false}
            nodesConnectable={false}
            elementsSelectable
            panOnDrag
            zoomOnScroll
            proOptions={{ hideAttribution: true }}
            fitView
            fitViewOptions={{ padding: 0.16, maxZoom: 1.0 }}
          >
            <Background
              variant={BackgroundVariant.Dots}
              gap={22}
              size={1}
              color={mode === 'dark' ? 'rgba(148, 163, 184, 0.13)' : 'rgba(15, 23, 42, 0.09)'}
            />
            {showMiniMap && (
              <MiniMap
                pannable
                zoomable
                nodeBorderRadius={4}
                nodeColor={mode === 'dark' ? '#252b48' : '#cbd5e1'}
                nodeStrokeColor={mode === 'dark' ? '#3f4975' : '#94a3b8'}
                nodeStrokeWidth={1.5}
                maskColor={mode === 'dark' ? 'rgba(10, 11, 20, 0.72)' : 'rgba(241, 245, 249, 0.74)'}
                className="graph-canvas-minimap"
              />
            )}
          </ReactFlow>
        )}

        {loading && nodes.length > 0 && (
          <div className="graph-canvas-refresh-indicator">
            <Spin size="small" />
          </div>
        )}
      </div>
    </div>
  )
}

export default function GraphCanvas(props: GraphCanvasProps) {
  return (
    <ReactFlowProvider>
      <GraphCanvasInner {...props} />
    </ReactFlowProvider>
  )
}
