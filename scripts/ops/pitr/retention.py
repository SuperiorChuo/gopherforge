#!/usr/bin/env python3
"""Plan local PITR retention. Applying requires an independent restore receipt."""
import argparse
from datetime import datetime, timedelta, timezone
import fcntl
import json
import os
from pathlib import Path
import re
import stat
import subprocess

BASE = re.compile(r"base-\d{8}T\d{6}Z-[A-Za-z0-9]{6,12}")
WAL = re.compile(r"[0-9A-F]{24}")
BASE_FILES = {"meta", "base.tar", "pg_wal.tar", "backup_manifest"}


def private(path, is_dir=False):
    info = path.lstat()
    predicate = stat.S_ISDIR if is_dir else stat.S_ISREG
    if not predicate(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
        raise ValueError(f"unsafe owner, permissions or file type: {path}")
    return path


def fields(path):
    result = {}
    for line in private(path).read_text().splitlines():
        key, sep, value = line.partition("=")
        if not sep or key in result or not value:
            raise ValueError(f"invalid metadata in {path}")
        result[key] = value
    return result


def plan(repo, days, now):
    if days < 1:
        raise ValueError("keep at least one day")
    private(repo, True)
    cluster = fields(repo / "cluster")
    private(repo / "bases", True)
    private(repo / "wal", True)
    available = []
    for path in (repo / "bases").iterdir():
        if not BASE.fullmatch(path.name):
            continue
        private(path, True)
        if {p.name for p in path.iterdir()} != BASE_FILES:
            raise ValueError(f"unexpected or incomplete base: {path.name}")
        for name in BASE_FILES:
            private(path / name)
        data = fields(path / "meta")
        if data["BASE"] != path.name or data["SYSTEM_ID"] != cluster["SYSTEM_ID"]:
            raise ValueError("base belongs to another cluster")
        start = data["START_SEG"]
        if not WAL.fullmatch(start) or start[:8] != cluster["TIMELINE"]:
            raise ValueError("unexpected base timeline")
        finished = datetime.strptime(data["COMPLETED_UTC"], "%Y-%m-%dT%H:%M:%S.%fZ").replace(tzinfo=timezone.utc)
        available.append((finished, path.name, start))
    available.sort()
    if len(available) < 2:
        raise ValueError("two verified bases are required")
    cutoff = now - timedelta(days=days)
    old = [record for record in available if record[0] <= cutoff]
    # Keep the anchor at or before the retention window AND at least the latest two.
    pivot = min(len(old) - 1, len(available) - 2) if old else 0
    anchor = available[pivot]
    if min(row[2] for row in available[pivot:]) != anchor[2]:
        raise ValueError("base WAL starts do not increase; review source clocks and timeline")
    obsolete = []
    for path in (repo / "wal").iterdir():
        if WAL.fullmatch(path.name) and path.name.startswith(cluster["TIMELINE"]) and path.name < anchor[2]:
            private(path)
            obsolete.append(path.name)
    return dict(system_id=cluster["SYSTEM_ID"], anchor=anchor[1], first_segment=anchor[2],
                remove_bases=[row[1] for row in available[:pivot]], remove_wal=sorted(obsolete))


def validate_receipt(path, selection):
    receipt = json.loads(private(path).read_text())
    if receipt.get("system_id") != selection["system_id"] or receipt.get("anchor") != selection["anchor"]:
        raise ValueError("off-host receipt does not cover the retained anchor")
    if receipt.get("restored_read_only") is not True or not re.fullmatch("[a-f0-9]{64}", receipt.get("ciphertext_sha256", "")):
        raise ValueError("an independently restored, checksummed age snapshot is required")
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_./:-]{2,200}", receipt.get("archive_reference", "")):
        raise ValueError("supply a verifiable off-host archive reference")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("repo", type=Path)
    parser.add_argument("--days", type=int, default=14)
    parser.add_argument("--apply", type=Path, metavar="OFFHOST_RECEIPT_JSON")
    args = parser.parse_args()
    repo = private(args.repo, True).resolve()
    # Lock the directory inode without creating another file or changing archive contents.
    fd = os.open(repo, os.O_RDONLY)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        selection = plan(repo, args.days, datetime.now(timezone.utc))
        print(json.dumps(selection, indent=2), flush=True)
        if not args.apply:
            return
        validate_receipt(args.apply, selection)
        # Recheck continuity of the retained anchor with the same sealed-WAL checks used by the exporter.
        cmd = [Path(__file__).with_name("pitr.sh"), "coverage", selection["anchor"]]
        subprocess.run(cmd, env={**os.environ, "PITR_REPO": str(repo)}, stdout=subprocess.DEVNULL, check=True)
        for name in selection["remove_bases"]:
            path = repo / "bases" / name
            retired = path.with_name(".pruned-" + name)
            if retired.exists():
                raise ValueError("existing retention quarantine requires inspection")
            path.rename(retired)
            for member in sorted(BASE_FILES):
                private(retired / member).unlink()
            retired.rmdir()
        for name in selection["remove_wal"]:
            private(repo / "wal" / name).unlink()
    finally:
        os.close(fd)


if __name__ == "__main__":
    main()
