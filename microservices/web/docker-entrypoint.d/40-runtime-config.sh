#!/bin/sh
set -eu

output=${GAK_RUNTIME_CONFIG_PATH:-/usr/share/nginx/html/runtime-config.js}
index_html=${GAK_INDEX_HTML_PATH:-$(dirname "$output")/index.html}
url=${CC_SIP_WSS_URL:-}

inline_into_index() {
  snippet="$1"
  [ -f "$index_html" ] || return 0
  # 仅在 index.html 存在占位符且目录可写时原地内联，消灭阻塞式 /runtime-config.js no-store RTT。
  if grep -q '<!--GAK_RUNTIME_CONFIG-->' "$index_html" && [ -w "$index_html" ]; then
    tmp="${index_html}.tmp.$$"
    awk -v s="<script>${snippet}</script>" '{
      idx = index($0, "<!--GAK_RUNTIME_CONFIG-->")
      if (idx > 0) {
        print substr($0, 1, idx - 1) s
      } else {
        print $0
      }
    }' "$index_html" > "$tmp" && mv "$tmp" "$index_html"
  fi
}

if [ -z "$url" ]; then
  payload='window.__GAK_RUNTIME_CONFIG__ = Object.freeze({});'
  printf '%s\n' "$payload" > "$output"
  inline_into_index "$payload"
  exit 0
fi

case "$url" in
  wss://*) ;;
  *)
    echo "[runtime-config] CC_SIP_WSS_URL 必须使用 wss://" >&2
    exit 1
    ;;
esac

# 生产证书必须绑定 DNS 名称，因此这里只接受常规 DNS URL 字符；同时排除
# 引号、反斜杠和控制字符，保证生成的 JavaScript 不可被配置值注入。
if ! printf '%s\n' "$url" | grep -Eq '^wss://[A-Za-z0-9._~:/?&=@%+-]+$'; then
  echo "[runtime-config] CC_SIP_WSS_URL 含不支持的字符" >&2
  exit 1
fi

payload="window.__GAK_RUNTIME_CONFIG__ = Object.freeze({\"ccSipWsUrl\":\"${url}\"});"
printf '%s\n' "$payload" > "$output"
inline_into_index "$payload"
