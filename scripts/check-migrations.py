#!/usr/bin/env python3
"""Goose SQL 迁移硬门禁：强制校验编号、结构与安全建表规则。

强制校验：
1. 文件名必须符合 ^[0-9]{6}_[a-z0-9_]+\\.sql$ 且无重复 6 位版本号。
2. 每份迁移必须包含 `-- +goose Up` 指令。
3. v2.0.0 干净基线后（编号 > 000001）新建业务/引擎表（ai_/agent_/bpm_/cc_/im_/notify_/ticket_）
   必须显式限定业务 schema（`<domain>_svc.`），禁止裸表或 `public.`。
4. 编号 > 000004 的新增表强制审计/审批表 reason 非空默认与 tenant_id 索引约束。
"""

from __future__ import annotations

import argparse
from pathlib import Path
import re
import sys

MIGRATION_NAME_RE = re.compile(r"^([0-9]{6})_([a-z0-9_]+)\.sql$")
RESERVED_GAPS: set[str] = set()
SCHEMA_CUTOFF = 1
STRICT_TABLE_CUTOFF = 4

BUSINESS_TABLE_PREFIXES = (
    ("ai_", "ai_svc"),
    ("agent_", "ai_svc"),
    ("bpm_", "bpm_svc"),
    ("cc_", "cc_svc"),
    ("im_", "im_svc"),
    ("notify_", "notify_svc"),
    ("ticket_", "ticket_svc"),
)

CREATE_TABLE_RE = re.compile(
    r"\bCREATE\s+(?:UNLOGGED\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?"
    r'((?:"?[A-Za-z_][A-Za-z0-9_]*"?\.)?"?[A-Za-z_][A-Za-z0-9_]*"?)',
    re.IGNORECASE,
)


def strip_sql_comments(sql: str) -> str:
    """移除 /* ... */ 块注释与 -- 行注释（保留 +goose 指令供单独检查）。"""
    no_block = re.sub(r"/\*.*?\*/", " ", sql, flags=re.DOTALL)
    return re.sub(r"--[^\n]*", "", no_block)


def expected_business_schema(table_name: str) -> str | None:
    lowered = table_name.lower()
    for prefix, schema in BUSINESS_TABLE_PREFIXES:
        if lowered.startswith(prefix):
            return schema
    return None


def check_migrations_dir(mig_dir: Path) -> list[str]:
    errors: list[str] = []
    if not mig_dir.is_dir():
        return [f"迁移目录不存在：{mig_dir}"]

    sql_files = sorted(mig_dir.glob("*.sql"))
    if not sql_files:
        return [f"迁移目录为空：{mig_dir}"]

    reserved_gaps = RESERVED_GAPS
    schema_cutoff = SCHEMA_CUTOFF
    strict_table_cutoff = STRICT_TABLE_CUTOFF

    seen_versions: dict[str, list[str]] = {}
    for path in sql_files:
        if path.is_symlink():
            errors.append(f"禁止符号链接迁移文件：{path.name}")
            continue
        match = MIGRATION_NAME_RE.match(path.name)
        if not match:
            errors.append(f"迁移文件名不合规（应为 NNNNNN_slug.sql）：{path.name}")
            continue

        version = match.group(1)
        version_num = int(version)
        seen_versions.setdefault(version, []).append(path.name)

        if version in reserved_gaps:
            errors.append(f"禁止回填历史缺号 {version}：{path.name}")

        raw_sql = path.read_text(encoding="utf-8")
        if "-- +goose Up" not in raw_sql:
            errors.append(f"迁移缺少 `-- +goose Up` 指令：{path.name}")

        if version_num > schema_cutoff:
            # 仅检查 Up 段中的 CREATE TABLE（不误伤 Down 段或注释）
            up_section = raw_sql.split("-- +goose Down", 1)[0]
            clean_sql = strip_sql_comments(up_section)
            for table_match in CREATE_TABLE_RE.finditer(clean_sql):
                ident = table_match.group(1).replace('"', "")
                if "." in ident:
                    schema, tbl = ident.split(".", 1)
                    want_schema = expected_business_schema(tbl)
                    if want_schema and schema.lower() != want_schema:
                        errors.append(
                            f"{path.name}: 业务表 {tbl} 必须建在 {want_schema} schema，实际为 {schema}.{tbl}"
                        )
                else:
                    want_schema = expected_business_schema(ident)
                    if want_schema:
                        errors.append(
                            f"{path.name}: 业务表 {ident} 缺少 schema 前缀，必须写为 {want_schema}.{ident}"
                        )

        # 编号 > 000090 的新增表强化约束（来自消融实验反复失败模式固化）：
        # 1) 审计/审批表 (*_audit / *_approvals) 的 reason 列禁止 DEFAULT ''（防止库层写入空白原因）；
        # 2) 含 tenant_id 列的新建表必须在同迁移内建立含 tenant_id 的索引（防租户全表扫描）。
        if version_num > strict_table_cutoff:
            up_section = raw_sql.split("-- +goose Down", 1)[0]
            clean_sql = strip_sql_comments(up_section)
            for tbl_match in CREATE_TABLE_RE.finditer(clean_sql):
                ident = tbl_match.group(1).replace('"', "")
                base_tbl = ident.split(".", 1)[-1].lower()
                # Extract parenthesized table body
                open_idx = clean_sql.find("(", tbl_match.end())
                if open_idx < 0:
                    continue
                depth = 0
                close_idx = -1
                for i in range(open_idx, len(clean_sql)):
                    if clean_sql[i] == "(":
                        depth += 1
                    elif clean_sql[i] == ")":
                        depth -= 1
                        if depth == 0:
                            close_idx = i
                            break
                if close_idx < 0:
                    continue
                body = clean_sql[open_idx + 1 : close_idx]
                if base_tbl.endswith("_audit") or base_tbl.endswith("_approvals"):
                    if re.search(r"\breason\b[^,\n]*\bDEFAULT\s*''", body, re.IGNORECASE):
                        errors.append(
                            f"{path.name}: 审计/审批表 {ident} 的 reason 列禁止 DEFAULT ''（强制非空原因）"
                        )
                if re.search(r"\btenant_id\b", body, re.IGNORECASE):
                    has_tenant_idx = bool(
                        re.search(
                            rf"CREATE\s+(?:UNIQUE\s+)?INDEX\b[^;]*\b{re.escape(base_tbl)}\b[^;]*\([^)]*\btenant_id\b",
                            clean_sql,
                            re.IGNORECASE | re.DOTALL,
                        )
                    )
                    if not has_tenant_idx:
                        errors.append(
                            f"{path.name}: 含 tenant_id 的新建表 {ident} 必须在同迁移内创建包含 tenant_id 的索引"
                        )

    for version, names in sorted(seen_versions.items()):
        if len(names) > 1:
            errors.append(f"迁移版本号重复 {version}: {', '.join(names)}（请使用递增唯一 6 位版本号）")

    return errors


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="检查 goose SQL 迁移编号与业务 schema 规范")
    parser.add_argument(
        "--dir",
        type=Path,
        default=Path(__file__).resolve().parents[1] / "microservices/services/monitor/migrations",
        help="迁移目录路径",
    )
    args = parser.parse_args(argv)
    errors = check_migrations_dir(args.dir)
    if errors:
        for err in errors:
            print(f"❌ {err}", file=sys.stderr)
        return 1
    print(f"✅ SQL 迁移规范检查通过（{args.dir}）")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
