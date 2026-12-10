import { toPng } from 'html-to-image'
import { getNodesBounds, getViewportForBounds, type Node } from '@xyflow/react'

export interface ExportFlowImageOptions {
  /** 包含 React Flow 视口的容器节点 */
  container: HTMLElement
  nodes: Node[]
  fileName: string
  backgroundColor: string
  padding?: number
}

/**
 * 将整个 React Flow 图表（包含当前视口外区域）按 2x 清晰度导出为 PNG。
 */
export async function exportFlowToPng({
  container,
  nodes,
  fileName,
  backgroundColor,
  padding = 48,
}: ExportFlowImageOptions): Promise<void> {
  const viewportEl = container.querySelector('.react-flow__viewport') as HTMLElement | null
  if (!viewportEl || nodes.length === 0) {
    throw new Error('empty canvas')
  }

  const bounds = getNodesBounds(nodes)
  const imageWidth = Math.max(800, Math.min(6400, Math.ceil(bounds.width + padding * 2)))
  const imageHeight = Math.max(480, Math.min(4800, Math.ceil(bounds.height + padding * 2)))
  const viewport = getViewportForBounds(bounds, imageWidth, imageHeight, 0.2, 2, padding / Math.max(imageWidth, imageHeight))

  const dataUrl = await toPng(viewportEl, {
    backgroundColor,
    width: imageWidth,
    height: imageHeight,
    pixelRatio: 2,
    style: {
      width: `${imageWidth}px`,
      height: `${imageHeight}px`,
      transform: `translate(${viewport.x}px, ${viewport.y}px) scale(${viewport.zoom})`,
    },
  })

  const link = document.createElement('a')
  link.download = `${fileName}_${new Date().toISOString().slice(0, 19).replace(/[-:T]/g, '')}.png`
  link.href = dataUrl
  link.click()
}
