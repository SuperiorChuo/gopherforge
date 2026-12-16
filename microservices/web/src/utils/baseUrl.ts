/**
 * 将应用内绝对路径（如 `/im/desk?cid=1` 或 `sw.js`）拼上 Vite 构建的 `BASE_URL`
 * （根路径 `/` 或子路径 `/gopherforge/`），供新标签页 `href` / `window.open`
 * 与 Service Worker 注册使用。
 */
export function withBaseUrl(
  path: string,
  base: string = (import.meta as ImportMeta & { env?: { BASE_URL?: string } }).env?.BASE_URL ?? '/',
): string {
  if (/^(?:[a-z][a-z\d+\-.]*:)?\/\//i.test(path)) return path
  const normalizedBase = base.endsWith('/') ? base : `${base}/`
  const trimmedPath = path.replace(/^\/+/, '')
  return `${normalizedBase}${trimmedPath}`
}
