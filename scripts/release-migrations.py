#!/usr/bin/env python3
"""冻结公开 SQL 的编号与原文；仅检查历史身份，不替代真实数据库升级演练。"""

import argparse
import hashlib
import os
from pathlib import Path
import re
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
MIGRATION_PATH = "microservices/services/monitor/migrations"
# v2.0.0–v2.2.0 已发布历史迁移（000001..000018，共 18 份 SQL）：冻结原文 SHA-256，后续仅允许编号 > 000018 向前追加。
V2_BASELINE_LABEL = "v2.2.0-frozen-baseline"
V2_BASELINE_SHA256 = {
    "000001_init_core_schema.sql": "84514893928f3d39d5e1e735fa561f9012b7246095c6915173be046f44c625f4",
    "000002_init_audit_monitor_schema.sql": "b21d118e52a1c508153022ff4021ea381489990b671fa7c2748c3af594afea3a",
    "000003_init_ai_agent_schema.sql": "03ab7ea576ee6281aabbae277437a4037e36bea6e3b8a9fe4842ad3c43b559ba",
    "000004_init_seed_data.sql": "8d3f9486c0b018bda03383ce9d9456d4c879be34d88fb12b37ea4f97a40c34f2",
    "000005_personal_access_tokens.sql": "62170e70b61756954bb99d1dff38a7ccd9fa3c61643b40b2342f83fd3c31532b",
    "000006_ai_wave2_infra.sql": "d24056321a26bfa9c06a078dbd150a56f59efcc8a996250bf52b09b32f67cb2f",
    "000007_hr_org_chart.sql": "96b8139543130940debed16796edbe03f7c7b2e24555fdc5288b32f4bd0b376d",
    "000008_auth_sso_otp_oidc.sql": "48f7c03813fd11b115799ae744dd414210ad387773e8cabae25f4f275704a528",
    "000009_auth_passkey_stepup.sql": "cb3b169dfce448a5663324e6a243b4464f3ed3fa508347abea9827a0f05f2960",
    "000010_ai_generated_images.sql": "2ccdd531dfde48408371525743f8779bf9bd1caf39b95894381a769989161308",
    "000011_im_upgrade.sql": "1381e404b420ca51ed8f02420d21393ca3342aaba3bb8adffc140405a487a6f4",
    "000012_im_phase2.sql": "66c0b75528f17f839775deade6acbee2974492eab3ef8b0601bffb453cd0faa6",
    "000013_ticket_upgrade.sql": "53ba9018dc79df49a40b5f7523b96b5fba8b7cea0c1da9fa66e944ed206a0ee2",
    "000014_ai_kb_agent_studio.sql": "f37b9769838d011a7f95c02025620b52bf49bd3d99c31c5f775ad8ff02440275",
    "000015_bpm_upgrade.sql": "57af0889cf8b61cdbf2a5809da7433426e7c23b0806a1833e777fad865d418ee",
    "000016_cc_upgrade.sql": "5af881c264e8d0c4d10127ddad46cfb9f62d0496ad0bb5750513a21d474f3acc",
    "000017_notify_monitor_upgrade.sql": "c73528fb388490578a863a68c657c7bfb708eb5114a6a4362673b1e20b557e67",
    "000018_audit_system_file_upgrade.sql": "b49e592d307161417d06b04dcfdc1f081ed513a3de5648192e5018e675830c3c",
}
PUBLIC_BASELINE = "26118eae783e12a3d9f5f24bcae9908a5eaaedcc"
SQL_NAME = re.compile(r"([0-9]{6})_[a-z0-9_]+\.sql\Z")


def load_baseline(repository: Path, commit: str = PUBLIC_BASELINE) -> dict:
    # 不继承外部 GIT_DIR/index/replace 设置，避免把其他工作区误认作身份真源。
    env = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}
    env.update(GIT_NO_LAZY_FETCH="1", GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull)

    def git(*args):
        try:
            return subprocess.run(
                ["git", "--no-replace-objects", "-C", str(repository), *args],
                env=env, capture_output=True, check=True, timeout=30,
            ).stdout
        except (OSError, subprocess.SubprocessError) as error:
            # 不打印 Git 原始输出或 SQL；浅克隆缺基线不能静默通过，也不自动联网补取。
            raise ValueError("基线 Git 对象不可读取；请在获准入口取得完整公开历史") from error

    paths = git("ls-tree", "-rz", "--name-only", commit, "--", MIGRATION_PATH).decode("utf-8").split("\0")
    expected = {}
    for path in paths:
        file = Path(path)
        if not file.name.lower().endswith(".sql"):
            continue
        if str(file.parent) != MIGRATION_PATH or not SQL_NAME.fullmatch(file.name):
            raise ValueError("公开基线的迁移路径不符合约定")
        expected[file.name] = hashlib.sha256(git("cat-file", "blob", f"{commit}:{path}")).hexdigest()
    if not expected:
        raise ValueError("公开迁移基线为空，拒绝空集通过")
    return expected


def check_history(directory: Path, expected: dict) -> list:
    if not expected:
        raise ValueError("公开迁移基线为空，拒绝空集通过")
    if not directory.is_dir():
        raise ValueError("迁移目录不存在")
    highest = max(int(SQL_NAME.fullmatch(name).group(1)) for name in expected)
    issues, seen, versions = [], set(), {}
    for path in sorted(directory.iterdir()):
        # 与 *.sql 的发现范围对齐；Path('.sql').suffix 为空，不能因此漏过非法名称。
        if not path.name.lower().endswith(".sql"):
            continue
        name = path.name
        seen.add(name)
        match = SQL_NAME.fullmatch(name)
        if not match:
            issues.append(f"invalid-name: {name!r}")
            continue
        version = int(match.group(1))
        if version in versions:
            issues.append(f"duplicate-version: {name!r} / {versions[version]!r}")
        versions[version] = name
        # Goose 按编号识别历史，旧缺号不是可重用槽位；同号改名也必须拒绝。
        if name not in expected and version <= highest:
            issues.append(f"historical-insert: {name!r}")
        if path.is_symlink() or not path.is_file():
            issues.append(f"not-regular: {name!r}")
            continue
        if name in expected:
            digest = hashlib.sha256()
            with path.open("rb") as stream:
                for chunk in iter(lambda: stream.read(65536), b""):
                    digest.update(chunk)
            if digest.hexdigest() != expected[name]:
                issues.append(f"changed: {name!r}")
    issues.extend(f"missing: {name!r}" for name in sorted(set(expected) - seen))
    return issues


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--directory", type=Path, default=ROOT / MIGRATION_PATH,
                        help="待核对的公开候选迁移目录（只读）")
    parser.add_argument("--baseline-commit", default="",
                        help="可选：改为从指定 Git 提交读取历史迁移基线")
    args = parser.parse_args()
    try:
        if args.baseline_commit:
            expected = load_baseline(ROOT, args.baseline_commit)
            label = args.baseline_commit
        else:
            expected = dict(V2_BASELINE_SHA256)
            label = V2_BASELINE_LABEL
        issues = check_history(args.directory, expected)
    except (OSError, ValueError) as error:
        print(f"公开迁移身份检查失败: {error}", file=sys.stderr)
        return 2
    if issues:
        print(f"公开迁移身份拒绝: {len(issues)} 项", file=sys.stderr)
        for issue in issues:
            print(issue, file=sys.stderr)
        return 1
    print(f"公开迁移身份通过: {len(expected)} 份历史 SQL 原文不变，baseline={label}")
    print("仅为静态身份检查；fresh、带数据升级、序列与外键仍需独立演练。")
    return 0


if __name__ == "__main__":
    sys.exit(main())
