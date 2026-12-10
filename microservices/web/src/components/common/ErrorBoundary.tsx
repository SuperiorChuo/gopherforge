import { Component, Suspense, lazy, type ErrorInfo, type ReactNode } from 'react'
import i18n from '@/i18n/init'

// 崩溃兜底 UI 按需加载：正常路径不把 SpaceResult / dinggao / AntD Card+Alert 拖入首屏主包。
const ErrorBoundaryFallback = lazy(() => import('./ErrorBoundaryFallback'))

interface Props {
  children: ReactNode
  fallback?: ReactNode | ((error: Error | null, reset: () => void) => ReactNode)
  inline?: boolean
  title?: string
  description?: string
  resetKey?: string
  onError?: (error: Error, info: ErrorInfo) => void
}

interface State {
  hasError: boolean
  error: Error | null
  lastResetKey?: string
}

// 页面/组件抛错时兜底，避免整页白屏
export default class ErrorBoundary extends Component<Props, State> {
  state: State = { hasError: false, error: null, lastResetKey: this.props.resetKey }

  static getDerivedStateFromError(error: Error): Partial<State> {
    return { hasError: true, error }
  }

  static getDerivedStateFromProps(props: Props, state: State): Partial<State> | null {
    if (props.resetKey !== state.lastResetKey) {
      return state.hasError
        ? { hasError: false, error: null, lastResetKey: props.resetKey }
        : { lastResetKey: props.resetKey }
    }
    return null
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    this.props.onError?.(error, info)
  }

  handleReset = () => {
    this.setState({ hasError: false, error: null })
  }

  render() {
    if (this.state.hasError) {
      if (typeof this.props.fallback === 'function') {
        return this.props.fallback(this.state.error, this.handleReset)
      }
      if (this.props.fallback) {
        return this.props.fallback
      }
      const minimalFallback = (
        <div
          role="alert"
          style={{
            padding: this.props.inline ? '12px 16px' : '48px 24px',
            margin: this.props.inline ? '8px 0' : '0 auto',
            maxWidth: this.props.inline ? undefined : 480,
            textAlign: this.props.inline ? 'left' : 'center',
            color: 'var(--c-text, #e2e8f0)',
          }}
        >
          <div style={{ fontWeight: 600, marginBottom: 8 }}>
            {this.props.title || i18n.t(this.props.inline ? '模块渲染异常' : '页面出错了')}
          </div>
          <div style={{ fontSize: 13, opacity: 0.78, marginBottom: 14 }}>
            {this.props.description || this.state.error?.message || i18n.t('页面渲染发生异常，请刷新重试。如果反复出现请联系管理员。')}
          </div>
          <button
            type="button"
            onClick={() => {
              this.handleReset()
              if (!this.props.inline) window.location.reload()
            }}
            style={{
              padding: '6px 16px',
              borderRadius: 8,
              border: '1px solid rgba(99, 102, 241, 0.45)',
              background: '#6366f1',
              color: '#fff',
              cursor: 'pointer',
              fontSize: 13,
            }}
          >
            {i18n.t(this.props.inline ? '重试' : '刷新页面')}
          </button>
        </div>
      )
      return (
        <Suspense fallback={minimalFallback}>
          <ErrorBoundaryFallback
            inline={this.props.inline}
            title={this.props.title}
            description={this.props.description}
            error={this.state.error}
            onReset={this.handleReset}
          />
        </Suspense>
      )
    }
    return this.props.children
  }
}
