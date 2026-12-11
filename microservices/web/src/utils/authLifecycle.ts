// 轻量级登录态变更广播（解耦 Redux store 与按需懒加载模块，如全局 WebPhoneStore）。
// 登出或切换账号/租户时由 store 统一通知，已挂载的长连接模块可就地注销并清缓存，
// 同时避免把重型业务模块静态打包进入口 chunk。

type SessionResetListener = () => void

const resetListeners = new Set<SessionResetListener>()

export function onAuthSessionReset(listener: SessionResetListener): () => void {
  resetListeners.add(listener)
  return () => {
    resetListeners.delete(listener)
  }
}

export function notifyAuthSessionReset(): void {
  resetListeners.forEach((listener) => {
    try {
      listener()
    } catch {
      /* 单个模块清理异常不阻断其余模块 */
    }
  })
}
