#!/usr/bin/env python3
"""Read host and cgroup v2 counters without retrieving container environments."""

import argparse
import json
import math
import os
import statistics
import subprocess
import time
from pathlib import Path

CGROUP = Path("/sys/fs/cgroup")
PROC = Path("/proc")


def inventory():
    if not (CGROUP / "cgroup.controllers").exists():
        raise RuntimeError("requires Linux cgroup v2 on the Docker host")
    ids = subprocess.check_output(["docker", "ps", "-q"], text=True).split()
    if not ids:
        raise RuntimeError("no running containers")
    lines = subprocess.check_output(
        ["docker", "inspect", "--format", "{{.Id}} {{.Name}} {{.State.Pid}}", *ids],
        text=True,
    )
    result = {}
    for line in lines.splitlines():
        cid, name, pid = line.split()
        try:
            rel = (PROC / pid / "cgroup").read_text().strip().split("0::")[-1]
        except FileNotFoundError:
            continue
        if cid not in rel or ".." in rel:
            continue
        name = name.removeprefix("/").split(".")[0]
        family = (
            name
            if name.startswith(("go-admin-kit-", "gak-core_", "gak_"))
            else "other_containers"
        )
        result[cid] = family, CGROUP / rel.lstrip("/")
    if not any(f != "other_containers" for f, _ in result.values()):
        raise RuntimeError("project cgroups not found on this host")
    return result


def read_fields(path):
    return {
        line.split()[0].rstrip(":"): int(line.split()[1])
        for line in path.read_text().splitlines()
    }


def snapshot(paths):
    data = {}
    for cid, (_, path) in paths.items():
        try:
            cpu = read_fields(path / "cpu.stat")
            mem = read_fields(path / "memory.stat")
            data[cid] = (
                cpu["usage_usec"],
                cpu.get("nr_throttled", 0),
                max(
                    0,
                    int((path / "memory.current").read_text())
                    - mem.get("inactive_file", 0),
                ),
                int((path / "memory.swap.current").read_text())
                if (path / "memory.swap.current").exists()
                else 0,
            )
        except FileNotFoundError:
            continue
    return time.monotonic(), data


def summary(paths, frames):
    history = {}
    for i in range(1, len(frames)):
        t0, a = frames[i - 1]
        t1, b = frames[i]
        groups = {}
        for cid in a.keys() & b.keys():
            label = paths[cid][0]
            delta = [
                max(0, b[cid][0] - a[cid][0]) / (t1 - t0) / 10000,
                max(0, b[cid][1] - a[cid][1]),
                b[cid][2] / 1048576,
                b[cid][3] / 1048576,
            ]
            for group in (
                [label] if label == "other_containers" else [label, "project_total"]
            ):
                total = groups.setdefault(group, [0] * 4)
                for i, value in enumerate(delta):
                    total[i] += value
        for group, sample in groups.items():
            history.setdefault(group, []).append(sample)
    result = {}
    for name, samples in sorted(history.items()):
        cpu, throttle, ram, swap = zip(*samples)
        result[name] = {
            "samples": len(cpu),
            "cpu_mean_pct": round(statistics.mean(cpu), 2),
            "cpu_p95_pct": round(sorted(cpu)[math.ceil(len(cpu) * 0.95) - 1], 2),
            "cpu_peak_pct": round(max(cpu), 2),
            "throttled_intervals": sum(throttle),
            "working_set_peak_mib": round(max(ram), 1),
            "swap_mib": round(swap[-1], 1),
        }
    return result


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--samples", type=int, default=30)
    p.add_argument("--interval", type=int, default=2)
    args = p.parse_args()
    if not 1 <= args.samples <= 600 or not 1 <= args.interval <= 60:
        p.error("specify 1-600 samples at 1-60 seconds each")
    paths = inventory()
    frames = [snapshot(paths)]
    for _ in range(args.samples):
        time.sleep(args.interval)
        frames.append(snapshot(paths))
    mem = read_fields(PROC / "meminfo")
    pressure = {
        k: (PROC / "pressure" / k).read_text().splitlines()[0]
        for k in ("cpu", "memory", "io")
    }
    print(
        json.dumps(
            {
                "end": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
                "logical_cpus": os.cpu_count(),
                "load": os.getloadavg(),
                "one_core_pct": 100,
                "sample_seconds": round(frames[-1][0] - frames[0][0], 1),
                "memory_available_mib": mem["MemAvailable"] // 1024,
                "swap_free_mib": mem["SwapFree"] // 1024,
                "psi": pressure,
                "observed": len(paths),
                "exited": len(paths) - len(frames[-1][1]),
                "groups": summary(paths, frames),
            },
            indent=2,
        )
    )


if __name__ == "__main__":
    main()
