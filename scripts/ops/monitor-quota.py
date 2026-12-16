#!/usr/bin/env python3
"""Preview or adjust CPU limits on this project's five existing Compose monitoring containers."""

import argparse
import json
import os
import re
import subprocess
from pathlib import Path

# Unit: CPU microseconds per 100ms. Idle CPU can still be shared by all services.
TARGETS = {
    "promtail": 25000,
    "grafana": 100000,
    "otel-collector": 50000,
    "jaeger": 50000,
    "node-exporter": 25000,
}


def require(test, message):
    if not test:
        raise RuntimeError(message)


def docker(*args):
    return subprocess.check_output(["docker", *args], timeout=90, text=True).strip()


def quota(h):
    nano, limit, period = h["NanoCpus"], h["CpuQuota"], h["CpuPeriod"]
    require(
        nano >= 0 and period in (0, 100000) and not (nano and limit > 0),
        "custom quota, inspect manually",
    )
    if nano:
        require(nano % 10000 == 0, "unrepresentable prior CPU cap")
        return nano // 10000
    return limit if limit > 0 else -1


def read(service):
    name = "go-admin-kit-" + service
    row = json.loads(docker("inspect", "--type=container", name))[0]
    labels = row["Config"]["Labels"]
    require(
        row["Name"] == "/" + name
        and labels.get("com.docker.compose.project") == "go-admin-kit"
        and labels.get("com.docker.compose.service") == service
        and row["State"]["Running"],
        "unexpected or stopped container " + name,
    )
    h = row["HostConfig"]
    return {
        "id": row["Id"],
        "started": row["State"]["StartedAt"],
        "value": quota(h),
        "nano": bool(h["NanoCpus"]),
    }


def check(entry):
    service = entry["service"]
    require(
        service in TARGETS
        and re.fullmatch("[0-9a-f]{64}", entry["id"])
        and entry["target"] == TARGETS[service]
        and entry["value"] in (-1, 10000, entry["target"])
        and not (entry["nano"] and entry["value"] < 0),
        "unrecognized starting state",
    )
    now = read(service)
    require(
        all(now[k] == entry[k] for k in ("id", "started", "nano")),
        "container replaced or restarted",
    )
    return now["value"]


def update(entry, target):
    # Docker update --cpus=0 does not remove an existing cap. A CFS quota of -1
    # restores an originally unlimited container. Preserve nonzero NanoCpus mode.
    options = (
        ["--cpus", f"{target / 100000:.5f}"]
        if entry["nano"]
        else ["--cpu-period", "100000", "--cpu-quota", str(target)]
    )
    docker("update", *options, entry["id"])
    require(check(entry) == target, "limit verification failed")


def undo(plan):
    failed = []
    for row in reversed(plan):
        try:
            value = check(row)
            if value == row["value"]:
                continue
            require(value == row["target"], "concurrent cap change")
            update(row, row["value"])
        except (
            RuntimeError,
            KeyError,
            ValueError,
            OSError,
            subprocess.SubprocessError,
        ):
            failed.append(row["service"])
    require(not failed, "manual review required: " + ",".join(failed))


def apply(plan):
    changed = []
    try:
        for row in plan:
            require(check(row) == row["value"], "starting value changed")
            if row["value"] == row["target"]:
                continue
            changed.append(row)
            update(row, row["target"])
        for row in plan:
            require(check(row) == row["target"], "final verification failed")
    except BaseException:
        undo(changed)
        raise


def main():
    p = argparse.ArgumentParser(description=__doc__)
    g = p.add_mutually_exclusive_group()
    g.add_argument("--apply", type=Path, metavar="NEW_RECEIPT")
    g.add_argument("--undo", type=Path, metavar="RECEIPT")
    args = p.parse_args()
    require(
        not os.getenv("DOCKER_CONTEXT") and not os.getenv("DOCKER_HOST"),
        "local daemon only",
    )
    os.environ["DOCKER_HOST"] = "unix:///var/run/docker.sock"
    os.umask(0o077)
    if args.undo:
        plan = json.loads(args.undo.read_text())
        require([e["service"] for e in plan] == list(TARGETS), "unexpected receipt")
        undo(plan)
        print("Original effective CPU limits restored")
        return
    plan = [
        dict(read(name), service=name, target=target)
        for name, target in TARGETS.items()
    ]
    for row in plan:
        check(row)
        print(row["service"], row["value"], "->", row["target"], "usec/100ms")
    if args.apply:
        with args.apply.open("x") as f:
            json.dump(plan, f, indent=2)
            f.flush()
            os.fsync(f.fileno())
        apply(plan)
        print("All five limits verified with original container IDs and start times")


if __name__ == "__main__":
    main()
