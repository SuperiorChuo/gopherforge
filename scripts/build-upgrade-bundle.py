#!/usr/bin/env python3
"""Build an offline Linux upgrade bundle from an explicit candidate snapshot.

Run with Python 3.9+ and an installed Go 1.27.5; missing modules fail offline.
The output must be a new directory outside the candidate/public repositories.
Dirty candidate inputs are hashed as a snapshot, never represented as HEAD.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys

BASELINES = {
    "v070": ("f67b8e839327f08565f7ef953eefd39c08a8627f", 51, 80),
    "public-main": ("26118eae783e12a3d9f5f24bcae9908a5eaaedcc", 52, 81),
    "v080": ("93bcedb456e5d2c13c36d83747ee93e503928bce", 84, 113),
}
MIGRATIONS = "microservices/services/monitor/migrations"
MENU_TEST = "microservices/services/system/internal/service/system/menu_seed_release_test.go"
HARNESS = "scripts/tests/test-public-upgrade.sh"
FIXTURE = "scripts/tests/fixtures/public-menus-26118eae.sql"
SOURCE_PATHS = ("microservices/go.work", "microservices/go.work.sum",
                "microservices/services", "microservices/tools/dbdoc")
MENU_LOGIC = (
    "microservices/services/system/internal/service/system/menu_seed.go",
    "microservices/services/system/internal/dao/system/menu_seed.go",
    "microservices/services/shared/pkg/model/menu.go",
    "microservices/services/shared/pkg/model/permission.go",
)
SQL_NAME = re.compile(r"([0-9]{6})_[a-z0-9_]+\.sql\Z")


def git_environment():
    env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
    env.update(GIT_NO_LAZY_FETCH="1", GIT_CONFIG_NOSYSTEM="1",
               GIT_CONFIG_GLOBAL=os.devnull, GIT_OPTIONAL_LOCKS="0")
    return env


def git(repo, *args, payload=None):
    return subprocess.run(["git", "--no-replace-objects", "-C", str(repo), *args],
                          input=payload, env=git_environment(), check=True,
                          stdout=subprocess.PIPE).stdout


def sha256(content):
    return hashlib.sha256(content).hexdigest()


def blob_sha(content):
    return hashlib.sha1(b"blob " + str(len(content)).encode() + b"\0" + content).hexdigest()


def fixed_files(repo, commit, paths):
    """Read only regular blobs from fixed Git objects, in one cat-file batch."""
    entries = []
    for entry in git(repo, "ls-tree", "-rz", commit, "--", *paths).split(b"\0"):
        if not entry:
            continue
        meta, raw_path = entry.split(b"\t", 1)
        mode, kind, oid = meta.decode().split()
        path = raw_path.decode("utf-8")
        if mode not in ("100644", "100755") or kind != "blob":
            raise ValueError("non-regular Git input: " + path)
        if Path(path).is_absolute() or ".." in Path(path).parts:
            raise ValueError("invalid Git path")
        entries.append((path, mode, oid))
    if not entries:
        raise ValueError("empty fixed Git inventory")
    raw = git(repo, "cat-file", "--batch", payload="".join(oid + "\n" for _, _, oid in entries).encode())
    result = {}
    offset = 0
    for path, mode, oid in entries:
        end = raw.index(b"\n", offset)
        actual, kind, size = raw[offset:end].decode().split()
        size = int(size)
        content = raw[end + 1:end + 1 + size]
        if actual != oid or kind != "blob" or blob_sha(content) != oid:
            raise ValueError("incomplete Git blob: " + path)
        result[path] = (mode, content)
        offset = end + size + 2
    if offset != len(raw):
        raise ValueError("unexpected cat-file output")
    return result


def candidate_identity(repo):
    head = git(repo, "rev-parse", "HEAD").decode().strip()
    tree = git(repo, "rev-parse", "HEAD^{tree}").decode().strip()
    status = git(repo, "status", "--porcelain=v1", "-z", "--untracked-files=all")
    return {"head": head, "head_tree": tree, "dirty": bool(status),
            "status_porcelain_z_sha256": sha256(status),
            "status_porcelain_z": status.decode("utf-8").split("\0")[:-1],
            "build_identity": "content_snapshot_manifest; HEAD is provenance only"}


def candidate_files(repo):
    paths = git(repo, "ls-files", "-z", "--cached", "--others", "--exclude-standard",
                "--", *SOURCE_PATHS, HARNESS).decode().split("\0")
    result = {}
    for name in sorted(set(paths) - {""}):
        path = repo / name
        if not path.exists() and not path.is_symlink():
            continue  # A tracked deletion is represented in the dirty receipt.
        mode = path.lstat().st_mode
        if not stat.S_ISREG(mode) or path.is_symlink() or not path.resolve().is_relative_to(repo):
            raise ValueError("non-regular candidate input: " + name)
        result[name] = ("100755" if mode & 0o111 else "100644", path.read_bytes())
    for required in (MENU_TEST, HARNESS, "microservices/go.work", "microservices/services/go.mod"):
        if required not in result:
            raise ValueError("missing candidate input: " + required)
    return result


def manifest(files):
    return [{"path": path, "mode": mode, "blob_sha": blob_sha(content),
             "sha256": sha256(content), "bytes": len(content)}
            for path, (mode, content) in sorted(files.items())]


def write_files(root, files):
    for name, (mode, content) in files.items():
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(content)
        path.chmod(0o755 if mode == "100755" else 0o644)


def sql_inventory(files):
    result = {}
    versions = set()
    for name, pair in files.items():
        if not name.startswith(MIGRATIONS + "/") or not name.lower().endswith(".sql"):
            continue
        relative = name[len(MIGRATIONS) + 1:]
        match = SQL_NAME.fullmatch(relative)
        if not match or int(match[1]) in versions:
            raise ValueError("invalid or duplicate migration identity: " + name)
        versions.add(int(match[1]))
        result[relative] = pair
    if not result:
        raise ValueError("empty SQL inventory")
    return result, max(versions)


def encode(value):
    return (json.dumps(value, ensure_ascii=False, sort_keys=True, indent=2) + "\n").encode()


def build(args):
    repo = Path(args.repository).resolve()
    public_repo = Path(args.public_repository or repo).resolve()
    output = Path(args.output).expanduser().resolve()
    if output.exists() or output.is_relative_to(repo) or output.is_relative_to(public_repo):
        raise ValueError("output must be a new directory outside both repositories")
    executable = shutil.which(args.go)
    if not executable:
        raise ValueError("Go 1.27.5 executable not found")
    goenv = dict(os.environ, GOTOOLCHAIN="local", GOPROXY="off", GOSUMDB="off",
                 GOPRIVATE="", GONOPROXY="", GONOSUMDB="", GOFLAGS="-mod=readonly",
                 CGO_ENABLED="0", GOOS="linux", GOARCH="amd64")
    goenv.pop("GOWORK", None)
    goenv["GOENV"] = "off"
    version = subprocess.check_output([executable, "version"], env=goenv, text=True).strip()
    if len(version.split()) < 3 or version.split()[2] != "go1.27.5":
        raise ValueError("requires installed Go 1.27.5, got " + version)
    identity = candidate_identity(repo)
    current = candidate_files(repo)
    current_manifest = manifest(current)
    if candidate_identity(repo) != identity or manifest(candidate_files(repo)) != current_manifest:
        raise ValueError("candidate changed while capturing the input snapshot")
    candidate_sql, tip = sql_inventory(current)
    if tip != 116:
        raise ValueError("expected candidate migration tip 116")
    histories = {}
    baseline_records = {}
    for label, (commit, count, expected_tip) in BASELINES.items():
        files = fixed_files(public_repo, commit, [MIGRATIONS])
        sql, baseline_tip = sql_inventory(files)
        if len(sql) != count or baseline_tip != expected_tip:
            raise ValueError("fixed baseline inventory mismatch: " + label)
        histories[label] = sql
        baseline_records[label] = {"commit": commit, "sql_count": count,
                                   "tip": baseline_tip, "files": manifest(sql)}
    for name, pair in histories["v080"].items():
        if candidate_sql.get(name) != pair:
            raise ValueError("published SQL changed or missing: " + name)
    expected_new = {"000114_gateway_governance.sql", "000115_gateway_alerting.sql",
                    "000116_gateway_alert_replay.sql"}
    if set(candidate_sql) - set(histories["v080"]) != expected_new:
        raise ValueError("unexpected new migration identities or filled historical gap")
    v080_commit = BASELINES["v080"][0]
    old_source = fixed_files(public_repo, v080_commit, SOURCE_PATHS)
    logic = [{"path": p, "v080_blob_sha": blob_sha(old_source[p][1]),
              "candidate_blob_sha": blob_sha(current[p][1]),
              "identical": old_source[p] == current[p]} for p in MENU_LOGIC]
    # Compile the same test entry point with actual old production code. The test
    # overlay is explicit and hashed; no candidate production code seeds v080.
    old_source[MENU_TEST] = current[MENU_TEST]
    fixture = fixed_files(public_repo, v080_commit, [FIXTURE])[FIXTURE]
    output.mkdir(parents=True)
    receipt = {"schema_version": 1, "status": "building", "go_version": version,
               "builder_sha256": sha256(Path(__file__).read_bytes()),
               "go_executable_sha256": sha256(Path(executable).resolve().read_bytes()),
               "target": {"GOOS": "linux", "GOARCH": "amd64", "CGO_ENABLED": "0",
                          "GOTOOLCHAIN": "local", "GOPROXY": "off"},
               "candidate": identity, "candidate_migration_tip": tip,
               "baselines": baseline_records, "v080_menu_logic": logic,
               "v080_prepare": {"production_commit": v080_commit,
                                "mode": "fixed_git_production_plus_explicit_test_overlay"},
               "v080_test_overlay": {"path": MENU_TEST, "sha256": sha256(current[MENU_TEST][1])},
               "fixture": {"commit": v080_commit, "path": FIXTURE,
                           "blob_sha": blob_sha(fixture[1])}, "commands": []}
    receipt_path = output / "bundle-receipt.json"
    try:
        candidate_manifest_bytes = encode(current_manifest)
        receipt["candidate"]["input_manifest_sha256"] = sha256(candidate_manifest_bytes)
        (output / "candidate-inputs.json").write_bytes(candidate_manifest_bytes)
        (output / "v080-inputs.json").write_bytes(encode(manifest(old_source)))
        for label, files in histories.items():
            write_files(output / label, files)
        write_files(output / "migrations", candidate_sql)
        release_map = MIGRATIONS + "/release-map.json"
        if release_map not in current:
            raise ValueError("missing candidate release-map.json")
        write_files(output / "migrations", {"release-map.json": current[release_map]})
        write_files(output, {"public-menus-fixture.sql": fixture,
                             "test-public-upgrade.sh": ("100755", current[HARNESS][1])})
        work = output / ".build"
        write_files(work / "candidate", current)
        write_files(work / "v080", old_source)
        jobs = [
            ("candidate", "migrate", ["build", "-trimpath", "-buildvcs=false", "./monitor/cmd/migrate"]),
            ("candidate", "migration-rehearsal", ["build", "-trimpath", "-buildvcs=false", "./monitor/cmd/migration-rehearsal"]),
            ("candidate", "menu-seed-tests", ["test", "-trimpath", "-buildvcs=false", "-tags", "release_integration", "-c", "./system/internal/service/system"]),
            ("v080", "v080-menu-seed-tests", ["test", "-trimpath", "-buildvcs=false", "-tags", "release_integration", "-c", "./system/internal/service/system"]),
        ]
        goenv["GOCACHE"] = str(work / "go-cache")
        for source, name, command in jobs:
            root = work / source / "microservices"
            command = [executable, *command[:-1], "-o", str(output / name), command[-1]]
            goenv["GOWORK"] = str(root / "go.work")
            receipt["commands"].append({"source": source, "argv": command,
                                        "cwd": str(root / "services")})
            receipt_path.write_bytes(encode(receipt))
            subprocess.run(command, cwd=root / "services", env=goenv, check=True)
        # Go must not rewrite captured module/workspace inputs while building.
        for source, files in (("candidate", current), ("v080", old_source)):
            for name, (_, content) in files.items():
                if (work / source / name).read_bytes() != content:
                    raise ValueError("build changed captured input: " + name)
        names = ["migrate", "migration-rehearsal", "menu-seed-tests", "v080-menu-seed-tests",
                 "public-menus-fixture.sql", "test-public-upgrade.sh", "candidate-inputs.json", "v080-inputs.json"]
        for directory in ("migrations", *BASELINES):
            names.extend(p.relative_to(output).as_posix() for p in (output / directory).iterdir())
        receipt["artifacts"] = {name: {"sha256": sha256((output / name).read_bytes()),
                                        "bytes": (output / name).stat().st_size}
                                for name in sorted(names)}
        receipt["status"] = "complete"
        receipt_path.write_bytes(encode(receipt))
        shutil.rmtree(work)
    except BaseException as error:
        receipt["status"] = "failed"
        receipt["failure_type"] = type(error).__name__
        receipt_path.write_bytes(encode(receipt))
        raise
    print("Built offline upgrade bundle:", output)
    print("Candidate input snapshot:", receipt["candidate"]["input_manifest_sha256"],
          "HEAD:", identity["head"], "dirty:", identity["dirty"])
    print("Receipt SHA-256:", sha256(receipt_path.read_bytes()))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repository", default=str(Path(__file__).resolve().parents[1]))
    parser.add_argument("--public-repository", help="local repository containing fixed public history; no fetch")
    parser.add_argument("--output", required=True, help="new isolated output directory")
    parser.add_argument("--go", default="go", help="installed Go 1.27.5 executable")
    args = parser.parse_args()
    try:
        build(args)
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        print("Upgrade bundle failed:", error, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
