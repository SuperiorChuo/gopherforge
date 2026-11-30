#!/usr/bin/env bash
# build-info.sh — 生成构建指纹（部署可观测性）：
#   仓根 BUILD_INFO.json                  —— swarm-redeploy 开头打印，标识"这次构建用的是哪份源码"
#   microservices/web/public/version.json —— 随 vite 拷进 dist 根，部署后 curl :13100/version.json 即知线上版本
# 调用方：dev-sync-core.sh（连续同步时指纹变化才重写）、fast-deploy.sh（本机 npm build 前）。
# 两个产物均 gitignored；dirty>0 表示构建自脏树（先部署验证后 commit 的常规流程），非异常。
# 部署后可读取 version.json 并与 BUILD_INFO.json 比对，确认运行中的构建版本。
# 用法：bash scripts/build-info.sh [-q]   # -q 静默（守护循环用）
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"

sha="$(git -C "$ROOT" rev-parse --short=12 HEAD 2>/dev/null || echo unknown)"
branch="$(git -C "$ROOT" rev-parse --abbrev-ref HEAD 2>/dev/null || echo unknown)"
# wc -l 空输入稳定出 0 且退出码恒 0（grep -c 空输入退出码 1，set -e 下会炸）
dirty="$(git -C "$ROOT" status --porcelain 2>/dev/null | wc -l | tr -d ' ')"
info="{\"sha\":\"$sha\",\"branch\":\"$branch\",\"dirty\":$dirty,\"generated_at\":\"$(date -u +%Y-%m-%dT%H:%M:%SZ)\"}"

printf '%s\n' "$info" > "$ROOT/BUILD_INFO.json"
printf '%s\n' "$info" > "$ROOT/microservices/web/public/version.json"
[ "${1:-}" = "-q" ] || echo "[build-info] $info"
