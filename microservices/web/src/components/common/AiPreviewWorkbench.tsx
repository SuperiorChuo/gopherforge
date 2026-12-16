import { memo, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Segmented, Space, Tooltip } from 'antd'
import {
  CheckOutlined,
  CloseOutlined,
  CodeOutlined,
  CopyOutlined,
  DesktopOutlined,
  DownloadOutlined,
  EyeOutlined,
  MobileOutlined,
  PictureOutlined,
  ReloadOutlined,
} from '@ant-design/icons'
import { message } from '@/utils/feedback'
import AiImageCard from './AiImageCard'
import {
  buildHtmlPreviewSrcDoc,
  buildJsRunnerSrcDoc,
  buildSvgPreviewSrcDoc,
  createPreviewBridgeToken,
  exportSvgAsPng,
  extensionForLanguage,
  parseCsvPreview,
  type AiPreviewArtifact,
  type ConsoleEntry,
} from './aiPreviewUtils'

export interface AiPreviewWorkbenchProps {
  artifact: AiPreviewArtifact
  onClose: () => void
}

const AiPreviewWorkbench = memo(function AiPreviewWorkbench({
  artifact,
  onClose,
}: AiPreviewWorkbenchProps) {
  const { t } = useTranslation()
  const [bridgeToken] = useState(createPreviewBridgeToken)
  const iframeRef = useRef<HTMLIFrameElement | null>(null)
  const [tab, setTab] = useState<'preview' | 'code'>('preview')
  const [viewport, setViewport] = useState<'desktop' | 'mobile'>('desktop')
  const [svgBg, setSvgBg] = useState<'checker' | 'light' | 'dark'>('checker')
  const [runSeq, setRunSeq] = useState(0)
  const [copied, setCopied] = useState(false)
  const [consoleLogs, setConsoleLogs] = useState<ConsoleEntry[]>([])

  const artifactKey = `${artifact.id}\0${artifact.code}\0${artifact.imageUrl ?? ''}`
  const [prevArtifactKey, setPrevArtifactKey] = useState(artifactKey)
  if (prevArtifactKey !== artifactKey) {
    setPrevArtifactKey(artifactKey)
    setTab('preview')
    setConsoleLogs([])
    setRunSeq((n) => n + 1)
  }

  useEffect(() => {
    if (artifact.kind !== 'html' && artifact.kind !== 'js') return
    const onMsg = (ev: MessageEvent) => {
      const frameWin = iframeRef.current?.contentWindow
      if (!frameWin || ev.source !== frameWin) return
      const payload = ev.data as { type?: string; token?: string; level?: string; text?: string } | null
      if (!payload || payload.type !== 'gf-preview-console' || payload.token !== bridgeToken) return
      const level = (['log', 'info', 'warn', 'error'].includes(payload.level || '')
        ? payload.level
        : 'log') as ConsoleEntry['level']
      setConsoleLogs((prev) => [...prev.slice(-49), { level, text: String(payload.text ?? '') }])
    }
    window.addEventListener('message', onMsg)
    return () => window.removeEventListener('message', onMsg)
  }, [artifact.kind, bridgeToken])

  const srcDoc = useMemo(() => {
    if (artifact.kind === 'svg') return buildSvgPreviewSrcDoc(artifact.code, svgBg)
    if (artifact.kind === 'html') return buildHtmlPreviewSrcDoc(artifact.code, bridgeToken)
    if (artifact.kind === 'js') return buildJsRunnerSrcDoc(artifact.code, bridgeToken)
    return ''
  }, [artifact.code, artifact.kind, bridgeToken, svgBg])

  const csvData = useMemo(
    () => (artifact.kind === 'csv' ? parseCsvPreview(artifact.code) : null),
    [artifact.code, artifact.kind],
  )

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(artifact.code)
      setCopied(true)
      message.success(t('代码已复制'))
      setTimeout(() => setCopied(false), 1800)
    } catch {
      message.error(t('复制失败'))
    }
  }

  const handleDownload = () => {
    const ext = extensionForLanguage(artifact.lang, artifact.kind)
    const blob = new Blob([artifact.code], { type: 'text/plain;charset=utf-8' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `ai-preview.${ext}`
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
    setTimeout(() => URL.revokeObjectURL(url), 2000)
  }

  return (
    <aside className="ai-workbench-panel" aria-label={t('实时预览工作台')}>
      <div className="ai-workbench-header">
        <div className="ai-workbench-title-group">
          <span className="ai-code-lang-pill">{artifact.lang}</span>
          <span className="ai-workbench-title" title={artifact.title}>{artifact.title}</span>
        </div>

        <Space size={4} wrap>
          {artifact.kind !== 'image' && (
            <Segmented
              size="small"
              value={tab}
              onChange={(v) => setTab(v as 'preview' | 'code')}
              options={[
                { value: 'preview', label: t('预览'), icon: <EyeOutlined /> },
                { value: 'code', label: t('代码'), icon: <CodeOutlined /> },
              ]}
            />
          )}
          {tab === 'preview' && (artifact.kind === 'html' || artifact.kind === 'js') && (
            <>
              <Segmented
                size="small"
                value={viewport}
                onChange={(v) => setViewport(v as 'desktop' | 'mobile')}
                options={[
                  { value: 'desktop', icon: <DesktopOutlined />, title: t('桌面视图') },
                  { value: 'mobile', icon: <MobileOutlined />, title: t('移动端视图') },
                ]}
              />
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
            </>
          )}
          {tab === 'preview' && artifact.kind === 'svg' && (
            <>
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
              <Tooltip title={t('导出 PNG')}>
                <Button
                  type="text"
                  size="small"
                  icon={<PictureOutlined />}
                  onClick={() => {
                    void exportSvgAsPng(artifact.code, 'ai-graphic.png').catch(() => {
                      message.error(t('导出 PNG 失败'))
                    })
                  }}
                />
              </Tooltip>
            </>
          )}
          {artifact.kind !== 'image' && (
            <>
              <Tooltip title={t('复制代码')}>
                <Button
                  type="text"
                  size="small"
                  icon={copied ? <CheckOutlined style={{ color: '#22c55e' }} /> : <CopyOutlined />}
                  onClick={() => { void handleCopy() }}
                />
              </Tooltip>
              <Tooltip title={t('下载文件')}>
                <Button type="text" size="small" icon={<DownloadOutlined />} onClick={handleDownload} />
              </Tooltip>
            </>
          )}
          <Tooltip title={t('关闭预览面板')}>
            <Button type="text" size="small" icon={<CloseOutlined />} onClick={onClose} />
          </Tooltip>
        </Space>
      </div>

      <div className="ai-workbench-body">
        {artifact.kind === 'image' && artifact.imageUrl ? (
          <div className="ai-workbench-image-stage">
            <AiImageCard src={artifact.imageUrl} alt={artifact.alt || artifact.title} />
          </div>
        ) : tab === 'code' ? (
          <pre className="ai-workbench-code">
            <code>{artifact.code}</code>
          </pre>
        ) : artifact.kind === 'csv' && csvData && csvData.header.length > 0 ? (
          <div className="ai-workbench-csv">
            <table className="ai-md-table">
              <thead>
                <tr>
                  {csvData.header.map((h, i) => <th key={i}>{h}</th>)}
                </tr>
              </thead>
              <tbody>
                {csvData.rows.map((row, ri) => (
                  <tr key={ri}>
                    {row.map((cell, ci) => <td key={ci}>{cell}</td>)}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <div className={`ai-workbench-frame-stage ${viewport === 'mobile' ? 'ai-workbench-frame-mobile' : ''}`}>
            <iframe
              ref={iframeRef}
              key={`${artifact.id}-${runSeq}-${svgBg}`}
              name={bridgeToken}
              title={artifact.title}
              sandbox={artifact.kind === 'svg' ? '' : 'allow-scripts'}
              srcDoc={srcDoc}
              className="ai-workbench-iframe"
            />
          </div>
        )}

        {tab === 'preview' && consoleLogs.length > 0 && (
          <div className="ai-preview-console ai-workbench-console">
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
    </aside>
  )
})

export default AiPreviewWorkbench
