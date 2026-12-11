import { memo, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Image, Space, Spin, Tooltip } from 'antd'
import {
  DownloadOutlined,
  ExpandOutlined,
  ExportOutlined,
  PictureOutlined,
  ReloadOutlined,
} from '@ant-design/icons'
import request from '@/utils/request'
import { isSafeImageSrc } from './aiPreviewUtils'

export interface AiImageCardProps {
  src: string
  alt?: string
  model?: string
  compact?: boolean
  onOpenWorkbench?: () => void
}

const AiImageCard = memo(function AiImageCard({
  src,
  alt,
  model,
  compact = false,
  onOpenWorkbench,
}: AiImageCardProps) {
  const { t } = useTranslation()
  const safe = isSafeImageSrc(src)
  const isInternalAuthImage = safe && src.startsWith('/api/v1/ai/images/')
  const [resolvedUrl, setResolvedUrl] = useState<string>(() => (isInternalAuthImage ? '' : src))
  const [loading, setLoading] = useState<boolean>(isInternalAuthImage)
  const [loadFailed, setLoadFailed] = useState<boolean>(false)
  const [reloadSeq, setReloadSeq] = useState<number>(0)

  useEffect(() => {
    if (!safe) return
    if (!isInternalAuthImage) {
      setResolvedUrl(src)
      setLoading(false)
      setLoadFailed(false)
      return
    }
    let active = true
    let objectUrl = ''
    setLoading(true)
    setLoadFailed(false)
    request
      .get<unknown, Blob>(src, { responseType: 'blob', silent: true })
      .then((blob) => {
        if (!active) return
        objectUrl = URL.createObjectURL(blob)
        setResolvedUrl(objectUrl)
        setLoading(false)
      })
      .catch(() => {
        if (!active) return
        setLoading(false)
        setLoadFailed(true)
      })
    return () => {
      active = false
      if (objectUrl) URL.revokeObjectURL(objectUrl)
    }
  }, [src, safe, isInternalAuthImage, reloadSeq])

  if (!safe) return null

  const handleDownload = async () => {
    try {
      let href = resolvedUrl
      let shouldRevoke = false
      if (!href && isInternalAuthImage) {
        const blob = await request.get<unknown, Blob>(src, { responseType: 'blob' })
        href = URL.createObjectURL(blob)
        shouldRevoke = true
      }
      if (!href) return
      const a = document.createElement('a')
      a.href = href
      a.download = `${(alt || 'ai-image').replace(/[^\w\u4e00-\u9fff-]+/g, '_').slice(0, 40)}.png`
      document.body.appendChild(a)
      a.click()
      document.body.removeChild(a)
      if (shouldRevoke) {
        setTimeout(() => URL.revokeObjectURL(href), 2000)
      }
    } catch {
      // ignore download failure
    }
  }

  return (
    <div className={`ai-img-card ${compact ? 'ai-img-card-compact' : ''}`}>
      <div className="ai-img-stage">
        {loading ? (
          <div className="ai-img-placeholder">
            <Spin size="small" />
            <span>{t('加载图片中…')}</span>
          </div>
        ) : loadFailed || !resolvedUrl ? (
          <div className="ai-img-placeholder">
            <PictureOutlined style={{ fontSize: 20, opacity: 0.6 }} />
            <span>{t('图片加载失败')}</span>
            <Button
              size="small"
              icon={<ReloadOutlined />}
              onClick={() => setReloadSeq((n) => n + 1)}
            >
              {t('重试')}
            </Button>
          </div>
        ) : (
          <Image
            src={resolvedUrl}
            alt={alt || t('AI 生成图片')}
            className="ai-img-el"
            preview={{ mask: t('点击放大预览') }}
            onError={() => setLoadFailed(true)}
          />
        )}
      </div>

      <div className="ai-img-bar">
        <span className="ai-img-caption" title={alt || t('AI 生成图片')}>
          <PictureOutlined />
          <span>{alt || t('AI 生成图片')}</span>
          {model && <span className="ai-img-model-badge">{model}</span>}
        </span>
        <Space size={4}>
          {onOpenWorkbench && (
            <Tooltip title={t('在预览面板打开')}>
              <Button type="text" size="small" icon={<ExpandOutlined />} onClick={onOpenWorkbench} />
            </Tooltip>
          )}
          <Tooltip title={t('下载图片')}>
            <Button
              type="text"
              size="small"
              icon={<DownloadOutlined />}
              disabled={!resolvedUrl}
              onClick={() => { void handleDownload() }}
            />
          </Tooltip>
          {!isInternalAuthImage && /^https?:\/\//i.test(src) && (
            <Tooltip title={t('新窗口打开')}>
              <Button
                type="text"
                size="small"
                icon={<ExportOutlined />}
                onClick={() => window.open(src, '_blank', 'noopener,noreferrer')}
              />
            </Tooltip>
          )}
        </Space>
      </div>
    </div>
  )
})

export default AiImageCard
