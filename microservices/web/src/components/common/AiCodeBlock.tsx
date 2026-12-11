import { memo, useEffect, useId, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Modal, Segmented, Space, Tooltip } from 'antd'
import {
  CheckOutlined,
  CodeOutlined,
  CopyOutlined,
  DownloadOutlined,
  ExpandOutlined,
  EyeOutlined,
  PictureOutlined,
  PlayCircleOutlined,
  ReloadOutlined,
} from '@ant-design/icons'
import { message } from '@/utils/feedback'
import {
  buildHtmlPreviewSrcDoc,
  buildJsRunnerSrcDoc,
  buildSvgPreviewSrcDoc,
  detectCodePreviewKind,
  extensionForLanguage,
  isHtmlComplete,
  isSvgComplete,
  normalizeSvgMarkup,
  parseCsvPreview,
  type AiPreviewArtifact,
} from './aiPreviewUtils'

export interface ConsoleEntry {
  level: 'log' | 'info' | 'warn' | 'error'
  text: string
}

export interface AiCodeBlockProps {
  code: string
  lang?: string
  closed?: boolean
  streaming?: boolean
  blockId: string
  onOpenPreview?: (artifact: AiPreviewArtifact) => void
}

function downloadBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  setTimeout(() => URL.revokeObjectURL(url), 2000)
}

export async function exportSvgAsPng(svgCode: string, filename = 'ai-graphic.png'): Promise<void> {
  const svg = normalizeSvgMarkup(svgCode)
  const svgBlob = new Blob([svg], { type: 'image/svg+xml;charset=utf-8' })
  const url = URL.createObjectURL(svgBlob)
  try {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const el = new window.Image()
      el.onload = () => resolve(el)
      el.onerror = () => reject(new Error('svg render failed'))
      el.src = url
    })
    const width = Math.max(img.naturalWidth || 640, 320)
    const height = Math.max(img.naturalHeight || 640, 320)
    const scale = 2
    const canvas = document.createElement('canvas')
    canvas.width = Math.min(width * scale, 4096)
    canvas.height = Math.min(height * scale, 4096)
    const ctx = canvas.getContext('2d')
    if (!ctx) throw new Error('canvas unavailable')
    ctx.scale(canvas.width / width, canvas.height / height)
    ctx.drawImage(img, 0, 0, width, height)
    const pngBlob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/png'))
    if (!pngBlob) throw new Error('png export failed')
    downloadBlob(pngBlob, filename)
  } finally {
    URL.revokeObjectURL(url)
  }
}

const AiCodeBlock = memo(function AiCodeBlock({
  code,
  lang,
  closed = true,
  streaming = false,
  blockId,
  onOpenPreview,
}: AiCodeBlockProps) {
  const { t } = useTranslation()
  const bridgeToken = useId()
  const previewKind = useMemo(() => detectCodePreviewKind(lang, code), [lang, code])
  const canAutoPreview = useMemo(() => {
    if (previewKind === 'svg') return isSvgComplete(code)
    if (previewKind === 'html') return !streaming && isHtmlComplete(code, closed)
    return false
  }, [previewKind, code, closed, streaming])

  const [userViewMode, setUserViewMode] = useState<'preview' | 'code' | null>(null)
  const [svgBg, setSvgBg] = useState<'checker' | 'light' | 'dark'>('checker')
  const [copied, setCopied] = useState(false)
  const [runSeq, setRunSeq] = useState(0)
  const [consoleLogs, setConsoleLogs] = useState<ConsoleEntry[]>([])
  const [modalOpen, setModalOpen] = useState(false)

  const viewMode: 'preview' | 'code' =
    userViewMode ?? (canAutoPreview ? 'preview' : 'code')

  useEffect(() => {
    if (viewMode !== 'preview' && !modalOpen) return
    if (previewKind !== 'html' && previewKind !== 'js') return
    const onMsg = (ev: MessageEvent) => {
      const payload = ev.data as { type?: string; token?: string; level?: string; text?: string } | null
      if (!payload || payload.type !== 'gf-preview-console' || payload.token !== bridgeToken) return
      const level = (['log', 'info', 'warn', 'error'].includes(payload.level || '')
        ? payload.level
        : 'log') as ConsoleEntry['level']
      setConsoleLogs((prev) => [...prev.slice(-39), { level, text: String(payload.text ?? '') }])
    }
    window.addEventListener('message', onMsg)
    return () => window.removeEventListener('message', onMsg)
  }, [bridgeToken, modalOpen, previewKind, viewMode])

  const lineCount = useMemo(() => (code ? code.split('\n').length : 0), [code])
  const displayLang = (lang || previewKind || 'text').toLowerCase()

  const srcDoc = useMemo(() => {
    if (!previewKind) return ''
    if (previewKind === 'svg') return buildSvgPreviewSrcDoc(code, svgBg)
    if (previewKind === 'html') return buildHtmlPreviewSrcDoc(code, bridgeToken)
    if (previewKind === 'js') return buildJsRunnerSrcDoc(code, bridgeToken)
    return ''
  }, [bridgeToken, code, previewKind, svgBg])

  const csvData = useMemo(
    () => (previewKind === 'csv' ? parseCsvPreview(code) : null),
    [code, previewKind],
  )

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(code)
      setCopied(true)
      message.success(t('代码已复制'))
      setTimeout(() => setCopied(false), 1800)
    } catch {
      message.error(t('复制失败'))
    }
  }

  const handleDownloadCode = () => {
    const ext = extensionForLanguage(lang, previewKind)
    const mime = ext === 'svg' ? 'image/svg+xml;charset=utf-8' : ext === 'html' ? 'text/html;charset=utf-8' : 'text/plain;charset=utf-8'
    downloadBlob(new Blob([code], { type: mime }), `ai-code.${ext}`)
  }

  const handleExportPng = async () => {
    try {
      await exportSvgAsPng(code, 'ai-graphic.png')
    } catch {
      message.error(t('导出 PNG 失败'))
    }
  }

  const handleExpand = () => {
    if (onOpenPreview && previewKind) {
      onOpenPreview({
        id: blockId,
        kind: previewKind,
        title: previewKind === 'svg'
          ? t('SVG 图形预览')
          : previewKind === 'html'
            ? t('HTML 实时预览')
            : previewKind === 'js'
              ? t('JavaScript 运行预览')
              : `${displayLang.toUpperCase()} ${t('预览')}`,
        lang: displayLang,
        code,
      })
      return
    }
    setConsoleLogs([])
    setModalOpen(true)
  }

  const renderPreviewBody = (tall = false) => {
    if (previewKind === 'svg') {
      return (
        <div className="ai-preview-wrap">
          <div className="ai-preview-subbar">
            <Space size={6}>
              <Segmented
                size="small"
                value={svgBg}
                onChange={(v) => setSvgBg(v as 'checker' | 'light' | 'dark')}
                options={[
                  { value: 'checker', label: t('网格') },
                  { value: 'light', label: t('浅色') },
                  { value: 'dark', label: t('深色') },
                ]}
              />
            </Space>
            <Space size={4}>
              <Button size="small" type="text" icon={<PictureOutlined />} onClick={() => { void handleExportPng() }}>
                {t('导出 PNG')}
              </Button>
              <Button size="small" type="text" icon={<DownloadOutlined />} onClick={handleDownloadCode}>
                {t('下载 SVG')}
              </Button>
            </Space>
          </div>
          <iframe
            key={`svg-${runSeq}-${svgBg}`}
            title={t('SVG 预览')}
            sandbox=""
            srcDoc={srcDoc}
            className={`ai-preview-iframe ai-preview-iframe-svg ${tall ? 'ai-preview-iframe-tall' : ''}`}
          />
        </div>
      )
    }

    if (previewKind === 'html' || previewKind === 'js') {
      return (
        <div className="ai-preview-wrap">
          <iframe
            key={`${previewKind}-${runSeq}`}
            title={previewKind === 'html' ? t('HTML 沙箱预览') : t('JS 沙箱运行')}
            sandbox={previewKind === 'html' ? 'allow-scripts allow-forms allow-modals allow-popups' : 'allow-scripts'}
            srcDoc={srcDoc}
            className={`ai-preview-iframe ${previewKind === 'js' ? 'ai-preview-iframe-js' : 'ai-preview-iframe-html'} ${tall ? 'ai-preview-iframe-tall' : ''}`}
          />
          {consoleLogs.length > 0 && (
            <div className="ai-preview-console">
              <div className="ai-preview-console-head">
                <span>{t('控制台输出 ({{n}})', { n: consoleLogs.length })}</span>
                <Button size="small" type="link" onClick={() => setConsoleLogs([])} style={{ padding: 0, height: 'auto' }}>
                  {t('清空')}
                </Button>
              </div>
              <div className="ai-preview-console-body">
                {consoleLogs.map((entry, i) => (
                  <div key={i} className={`ai-preview-console-line ai-preview-console-${entry.level}`}>
                    <span className="ai-preview-console-lvl">[{entry.level}]</span>
                    <span>{entry.text}</span>
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>
      )
    }

    if (previewKind === 'csv' && csvData && csvData.header.length > 0) {
      return (
        <div className="ai-md-table-wrap" style={{ margin: 0, borderRadius: 0, border: 'none' }}>
          <table className="ai-md-table">
            <thead>
              <tr>
                {csvData.header.map((h, i) => (
                  <th key={i}>{h}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {csvData.rows.map((row, ri) => (
                <tr key={ri}>
                  {row.map((cell, ci) => (
                    <td key={ci}>{cell}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )
    }

    return (
      <pre className="ai-code-body">
        <code>{code}</code>
      </pre>
    )
  }

  return (
    <div className="ai-code-card glass-well">
      <div className="ai-code-header">
        <div className="ai-code-meta">
          <span className="ai-code-lang-pill">{displayLang}</span>
          <span className="ai-code-lines">{t('{{n}} 行', { n: lineCount })}</span>
        </div>

        <Space size={4} wrap>
          {previewKind && (
            <Segmented
              size="small"
              value={viewMode}
              onChange={(v) => {
                const next = v as 'preview' | 'code'
                if (next === 'preview') {
                  setConsoleLogs([])
                  setRunSeq((n) => n + 1)
                }
                setUserViewMode(next)
              }}
              options={[
                {
                  value: 'preview',
                  label: previewKind === 'js' ? t('运行') : t('预览'),
                  icon: previewKind === 'js' ? <PlayCircleOutlined /> : <EyeOutlined />,
                },
                {
                  value: 'code',
                  label: t('代码'),
                  icon: <CodeOutlined />,
                },
              ]}
            />
          )}
          {previewKind && viewMode === 'preview' && (previewKind === 'html' || previewKind === 'js') && (
            <Tooltip title={t('重新运行')}>
              <Button
                type="text"
                size="small"
                icon={<ReloadOutlined />}
                onClick={() => {
                  setConsoleLogs([])
                  setRunSeq((n) => n + 1)
                }}
              />
            </Tooltip>
          )}
          {previewKind && (
            <Tooltip title={t('在预览面板打开')}>
              <Button type="text" size="small" icon={<ExpandOutlined />} onClick={handleExpand} />
            </Tooltip>
          )}
          <Tooltip title={t('复制代码')}>
            <Button
              type="text"
              size="small"
              icon={copied ? <CheckOutlined style={{ color: '#22c55e' }} /> : <CopyOutlined />}
              onClick={() => { void handleCopy() }}
            />
          </Tooltip>
          <Tooltip title={t('下载文件')}>
            <Button type="text" size="small" icon={<DownloadOutlined />} onClick={handleDownloadCode} />
          </Tooltip>
        </Space>
      </div>

      {previewKind && viewMode === 'preview' ? (
        renderPreviewBody(false)
      ) : (
        <pre className="ai-code-body">
          <code>{code}</code>
        </pre>
      )}

      <Modal
        title={`${displayLang.toUpperCase()} · ${t('沙箱实时预览')}`}
        open={modalOpen}
        onCancel={() => setModalOpen(false)}
        footer={null}
        width="min(980px, calc(100vw - 32px))"
        destroyOnHidden
      >
        {renderPreviewBody(true)}
      </Modal>
    </div>
  )
})

export default AiCodeBlock
