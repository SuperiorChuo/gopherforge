import { Fragment, memo, useMemo, type ReactNode } from 'react'
import AiCodeBlock from './AiCodeBlock'
import AiImageCard from './AiImageCard'
import {
  isSafeImageSrc,
  parseMarkdownBlocks,
  type AiPreviewArtifact,
} from './aiPreviewUtils'

/**
 * 轻量安全 Markdown 渲染：支持图片预览（含内部鉴权生图）、SVG/HTML/JS 沙箱实时预览、
 * 代码块一键复制/下载、粗体/斜体/链接/标题/列表/引用/分隔线/表格。
 * 全程构建 React 元素，不走宿主 innerHTML，天然防注入。
 */

// 行内样式：`code`、**bold**、*em*、![alt](img)、[text](url)
function renderInline(
  text: string,
  keyPrefix: string,
  onOpenPreview?: (artifact: AiPreviewArtifact) => void,
): ReactNode[] {
  const nodes: ReactNode[] = []
  const pattern = /(`[^`]+`)|(\*\*[^*]+\*\*)|(\*[^*\n]+\*)|(!\[[^\]]*\]\(([^)\s]+)\))|(\[[^\]]+\]\((https?:\/\/[^\s)]+)\))/g
  let last = 0
  let m: RegExpExecArray | null
  let i = 0
  while ((m = pattern.exec(text)) !== null) {
    if (m.index > last) nodes.push(text.slice(last, m.index))
    const token = m[0]
    if (token.startsWith('`')) {
      nodes.push(<code key={`${keyPrefix}-c${i}`} className="ai-md-code">{token.slice(1, -1)}</code>)
    } else if (token.startsWith('**')) {
      nodes.push(<strong key={`${keyPrefix}-b${i}`}>{token.slice(2, -2)}</strong>)
    } else if (token.startsWith('*')) {
      nodes.push(<em key={`${keyPrefix}-i${i}`}>{token.slice(1, -1)}</em>)
    } else if (token.startsWith('![')) {
      const alt = token.slice(2, token.indexOf(']'))
      const src = m[5] || ''
      if (isSafeImageSrc(src)) {
        nodes.push(
          <AiImageCard
            key={`${keyPrefix}-img${i}`}
            src={src}
            alt={alt}
            compact
            onOpenWorkbench={
              onOpenPreview
                ? () => onOpenPreview({
                    id: `${keyPrefix}-img${i}`,
                    kind: 'image',
                    title: alt || 'AI Image',
                    lang: 'image',
                    code: src,
                    imageUrl: src,
                    alt,
                  })
                : undefined
            }
          />,
        )
      } else {
        nodes.push(token)
      }
    } else {
      const label = token.slice(1, token.indexOf(']'))
      nodes.push(
        <a key={`${keyPrefix}-a${i}`} href={m[7]} target="_blank" rel="noopener noreferrer">
          {label}
        </a>,
      )
    }
    last = m.index + token.length
    i += 1
  }
  if (last < text.length) nodes.push(text.slice(last))
  return nodes
}

export interface AiMarkdownProps {
  content: string
  streaming?: boolean
  onOpenPreview?: (artifact: AiPreviewArtifact) => void
}

const AiMarkdown = memo(function AiMarkdown({
  content,
  streaming = false,
  onOpenPreview,
}: AiMarkdownProps) {
  const blocks = useMemo(() => parseMarkdownBlocks(content), [content])
  return (
    <div className="ai-md">
      {blocks.map((block, bi) => {
        const key = `blk-${bi}`
        switch (block.type) {
          case 'code':
            return (
              <AiCodeBlock
                key={key}
                blockId={key}
                lang={block.lang}
                code={block.lines.join('\n')}
                closed={block.closed ?? true}
                streaming={streaming}
                onOpenPreview={onOpenPreview}
              />
            )
          case 'image':
            return block.imageUrl ? (
              <AiImageCard
                key={key}
                src={block.imageUrl}
                alt={block.imageAlt}
                onOpenWorkbench={
                  onOpenPreview
                    ? () => onOpenPreview({
                        id: key,
                        kind: 'image',
                        title: block.imageAlt || 'AI Image',
                        lang: 'image',
                        code: block.imageUrl!,
                        imageUrl: block.imageUrl,
                        alt: block.imageAlt,
                      })
                    : undefined
                }
              />
            ) : null
          case 'heading': {
            const level = Math.min(block.level ?? 1, 6)
            // 收窄到实际会取到的六个标题标签：@react-three/fiber 会把 three 元素
            // 增广进 JSX.IntrinsicElements，宽泛断言会让 children 被压成 never
            const Tag = `h${level}` as 'h1' | 'h2' | 'h3' | 'h4' | 'h5' | 'h6'
            return (
              <Tag key={key} className="ai-md-heading">
                {renderInline(block.lines[0], key, onOpenPreview)}
              </Tag>
            )
          }
          case 'ul':
            return (
              <ul key={key} className="ai-md-list">
                {block.lines.map((item, li) => (
                  <li key={`${key}-${li}`}>{renderInline(item, `${key}-${li}`, onOpenPreview)}</li>
                ))}
              </ul>
            )
          case 'ol':
            return (
              <ol key={key} className="ai-md-list">
                {block.lines.map((item, li) => (
                  <li key={`${key}-${li}`}>{renderInline(item, `${key}-${li}`, onOpenPreview)}</li>
                ))}
              </ol>
            )
          case 'quote':
            return (
              <blockquote key={key} className="ai-md-quote">
                {block.lines.map((l, li) => (
                  <Fragment key={`${key}-${li}`}>
                    {renderInline(l, `${key}-${li}`, onOpenPreview)}
                    {li < block.lines.length - 1 && <br />}
                  </Fragment>
                ))}
              </blockquote>
            )
          case 'hr':
            return <hr key={key} className="ai-md-hr" />
          case 'table':
            return (
              <div key={key} className="ai-md-table-wrap">
                <table className="ai-md-table">
                  {block.header && block.header.length > 0 && (
                    <thead>
                      <tr>
                        {block.header.map((h, hi) => (
                          <th key={`${key}-h${hi}`}>{renderInline(h, `${key}-h${hi}`, onOpenPreview)}</th>
                        ))}
                      </tr>
                    </thead>
                  )}
                  <tbody>
                    {(block.rows ?? []).map((row, ri) => (
                      <tr key={`${key}-r${ri}`}>
                        {row.map((cell, ci) => (
                          <td key={`${key}-r${ri}-c${ci}`}>{renderInline(cell, `${key}-r${ri}-c${ci}`, onOpenPreview)}</td>
                        ))}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )
          default:
            return (
              <p key={key} className="ai-md-p">
                {block.lines.map((l, li) => (
                  <Fragment key={`${key}-${li}`}>
                    {renderInline(l, `${key}-${li}`, onOpenPreview)}
                    {li < block.lines.length - 1 && <br />}
                  </Fragment>
                ))}
              </p>
            )
        }
      })}
    </div>
  )
})

export default AiMarkdown
