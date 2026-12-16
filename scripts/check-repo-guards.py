#!/usr/bin/env python3
"""仓库可执行架构/治理守卫：将关键架构、路由、配置与安全约束固化为自动化检查。

检查项：
1. Traefik 路由覆盖率：microservices/services/* 下每个 HTTP 服务必须同时在
   microservices/docker-stack.yml 中存在 `<svc>-service` 定义与 `traefik.http.routers.<svc>.rule`。
2. Swarm/Compose 隔离门控：microservices/docker-compose.yml 中全部应用服务与 frontend 必须挂
   `compose-fallback` profile，防止误跑 `docker compose up` 与 Swarm 副本撞车。
3. 前端 index.css 行数棘轮：microservices/web/src/index.css ≤ 500 行（新样式拆模块，不回退 13k 行巨石）。
4. 禁止将内部治理台账与真实环境文件纳入 Git 跟踪。
5. 活跃文档无已退役双下游指导：活跃工程文档不再指引开发已归档旧仓。
6. （可选 `--local`）主仓安全门禁：验证 `origin` push URL 为 `no_push` 且 `core.hooksPath=scripts/git-hooks`。
"""

from __future__ import annotations

import argparse
import importlib.util
from pathlib import Path
import re
import subprocess
import sys

NON_HTTP_SERVICE_DIRS = {"shared", "api", "migrator", "cmd", "internal"}
INDEX_CSS_MAX_LINES = 500
FORBIDDEN_TRACKED_BASENAMES = {
    "GAPS.md",
    ".env",
    ".env.local",
}
ACTIVE_DOC_RELS = (
    "CONTRIBUTING.md",
    "LOCAL_SETUP.md",
    "microservices/README.md",
    "docs/ENGINEERING.md",
    "docs/PRODUCT_LINES.md",
    "docs/development/API_CONTRACT.md",
    "docs/development/MIGRATIONS.md",
)
STALE_RETIRED_PATTERNS = (
    re.compile(r"\.\./go-admin-kit-monolith"),
    re.compile(r"\.\./go-admin-kit-micro"),
    re.compile(r"\bmonolith/server/"),
)


def is_http_service(path: Path) -> bool:
    # The file service creates this ignored runtime directory during local tests.
    if path.name == "uploads" and not (path / "cmd").exists():
        return False
    return path.is_dir() and not path.name.startswith(".") and path.name not in NON_HTTP_SERVICE_DIRS


def check_traefik_service_parity(root: Path) -> list[str]:
    errors: list[str] = []
    services_dir = root / "microservices/services"
    stack_file = root / "microservices/docker-stack.yml"
    if not services_dir.is_dir() or not stack_file.is_file():
        return [f"缺少服务目录或 Swarm 栈定义：{services_dir} / {stack_file}"]

    stack_text = stack_file.read_text(encoding="utf-8")
    stack_services = set(re.findall(r"^  ([a-zA-Z0-9_-]+):$", stack_text, re.MULTILINE))
    traefik_routers = set(re.findall(r"traefik\.http\.routers\.([a-zA-Z0-9_-]+)\.rule", stack_text))

    for entry in sorted(services_dir.iterdir()):
        if not is_http_service(entry):
            continue
        svc = entry.name
        if f"{svc}-service" not in stack_services:
            errors.append(f"服务 {svc} 缺少 microservices/docker-stack.yml 中的 {svc}-service 定义")
        if svc not in traefik_routers:
            errors.append(f"服务 {svc} 缺少 microservices/docker-stack.yml 中的 traefik.http.routers.{svc}.rule")
    return errors


def check_compose_fallback_profiles(root: Path) -> list[str]:
    errors: list[str] = []
    compose_file = root / "microservices/docker-compose.yml"
    services_dir = root / "microservices/services"
    if not compose_file.is_file() or not services_dir.is_dir():
        return [f"缺少 docker-compose.yml 或服务目录：{compose_file}"]

    expected_gated = {
        f"{p.name}-service"
        for p in services_dir.iterdir()
        if is_http_service(p)
    }
    expected_gated.add("frontend")

    service_blocks: dict[str, str] = {}
    current_service: str | None = None
    in_services = False
    buf: list[str] = []
    for line in compose_file.read_text(encoding="utf-8").splitlines():
        if re.match(r"^[a-zA-Z0-9_-]+:", line):
            if current_service is not None:
                service_blocks[current_service] = "\n".join(buf)
                current_service = None
                buf = []
            in_services = line.startswith("services:")
            continue
        if in_services:
            m = re.match(r"^  ([a-zA-Z0-9_-]+):$", line)
            if m:
                if current_service is not None:
                    service_blocks[current_service] = "\n".join(buf)
                current_service = m.group(1)
                buf = []
            elif current_service is not None:
                buf.append(line)
    if current_service is not None:
        service_blocks[current_service] = "\n".join(buf)

    for svc in sorted(expected_gated):
        block = service_blocks.get(svc)
        if block is None:
            continue
        if "compose-fallback" not in block:
            errors.append(f"docker-compose.yml 中应用服务 {svc} 未挂 compose-fallback profile（会与 Swarm 副本撞车）")
    return errors


def check_index_css_ratchet(root: Path, max_lines: int = INDEX_CSS_MAX_LINES) -> list[str]:
    css_path = root / "microservices/web/src/index.css"
    if not css_path.is_file():
        return [f"前端全局样式不存在：{css_path}"]
    line_count = len(css_path.read_text(encoding="utf-8").splitlines())
    if line_count > max_lines:
        return [f"microservices/web/src/index.css 行数 {line_count} 超过棘轮上限 {max_lines}（新样式应拆至独立样式模块）"]
    return []


def _load_release_hygiene():
    hygiene_path = Path(__file__).resolve().parent / "release-hygiene.py"
    if not hygiene_path.is_file():
        return None
    spec = importlib.util.spec_from_file_location("release_hygiene", hygiene_path)
    if spec is None or spec.loader is None:
        return None
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def check_tracked_forbidden_files(root: Path) -> list[str]:
    if not (root / ".git").exists():
        return []
    res = subprocess.run(
        ["git", "-C", str(root), "ls-files"],
        text=True,
        capture_output=True,
        check=False,
    )
    if res.returncode != 0:
        return [f"git ls-files 执行失败：{res.stderr.strip()}"]
    hygiene = _load_release_hygiene()
    errors: list[str] = []
    for rel in res.stdout.splitlines():
        base = Path(rel).name
        is_forbidden = base in FORBIDDEN_TRACKED_BASENAMES or (
            base == ".env" or (base.startswith(".env.") and base != ".env.example")
        )
        if not is_forbidden and hygiene is not None:
            is_forbidden = (
                base in hygiene.INTERNAL_NAMES
                or bool(hygiene.INTERNAL_REFERENCE.search(base.encode("utf-8")))
            )
        if is_forbidden:
            errors.append(f"禁止将本地台账或真实环境文件纳入 Git 跟踪：{rel}")
    return errors


def check_no_stale_retired_refs(root: Path) -> list[str]:
    errors: list[str] = []
    for rel in ACTIVE_DOC_RELS:
        p = root / rel
        if not p.is_file():
            continue
        text = p.read_text(encoding="utf-8")
        for idx, line in enumerate(text.splitlines(), 1):
            for pat in STALE_RETIRED_PATTERNS:
                if pat.search(line):
                    errors.append(f"活跃文档仍残留已退役下游仓引用 {rel}:{idx}: {line.strip()}")
                    break
    return errors


def check_local_git_guards(root: Path) -> list[str]:
    errors: list[str] = []
    hooks = subprocess.run(
        ["git", "-C", str(root), "config", "--get", "core.hooksPath"],
        text=True,
        capture_output=True,
        check=False,
    )
    if hooks.stdout.strip() != "scripts/git-hooks":
        errors.append(f"本仓 core.hooksPath 应为 scripts/git-hooks，实际为 {hooks.stdout.strip()!r}")

    push_url = subprocess.run(
        ["git", "-C", str(root), "remote", "get-url", "--push", "origin"],
        text=True,
        capture_output=True,
        check=False,
    )
    if push_url.returncode == 0 and push_url.stdout.strip() != "no_push":
        errors.append(f"主仓 origin push URL 必须为 no_push（防误推私有历史），实际为 {push_url.stdout.strip()!r}")
    return errors


def run_all_checks(root: Path, include_local: bool = False) -> list[str]:
    errors: list[str] = []
    errors.extend(check_traefik_service_parity(root))
    errors.extend(check_compose_fallback_profiles(root))
    errors.extend(check_index_css_ratchet(root))
    errors.extend(check_tracked_forbidden_files(root))
    errors.extend(check_no_stale_retired_refs(root))
    if include_local:
        errors.extend(check_local_git_guards(root))
    return errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="检查仓库可执行架构与治理守卫")
    parser.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument("--local", action="store_true", help="附加检查本机 core.hooksPath 与 origin=no_push")
    args = parser.parse_args(argv)

    errors = run_all_checks(args.root, include_local=args.local)
    if errors:
        for err in errors:
            print(f"❌ {err}", file=sys.stderr)
        return 1
    print("✅ 仓库架构与治理守卫全绿")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
