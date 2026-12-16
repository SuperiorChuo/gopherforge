#!/usr/bin/env python3
"""Render, inspect, and explicitly switch the gak/gak-core application stacks."""

import argparse
import hashlib
import ipaddress
import json
import os
import re
import subprocess
import sys
import tempfile
import time
import uuid
from pathlib import Path
from urllib.parse import urlsplit

CORE = "allinone-core"
BUSINESS = (
    "ai-service",
    "im-service",
    "cc-service",
    "ticket-service",
    "notify-service",
    "bpm-service",
    "frontend",
)
SERVICES = (CORE, *BUSINESS)
NETWORK = "go-admin-kit-net"
NODE_LABEL = "gak.app"
CONSTRAINT = "node.labels.gak.app == ha"
RELEASE_LABEL = "gak.ha.release"
MOUNT_KEYS = {"data", "core_uploads", "im_uploads", "edge_cert"}
SHARED_FS = {
    "nfs",
    "nfs4",
    "ceph",
    "ceph-fuse",
    "fuse.ceph",
    "fuse.ceph-fuse",
    "fuse.glusterfs",
}
MAX_AGE = 3600
ROOT = (Path(__file__).resolve().parent / "../../..").resolve()
DOCKER = os.environ.get("DOCKER_CLI", "docker")


class Failure(Exception):
    pass


def require(condition, message):
    if not condition:
        raise Failure(message)


def run(argv, timeout=45, fail=True):
    try:
        result = subprocess.run(
            argv, capture_output=True, text=True, timeout=timeout, check=False
        )
    except (OSError, subprocess.SubprocessError) as exc:
        raise Failure(
            f"{Path(argv[0]).name} unavailable ({type(exc).__name__})"
        ) from exc
    if fail and result.returncode:
        # Commands can carry expanded configuration or registry credentials in diagnostics.
        raise Failure(
            f"{Path(argv[0]).name} {argv[1]} failed (exit {result.returncode})"
        )
    return result


def docker(*args, **kw):
    return run([DOCKER, *args], **kw)


def load(path):
    try:
        return json.loads(Path(path).read_text())
    except (OSError, ValueError) as exc:
        raise Failure(f"unreadable JSON: {path}") from exc


def save(path, obj):
    with os.fdopen(
        os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "w"
    ) as dest:
        json.dump(obj, dest, ensure_ascii=False, indent=2)
        dest.write("\n")


def hash_obj(obj):
    return hashlib.sha256(
        json.dumps(obj, sort_keys=True, separators=(",", ":")).encode()
    ).hexdigest()


def hostname(host):
    require(host and re.fullmatch(r"[a-zA-Z0-9_.:-]+", host), "invalid dependency host")
    host = host.lower()
    require(
        host != "localhost"
        and not host.endswith(".localhost")
        and host not in {"host.docker.internal", "gateway.docker.internal"},
        "node-local dependency is not portable",
    )
    try:
        address = ipaddress.ip_address(host)
    except ValueError:
        labels = host.rstrip(".").split(".")
        require(
            len(host) <= 253
            and all(
                re.fullmatch(r"[a-z0-9_](?:[a-z0-9_-]{0,61}[a-z0-9_])?", label)
                for label in labels
            )
            and not re.fullmatch(r"[0-9.]+", host),
            "invalid dependency hostname",
        )
        return host
    require(
        not (address.is_loopback or address.is_unspecified or address.is_link_local),
        "node-local dependency address is not portable",
    )
    return host


def validate_plan(p):
    registry = p.get("registry", "")
    require(
        re.fullmatch(r"[a-z0-9.-]+(?::[0-9]+)?", registry),
        "registry must be a hostname with optional port",
    )
    host = hostname(registry.split(":")[0])
    if ":" in registry:
        require(0 < int(registry.rpartition(":")[2]) < 65536, "invalid registry port")
    require("." in host or ":" in registry, "use a qualified private registry")
    require(
        host not in {"docker.io", "index.docker.io", "registry-1.docker.io"},
        "use an explicit private registry",
    )
    require(
        set(p.get("images", {})) == set(SERVICES),
        "image map must contain exactly the eight services",
    )
    for ref in [*p["images"].values(), p.get("probe_image", "")]:
        require(
            re.fullmatch(
                re.escape(registry)
                + r"/[a-z0-9]+(?:[._/-][a-z0-9]+)*@sha256:[0-9a-f]{64}",
                ref,
            ),
            "every image (including probe) must use the configured registry and a sha256 digest",
        )
    mounts = p.get("mounts", {})
    require(
        set(mounts) == MOUNT_KEYS,
        "supply data, core_uploads, im_uploads and edge_cert directories",
    )
    for path in mounts.values():
        require(
            isinstance(path, str)
            and path.startswith("/")
            and path != "/"
            and os.path.normpath(path) == path
            and all(x not in path for x in (",", ":", "\n", "\x00")),
            "mounts require canonical absolute paths",
        )
    require(
        len(set(mounts.values())) == len(mounts), "mount destinations must be distinct"
    )
    require(type(p.get("sentinel", False)) is bool, "sentinel must be boolean")
    return p


def node_inventory():
    swarm = json.loads(docker("info", "--format", "{{json .Swarm}}").stdout)
    require(
        swarm.get("ControlAvailable") and swarm.get("LocalNodeState") == "active",
        "run on an active Swarm manager",
    )
    ids = docker("node", "ls", "-q").stdout.split()
    require(ids, "no Swarm nodes")
    nodes = json.loads(docker("node", "inspect", *ids).stdout)
    return [
        {
            "id": n["ID"],
            "host": n["Description"]["Hostname"],
            "arch": n["Description"]["Platform"]["Architecture"],
            "os": n["Description"]["Platform"]["OS"],
            "state": n["Status"]["State"],
            "availability": n["Spec"]["Availability"],
            "app_label": (n["Spec"].get("Labels") or {}).get(NODE_LABEL),
            "role": n["Spec"]["Role"],
        }
        for n in nodes
    ]


def eligible(n):
    return (
        n["os"] == "linux"
        and n["state"] == "ready"
        and n["availability"] == "active"
        and n["app_label"] == "ha"
    )


def overlay():
    vals = json.loads(docker("network", "inspect", NETWORK).stdout)
    require(len(vals) == 1, "application network missing")
    net = vals[0]
    require(
        net["Driver"] == "overlay"
        and net["Scope"] == "swarm"
        and net.get("Attachable"),
        "go-admin-kit-net must be an attachable Swarm overlay",
    )
    return net["Id"]


def container(name):
    result = docker("container", "inspect", name, fail=False)
    if result.returncode:
        return None
    row = json.loads(result.stdout)[0]
    return {
        "running": row["State"]["Running"],
        "health": row["State"].get("Health", {}).get("Status"),
        "on_overlay": NETWORK in row["NetworkSettings"]["Networks"],
        "edge_cert_source": next(
            (
                m["Source"]
                for m in row["Mounts"]
                if m["Destination"] == "/var/lib/go-admin-kit/edgecert"
            ),
            None,
        ),
    }


def snapshot(args):
    blockers = []
    nodes = node_inventory()
    try:
        network_id = overlay()
    except Failure as e:
        network_id = None
        blockers.append(str(e))
    active = [n for n in nodes if eligible(n)]
    if len(active) < 2:
        blockers.append(
            "need at least two Ready/Active Linux nodes labelled gak.app=ha"
        )
    local = {
        k: container("go-admin-kit-" + k)
        for k in ("gateway", "postgres", "redis", "nats", "minio")
    }
    installed = set(docker("stack", "ls", "--format", "{{.Name}}").stdout.split())
    stacks = {
        stack: docker(
            "stack", "services", stack, "--format", "{{.Name}}"
        ).stdout.split()
        if stack in installed
        else []
        for stack in ("gak", "gak-core")
    }
    expected = {
        "gak": {"gak_" + name for name in BUSINESS},
        "gak-core": {"gak-core_" + CORE},
    }
    for stack, members in stacks.items():
        extra = set(members) - expected[stack]
        if extra:
            blockers.append(
                "unexpected existing services in "
                + stack
                + ": "
                + ", ".join(sorted(extra))
            )
    report = {
        "scope": "application stacks only",
        "nodes": nodes,
        "eligible_nodes": [n["id"] for n in active],
        "overlay_id": network_id,
        "local_containers": local,
        "stacks": stacks,
        "blockers": blockers,
    }
    return report, active


def preflight(args):
    report, active = snapshot(args)
    if not args.plan:
        report["blockers"].append(
            "release evidence missing: render a digest-pinned plan and collect node-check reports"
        )
    else:
        p = read_release(args.plan)
        check_bundle(args.plan, p)
        if max(p["release"]["replicas"].values()) > len(active):
            report["blockers"].append(
                "insufficient eligible nodes for one-replica-per-node placement"
            )
        if "gak_cc-service" in report["stacks"]["gak"]:
            spec = json.loads(docker("service", "inspect", "gak_cc-service").stdout)[0][
                "Spec"
            ]["TaskTemplate"]["ContainerSpec"]
            configured = any(
                v.startswith("CC_FS_API_BASE=") and v.partition("=")[2]
                for v in spec.get("Env", [])
            )
            if configured and not p["release"]["fscc_enabled"]:
                report["blockers"].append(
                    "existing FSCC integration would be disabled by this release"
                )
        secrets = set(docker("secret", "ls", "--format", "{{.Name}}").stdout.split())
        for secret in sorted(set(p["release"]["secrets"]) - secrets):
            report["blockers"].append("missing Swarm secret " + secret)
        check_reports(p, args.nodes, active, report)
    report["ready"] = not report["blockers"]
    return report


def endpoint(raw, port=None):
    parsed = urlsplit(raw if "://" in raw else "//" + raw)
    host = hostname(parsed.hostname)
    number = parsed.port or port
    require(
        type(number) is int and 0 < number < 65536, "missing or invalid dependency port"
    )
    return [host, number]


def sentinel_targets(raw):
    targets = []
    for value in raw.split(","):
        value = value.strip()
        require(
            re.fullmatch(r"(?:[a-zA-Z0-9_.-]+|\[[0-9a-fA-F:]+\]):[0-9]+", value),
            "Sentinel endpoints must be a comma-separated list of host:port",
        )
        pair = endpoint(value)
        require(pair not in targets, "duplicate Sentinel endpoint")
        targets.append(pair)
    return targets


def dependencies(stacks):
    required = set()

    def add(raw, port=None):
        if raw:
            required.add(tuple(endpoint(str(raw), port)))

    for stack in stacks.values():
        for svc in stack["services"].values():
            e = svc.get("environment", {})
            if e.get("DB_HOST"):
                add(e["DB_HOST"], int(e.get("DB_PORT", 5432)))
            sentinel = e.get("REDIS_SENTINEL_ADDRS", "").strip()
            if sentinel:
                required.update(tuple(item) for item in sentinel_targets(sentinel))
            elif e.get("REDIS_HOST"):
                add(e["REDIS_HOST"], int(e.get("REDIS_PORT", 6379)))
            for address in filter(None, e.get("NATS_URL", "").split(",")):
                add(address.strip(), 4222)
            if (
                e.get("IM_STORAGE_TYPE") == "minio"
                or e.get("UPLOAD_STORAGE_TYPE") == "minio"
            ):
                add(e.get("UPLOAD_MINIO_ENDPOINT"), 9000)
            if e.get("UPLOAD_STORAGE_TYPE") == "s3":
                if e.get("UPLOAD_S3_ENDPOINT"):
                    add(e["UPLOAD_S3_ENDPOINT"], 443)
                elif e.get("UPLOAD_S3_REGION"):
                    add("s3." + e["UPLOAD_S3_REGION"] + ".amazonaws.com", 443)
            if e.get("EDGE_CERT_GATEWAY_TLS_ADDRESS"):
                add(e["EDGE_CERT_GATEWAY_TLS_ADDRESS"], 443)
            if e.get("TRACING_ENABLED", "").lower() == "true":
                add(e.get("TRACING_OTLP_ENDPOINT"), 4317)
            if e.get("CONSUL_ADDR") not in (None, "", "disabled"):
                add(e["CONSUL_ADDR"], 8500)
            for key in (
                "GATEWAY_TRAEFIK_URL",
                "GATEWAY_PROMETHEUS_URL",
                "CC_FS_API_BASE",
            ):
                url = e.get(key)
                if url:
                    add(url, 443 if url.startswith("https:") else 80)
    return [list(pair) for pair in sorted(required)]


def render_stack(args, p, stack):
    root = Path(args.microservices).resolve()
    core = stack == "gak-core"
    name = "docker-stack.allinone" if core else "docker-stack"
    names = (CORE,) if core else BUSINESS
    cmd = ["compose", "--project-directory", str(root)]
    if args.env_file:
        cmd += ["--env-file", str(Path(args.env_file).resolve())]
    cmd += ["-f", str(root / (name + ".yml"))]
    if p.get("sentinel"):
        cmd += ["-f", str(root / (name + ".sentinel.yml"))]
    src = json.loads(docker(*cmd, "config", "--format", "json", *names).stdout)
    spec = {
        "version": "3.8",
        "services": {k: src["services"][k] for k in names},
        "networks": {NETWORK: {"external": True, "name": NETWORK}},
    }
    secrets = set()
    for name, svc in spec["services"].items():
        for default in ("command", "entrypoint"):
            if svc.get(default) is None:
                svc.pop(default, None)
        svc["image"] = p["images"][name]
        require(set(svc["networks"]) == {NETWORK}, "unexpected application network")
        d = svc["deploy"]
        placement = d.setdefault("placement", {})
        placement.setdefault("constraints", []).append(CONSTRAINT)
        if int(d.get("replicas", 1)) > 1:
            placement["max_replicas_per_node"] = 1
            for field in ("update_config", "rollback_config"):
                d.setdefault(field, {}).update(
                    {"order": "stop-first", "parallelism": 1}
                )
        for limits in d.get("resources", {}).values():
            if "cpus" in limits:
                limits["cpus"] = str(limits["cpus"])
        for mapping in svc.get("ports", []):
            mapping["published"] = int(mapping["published"])
        for mount in svc.get("volumes", []):
            dest = mount["target"]
            paths = p["mounts"]
            mapping = {
                "/app/data": paths["data"],
                "/app/uploads": paths["core_uploads" if core else "im_uploads"],
                "/var/lib/go-admin-kit/edgecert": paths["edge_cert"],
                "/var/lib/go-admin-kit/gateway": paths["edge_cert"]
                + "/traefik-dynamic/gateway",
            }
            require(
                dest in mapping,
                f"{name}: new mount needs explicit storage mapping: {dest}",
            )
            mount.clear()
            mount.update(
                {
                    "type": "bind",
                    "source": mapping[dest],
                    "target": dest,
                    "read_only": dest == "/app/data",
                }
            )
        for secret in svc.get("secrets", []):
            secrets.add(secret["source"] if isinstance(secret, dict) else secret)
        if p.get("sentinel") and svc.get("environment", {}).get("REDIS_HOST"):
            e = svc["environment"]
            sentinel_targets(e.get("REDIS_SENTINEL_ADDRS", ""))
            require(
                re.fullmatch(
                    r"[A-Za-z0-9_.-]{1,64}", e.get("REDIS_SENTINEL_MASTER", "")
                )
                and e.get("REDIS_SENTINEL_PASSWORD_FILE")
                == "/run/secrets/redis_sentinel_password",
                "Sentinel overlay requires effective endpoints, master and secret file",
            )
    if secrets:
        spec["secrets"] = {key: src["secrets"][key] for key in sorted(secrets)}
    return spec


def render(args):
    p = validate_plan(load(args.plan))
    require("release" not in p, "render from a source plan")
    stacks = {name: render_stack(args, p, name) for name in ("gak-core", "gak")}
    release = {
        "dependencies": dependencies(stacks),
        "fscc_enabled": bool(
            stacks["gak"]["services"]["cc-service"]
            .get("environment", {})
            .get("CC_FS_API_BASE")
        ),
        "secrets": sorted(
            {v["name"] for s in stacks.values() for v in s.get("secrets", {}).values()}
        ),
        "replicas": {
            name: svc["deploy"].get("replicas", 1)
            for stack in stacks.values()
            for name, svc in stack["services"].items()
        },
        "stack_hash": hash_obj(stacks),
    }
    release["id"] = hash_obj([p, release])
    p["release"] = release
    out = Path(args.out)
    require(not out.exists(), "output directory already exists")
    with tempfile.TemporaryDirectory(dir=out.parent) as tmp:
        stage = Path(tmp) / "release"
        stage.mkdir(mode=0o700)
        for stack, spec in stacks.items():
            for svc in spec["services"].values():
                svc["deploy"].setdefault("labels", {})[RELEASE_LABEL] = release["id"]
            target = stage / (stack + ".json")
            save(target, spec)
            docker("stack", "config", "-c", str(target))
        save(stage / "plan.json", p)
        stage.rename(out)
    return {
        "release": release["id"],
        "directory": str(out),
        "services": list(SERVICES),
        "dependencies": release["dependencies"],
    }


def read_release(path):
    p = validate_plan(load(path))
    release = p.get("release", {})
    required = {
        "id",
        "stack_hash",
        "replicas",
        "secrets",
        "dependencies",
        "fscc_enabled",
    }
    require(set(release) == required, "use the plan.json produced by render")
    require(
        hash_obj(
            [
                {k: v for k, v in p.items() if k != "release"},
                {k: v for k, v in release.items() if k != "id"},
            ]
        )
        == release["id"],
        "release manifest hash mismatch",
    )
    require(
        set(release["replicas"]) == set(SERVICES)
        and release["replicas"][CORE] >= 2
        and release["replicas"]["ai-service"] >= 2,
        "invalid release replica profile",
    )
    return p


def check_bundle(path, p):
    stacks = {}
    for name in ("gak", "gak-core"):
        spec = load(Path(path).parent / (name + ".json"))
        for svc in spec["services"].values():
            labels = svc["deploy"].get("labels", {})
            require(
                labels.pop(RELEASE_LABEL, None) == p["release"]["id"],
                "bundle release labels differ from plan",
            )
        stacks[name] = spec
    require(
        hash_obj(stacks) == p["release"]["stack_hash"],
        "stack bundle changed after render",
    )
    return stacks


def mount_origin(path):
    result = run(
        ["findmnt", "-T", path, "-n", "-J", "-o", "FSTYPE,SOURCE,TARGET,OPTIONS"]
    )
    fs = json.loads(result.stdout)["filesystems"][0]
    require(
        fs["fstype"] in SHARED_FS and "rw" in fs["options"].split(","),
        f"{path}: expected a writable network filesystem",
    )
    # Relative path distinguishes two different directories on the same export.
    return [
        fs["fstype"],
        fs["source"],
        os.path.relpath(os.path.realpath(path), fs["target"]),
    ]


def check_private(ref, temp):
    result = docker("--config", temp, "manifest", "inspect", ref, fail=False)
    require(
        result.returncode != 0,
        "anonymous registry read succeeded; use private repositories",
    )
    require(
        any(
            word in result.stderr.lower()
            for word in (
                "unauthorized",
                "denied",
                "authentication required",
                "no basic auth credentials",
                "insufficient_scope",
            )
        ),
        "could not establish anonymous registry access was refused",
    )


def probe_mounts(p):
    mounts = p["mounts"]
    for path in [*mounts.values(), mounts["edge_cert"] + "/traefik-dynamic/gateway"]:
        require(os.path.isdir(path), f"missing host directory: {path}")
    origins = {
        key: mount_origin(mounts[key])
        for key in ("core_uploads", "im_uploads", "edge_cert")
    }
    for name, key in ((CORE, "core_uploads"), ("im-service", "im_uploads")):
        bindings = [
            "--mount",
            f"type=bind,src={mounts['data']},dst=/app/data,readonly",
            "--mount",
            f"type=bind,src={mounts[key]},dst=/app/uploads",
        ]
        check = "test -s /app/data/ip2region.xdb && test -r /app/data/ip2region.xdb && test -w /app/uploads"
        if name == CORE:
            bindings += ["--mount", f"type=bind,src={mounts['edge_cert']},dst=/certs"]
            check += " && test -w /certs && test -w /certs/traefik-dynamic/gateway"
        docker(
            "run",
            "--rm",
            "--network",
            "none",
            "--read-only",
            *bindings,
            "--entrypoint",
            "/bin/sh",
            p["images"][name],
            "-ec",
            check,
        )
    return origins, file_hash(Path(mounts["data"]) / "ip2region.xdb")


def file_hash(path):
    h = hashlib.sha256()
    with open(path, "rb") as src:
        for block in iter(lambda: src.read(1 << 20), b""):
            h.update(block)
    return h.hexdigest()


def compare_uploads(old, new):
    if os.path.samefile(old, new):
        return True
    old = Path(old)
    new = Path(new)
    for root, dirs, files in os.walk(
        old, followlinks=False, onerror=lambda exc: (_ for _ in ()).throw(exc)
    ):
        for item in dirs + files:
            path = Path(root) / item
            target = new / path.relative_to(old)
            if path.is_symlink() or target.is_symlink():
                return False
            if item in dirs:
                if not target.is_dir():
                    return False
            elif (
                not path.is_file()
                or not target.is_file()
                or path.stat().st_size != target.stat().st_size
                or file_hash(path) != file_hash(target)
            ):
                return False
    return True


def local_tasks(p):
    health = {}
    sources = {}
    rows = docker(
        "ps", "--filter", "label=com.docker.swarm.service.name", "--format", "{{.ID}}"
    ).stdout.split()
    for cid in rows:
        row = json.loads(docker("container", "inspect", cid).stdout)[0]
        labels = row["Config"].get("Labels", {})
        fq = labels.get("com.docker.swarm.service.name", "")
        name = fq.split("_", 1)[-1]
        if (
            name not in SERVICES
            or fq != ("gak-core_" if name == CORE else "gak_") + name
        ):
            continue
        task_id = labels.get("com.docker.swarm.task.id")
        if task_id:
            health[task_id] = row["State"].get("Health", {}).get("Status")
        if name not in (CORE, "im-service"):
            continue
        env = dict(kv.split("=", 1) for kv in row["Config"].get("Env", []) if "=" in kv)
        mode = env.get(
            "UPLOAD_STORAGE_TYPE" if name == CORE else "IM_STORAGE_TYPE", "local"
        )
        if mode not in ("", "local"):
            continue
        mount = next(
            (m for m in row["Mounts"] if m["Destination"] == "/app/uploads"), None
        )
        require(
            mount and os.path.isdir(mount["Source"]),
            name + ": existing upload store unreadable",
        )
        new = p["mounts"]["core_uploads" if name == CORE else "im_uploads"]
        require(
            compare_uploads(mount["Source"], new),
            name + ": existing uploads not present in shared destination",
        )
        sources[name] = True
    return health, sources


def require_local_docker():
    # These paths and findmnt describe the local host. Never pair them with a remote daemon.
    socket = os.environ.get("DOCKER_HOST")
    if os.environ.get("DOCKER_CONTEXT") or not socket:
        context = docker("context", "show").stdout.strip()
        socket = docker(
            "context", "inspect", context, "--format", "{{.Endpoints.docker.Host}}"
        ).stdout.strip()
    require(
        socket.startswith("unix://"),
        "run node-check on the node itself with its local Docker socket",
    )


def node_check(args):
    p = read_release(args.plan)
    require_local_docker()
    info = json.loads(docker("info", "--format", "{{json .Swarm}}").stdout)
    node = info.get("NodeID")
    require(
        node and info.get("LocalNodeState") == "active",
        "local Docker engine must be an active Swarm node",
    )
    images = set(p["images"].values()) | {p["probe_image"]}
    platform = docker(
        "info", "--format", "{{.OSType}}/{{.Architecture}}"
    ).stdout.strip()
    platform = platform.replace("x86_64", "amd64").replace("aarch64", "arm64")
    with tempfile.TemporaryDirectory() as temp:
        save(Path(temp) / "config.json", {"auths": {"unused.invalid": {}}})
        for ref in sorted(images):
            check_private(ref, temp)
            docker("pull", ref, timeout=600)
            digests = json.loads(
                docker(
                    "image", "inspect", ref, "--format", "{{json .RepoDigests}}"
                ).stdout
            )
            require(ref in digests, "node image digest differs from plan")
            actual = docker(
                "image", "inspect", ref, "--format", "{{.Os}}/{{.Architecture}}"
            ).stdout.strip()
            require(actual == platform, "no native image for " + platform)
    origins, data_hash = probe_mounts(p)
    # A new worker can attach to an overlay by name even when no task of this
    # stack previously ran there. Each test exercises DNS plus a fresh TCP connection.
    endpoints = p["release"]["dependencies"]
    checks = [str(x) for pair in endpoints for x in pair]
    result = docker(
        "run",
        "--rm",
        "--read-only",
        "--network",
        NETWORK,
        "--entrypoint",
        "/bin/sh",
        p["probe_image"],
        "-ec",
        'i=0; while [ "$#" -gt 0 ]; do if ! nc -z -w 4 "$1" "$2"; then echo "$i"; exit 20; fi; i=$((i+1)); shift 2; done',
        "check",
        *checks,
        timeout=10 + 5 * len(endpoints),
        fail=False,
    )
    if result.returncode == 20 and result.stdout.strip().isdigit():
        index = int(result.stdout.strip())
        if index < len(endpoints):
            host, port = endpoints[index]
            raise Failure(f"overlay cannot reach {host}:{port}")
    require(result.returncode == 0, "overlay probe container failed")
    gateway = container("go-admin-kit-gateway")
    if gateway:
        require(
            gateway["running"]
            and gateway["health"] == "healthy"
            and gateway["on_overlay"],
            "gateway container is not healthy on the overlay",
        )
        path = gateway["edge_cert_source"]
        require(
            path and os.path.samefile(path, p["mounts"]["edge_cert"]),
            "gateway reads a different edge certificate directory",
        )
    machine = Path("/etc/machine-id").read_text().strip()
    require(re.fullmatch("[a-f0-9]{32}", machine), "Linux machine-id missing")
    tasks, uploads = local_tasks(p)
    report = {
        "machine": hash_obj(machine),
        "task_health": tasks,
        "verified_uploads": uploads,
        "node_id": node,
        "release": p["release"]["id"],
        "observed_at": int(time.time()),
        "mount_origins": origins,
        "data_sha256": data_hash,
        "dependencies": endpoints,
        "images": sorted(images),
        "gateway": bool(gateway),
    }
    save(args.out, report)
    return {"node_id": node, "file": str(args.out), "release": report["release"]}


def check_reports(p, folder, active, report):
    problems = report["blockers"]
    if not folder or not Path(folder).is_dir():
        problems.append("node-check reports directory missing")
        return
    by_id = {}
    for path in sorted(Path(folder).glob("*.json")):
        data = load(path)
        key = data.get("node_id")
        if key in by_id:
            problems.append("duplicate node report: " + str(key))
        by_id[key] = data
    baseline = None
    gateways = []
    machines = set()
    health = {}
    uploads = set()
    expected_images = sorted(set(p["images"].values()) | {p["probe_image"]})
    for node in active:
        ident = node["id"]
        proof = by_id.get(ident, {})
        age = time.time() - proof.get("observed_at", 0)
        origins = proof.get("mount_origins", {})
        valid = (
            proof.get("release") == p["release"]["id"]
            and -30 <= age <= MAX_AGE
            and proof.get("dependencies") == p["release"]["dependencies"]
            and proof.get("images") == expected_images
        )
        valid = (
            valid
            and isinstance(origins, dict)
            and set(origins) == {"edge_cert", "core_uploads", "im_uploads"}
            and all(
                isinstance(v, list) and len(v) == 3 and v[0] in SHARED_FS
                for v in origins.values()
            )
            and re.fullmatch("[0-9a-f]{64}", proof.get("data_sha256", ""))
        )
        if not valid:
            problems.append(
                "missing, stale or incomplete node evidence: " + node["host"]
            )
            continue
        machine = proof.get("machine", "")
        if not re.fullmatch("[0-9a-f]{64}", machine) or machine in machines:
            problems.append(
                "duplicate or missing Linux machine identity: " + node["host"]
            )
        machines.add(machine)
        health[node["id"]] = proof.get("task_health", {})
        uploads.update(
            (name, ident)
            for name, ok in proof.get("verified_uploads", {}).items()
            if ok is True
        )
        current = [origins, proof["data_sha256"]]
        if baseline is None:
            baseline = current
        elif baseline != current:
            problems.append("shared storage or data digest differs on " + node["host"])
        if proof.get("gateway") is True:
            gateways.append(node["host"])
    # The Compose gateway can reside on a dedicated non-application manager.
    gateway = report["local_containers"]["gateway"]
    if (
        not gateways
        and gateway
        and gateway["running"]
        and gateway["health"] == "healthy"
        and gateway["on_overlay"]
    ):
        path = gateway["edge_cert_source"]
        if (
            path
            and Path(path).is_dir()
            and Path(p["mounts"]["edge_cert"]).is_dir()
            and os.path.samefile(path, p["mounts"]["edge_cert"])
            and baseline
            and mount_origin(path) == baseline[0]["edge_cert"]
        ):
            gateways.append("local manager")
    if not gateways:
        problems.append(
            "no confirmed healthy Compose gateway reading the common certificate directory"
        )
    report["gateway_hosts"] = gateways
    for name in (CORE, "im-service"):
        fq = ("gak-core_" if name == CORE else "gak_") + name
        if fq not in report["stacks"]["gak-core" if name == CORE else "gak"]:
            continue
        spec = json.loads(docker("service", "inspect", fq).stdout)[0]["Spec"][
            "TaskTemplate"
        ]["ContainerSpec"]
        env = dict(v.split("=", 1) for v in spec.get("Env", []) if "=" in v)
        if env.get(
            "UPLOAD_STORAGE_TYPE" if name == CORE else "IM_STORAGE_TYPE", "local"
        ) not in ("", "local"):
            continue
        tasks = docker(
            "service", "ps", "--filter", "desired-state=running", "-q", fq
        ).stdout.split()
        if not tasks:
            problems.append(fq + ": no active source to verify existing uploads")
        for task in (
            json.loads(docker("inspect", "--type", "task", *tasks).stdout)
            if tasks
            else []
        ):
            if (name, task["NodeID"]) not in uploads:
                problems.append(
                    fq
                    + ": existing upload migration needs evidence from "
                    + task["NodeID"]
                )
    for item in report.get("services", {}).values():
        for task, node in item["tasks"].items():
            if health.get(node, {}).get(task) != "healthy":
                problems.append(
                    "refresh node evidence after rollout: task health unconfirmed on "
                    + node
                )


GATEWAY_PATHS = {
    "ready": "/api/v1/health/ready",
    "oauth": "/api/v1/oauth/providers",
    "ticket": "/api/v1/ticket/health/live",
    "frontend": "/",
}


def gateway_origin(raw):
    parsed = urlsplit(raw)
    require(
        parsed.scheme in {"http", "https"}
        and parsed.hostname
        and parsed.username is None
        and parsed.password is None
        and parsed.path in ("", "/")
        and not parsed.query
        and not parsed.fragment,
        "gateway URL must be an HTTP(S) origin without credentials, path or query",
    )
    _ = parsed.port
    return raw.rstrip("/")


def probe_route(origin, name):
    # Use the operator-selected published entrance. A redirect or a 200 SPA
    # fallback must not pass an API check; never include response bodies in output.
    result = run(
        [
            "curl",
            "--disable",
            "--silent",
            "--show-error",
            "--max-time",
            "5",
            "--max-filesize",
            "1048576",
            "--noproxy",
            "*",
            "--proto",
            "=http,https",
            "--write-out",
            "\n%{http_code}",
            "--url",
            origin + GATEWAY_PATHS[name],
        ],
        timeout=8,
        fail=False,
    )
    body, sep, code = result.stdout.rpartition("\n")
    require(
        result.returncode == 0 and sep and code == "200",
        f"gateway {name}: HTTP {code if code.isdigit() else 'unavailable'}",
    )
    if name == "frontend":
        valid = bool(
            re.search(r"<html(?:\s|>)", body, re.IGNORECASE)
            and re.search(r'id=["\']root["\']', body, re.IGNORECASE)
        )
    else:
        try:
            obj = json.loads(body)
        except ValueError:
            obj = None
        data = (
            obj.get("data")
            if isinstance(obj, dict) and obj.get("code") == 200
            else None
        )
        valid = isinstance(data, dict)
        if valid and name == "oauth":
            providers = data.get("providers")
            valid = isinstance(providers, dict) and all(
                type(providers.get(k)) is bool for k in ("github", "wechat")
            )
        elif valid and name == "ready":
            valid = data.get("status") == "ok"
        elif valid and name == "ticket":
            valid = (
                data.get("status") == "alive"
                and data.get("service") == "ticket-service"
            )
    require(valid, f"gateway {name}: response does not match the expected route")


def probe_gateway(origin, routes, attempts=1):
    origin = gateway_origin(origin)
    require(1 <= attempts <= 10, "probe attempts must be between 1 and 10")
    for name in routes:
        for attempt in range(attempts):
            try:
                probe_route(origin, name)
                break
            except Failure:
                if attempt + 1 == attempts:
                    raise
                time.sleep(1)
    return {"gateway": origin, "routes": list(routes)}


def probe(args):
    return probe_gateway(args.gateway_url, args.routes, args.attempts)


def verify(args):
    return verify_live(args, with_node_reports=True)


def verify_live(args, with_node_reports, stack_filter=None):
    p = read_release(args.plan)
    bundle = check_bundle(args.plan, p)
    report, active = snapshot(args)
    active_ids = {n["id"] for n in active}
    report["services"] = {}
    for name in SERVICES:
        stack = "gak-core" if name == CORE else "gak"
        if stack_filter and stack != stack_filter:
            continue
        fq = stack + "_" + name
        expected = p["release"]["replicas"][name]
        try:
            service = json.loads(docker("service", "inspect", fq).stdout)[0]
            update = service.get("UpdateStatus", {}).get("State")
            require(update in (None, "completed"), "service rollout not completed")
            svc = service["Spec"]
            task = svc["TaskTemplate"]
            require(
                svc.get("Labels", {}).get(RELEASE_LABEL) == p["release"]["id"],
                "release label mismatch",
            )
            require(
                task["ContainerSpec"]["Image"] == p["images"][name],
                "service image mismatch",
            )
            original = bundle[stack]["services"][name]
            wanted_labels = {
                k: v.replace("$$", "$")
                for k, v in original["deploy"].get("labels", {}).items()
                if k.startswith("traefik.")
            }
            actual_labels = {
                k: v
                for k, v in svc.get("Labels", {}).items()
                if k.startswith("traefik.")
            }
            require(
                actual_labels == wanted_labels,
                "Traefik router or backend labels differ from the release",
            )
            expected_env = {
                k: str(v).replace("$$", "$")
                for k, v in original.get("environment", {}).items()
            }
            actual_env = dict(
                v.split("=", 1)
                for v in task["ContainerSpec"].get("Env", [])
                if "=" in v
            )
            require(actual_env == expected_env, "service environment drift")
            desired_secrets = {
                (
                    bundle[stack]["secrets"][s["source"]]["name"],
                    s.get("target", s["source"]),
                )
                for s in original.get("secrets", [])
            }
            attached_secrets = {
                (s["SecretName"], s["File"]["Name"])
                for s in task["ContainerSpec"].get("Secrets", [])
            }
            require(
                attached_secrets == desired_secrets, "service secret bindings changed"
            )
            require(
                any(
                    x["Target"] == report["overlay_id"]
                    for x in task.get("Networks", [])
                ),
                "service detached from required overlay",
            )
            require(
                CONSTRAINT in task.get("Placement", {}).get("Constraints", []),
                "app placement constraint missing",
            )
            require(
                svc["Mode"]["Replicated"]["Replicas"] == expected,
                "replica target mismatch",
            )
            if expected > 1:
                require(
                    task["Placement"].get("MaxReplicas") == 1,
                    "one-per-node constraint missing",
                )
            ids = docker(
                "service", "ps", "--filter", "desired-state=running", "-q", fq
            ).stdout.split()
            require(len(ids) == expected, "desired running task count mismatch")
            tasks = json.loads(docker("inspect", "--type", "task", *ids).stdout)
            mounts = task["ContainerSpec"].get("Mounts", [])
            desired = {}
            if name in (CORE, "im-service"):
                desired = {
                    "/app/data": (p["mounts"]["data"], True),
                    "/app/uploads": (
                        p["mounts"]["core_uploads" if name == CORE else "im_uploads"],
                        False,
                    ),
                }
            if name == CORE:
                desired.update(
                    {
                        "/var/lib/go-admin-kit/edgecert": (
                            p["mounts"]["edge_cert"],
                            False,
                        ),
                        "/var/lib/go-admin-kit/gateway": (
                            p["mounts"]["edge_cert"] + "/traefik-dynamic/gateway",
                            False,
                        ),
                    }
                )
            require(
                all(m["Type"] == "bind" for m in mounts)
                and {
                    m["Target"]: (m["Source"], m.get("ReadOnly", False)) for m in mounts
                }
                == desired,
                "service mount drift",
            )
            hosts = []
            for t in tasks:
                require(
                    t["DesiredState"] == "running"
                    and t["Status"]["State"] == "running",
                    "task is not running",
                )
                require(
                    t["Spec"]["ContainerSpec"]["Image"] == p["images"][name],
                    "task uses a different digest",
                )
                require(
                    t["NodeID"] in active_ids, "task scheduled outside eligible nodes"
                )
                hosts.append(t["NodeID"])
            if expected > 1:
                require(len(set(hosts)) == expected, "replicas share a node")
            report["services"][fq] = {
                "running": len(hosts),
                "nodes": hosts,
                "tasks": {t["ID"]: t["NodeID"] for t in tasks},
            }
        except (Failure, KeyError, IndexError) as e:
            report["blockers"].append(f"{fq}: {e}")
    if with_node_reports:
        check_reports(p, args.nodes, active, report)
    if not report["blockers"]:
        try:
            routes = ("ready", "oauth") if stack_filter == "gak-core" else GATEWAY_PATHS
            report["gateway_probe"] = probe_gateway(
                args.gateway_url, routes, args.attempts
            )
        except Failure as exc:
            report["blockers"].append(str(exc))
    report["ready"] = not report["blockers"]
    return report


def persistent_targets(path, plan):
    signature = {}
    for stack in check_bundle(path, plan).values():
        for name, service in stack["services"].items():
            env = service.get("environment", {})
            location = {
                k: env.get(k)
                for k in ("DB_HOST", "DB_PORT", "DB_NAME", "DB_SEARCH_PATH")
            }
            sentinel = env.get("REDIS_SENTINEL_ADDRS")
            if sentinel:
                location["redis"] = [
                    env["REDIS_SENTINEL_MASTER"],
                    sorted(sentinel_targets(sentinel)),
                ]
            elif env.get("REDIS_HOST"):
                location["redis"] = endpoint(
                    env["REDIS_HOST"], int(env.get("REDIS_PORT", 6379))
                )
            location["nats"] = sorted(
                endpoint(v.strip(), 4222)
                for v in env.get("NATS_URL", "").split(",")
                if v.strip()
            )
            storage = env.get("IM_STORAGE_TYPE") or env.get("UPLOAD_STORAGE_TYPE")
            location["storage"] = storage
            if storage in ("s3", "minio"):
                prefix = "UPLOAD_" + storage.upper() + "_"
                for key in ("ENDPOINT", "BUCKET", "REGION"):
                    location[key] = env.get(prefix + key)
            signature[name] = location
    return signature


def rollback_inputs(args):
    plans = {}
    for side, path, nodes in (
        ("current", args.current, args.current_nodes),
        ("target", args.plan, args.nodes),
    ):
        p = read_release(path)
        if (
            args.from_mixed
            and side == "current"
            or args.recover
            and not args.from_mixed
            and side == "target"
        ):
            check_bundle(path, p)
        else:
            checked = preflight(argparse.Namespace(plan=path, nodes=nodes))
            require(
                checked["ready"], side + " preflight: " + ", ".join(checked["blockers"])
            )
        plans[side] = p
    require(
        plans["current"]["release"]["id"] != plans["target"]["release"]["id"],
        "current and target bundles are identical",
    )
    require(
        plans["current"]["mounts"] == plans["target"]["mounts"],
        "storage paths changed; reconcile persistent data before switching",
    )
    require(
        persistent_targets(args.current, plans["current"])
        == persistent_targets(args.plan, plans["target"]),
        "database, cache, message broker or object storage destination changed; reconcile persistent data before switching",
    )
    return plans


def live_releases(plans, allow_target):
    for name in SERVICES:
        fq = ("gak-core_" if name == CORE else "gak_") + name
        spec = json.loads(docker("service", "inspect", fq).stdout)[0]["Spec"]
        release = spec.get("Labels", {}).get(RELEASE_LABEL)
        image = spec["TaskTemplate"]["ContainerSpec"]["Image"]
        options = plans.values() if allow_target else (plans["current"],)
        require(
            any(
                release == p["release"]["id"] and image == p["images"][name]
                for p in options
            ),
            fq + ": live release or digest differs from the named bundles",
        )


def write_journal(path, record):
    # Rename writes on the same filesystem. Persist the recovery phase before
    # giving Docker any command that may change either stack.
    path = Path(path)
    with tempfile.NamedTemporaryFile(dir=path.parent, mode="w", delete=False) as tmp:
        try:
            json.dump(record, tmp)
            tmp.write("\n")
            tmp.flush()
            os.fsync(tmp.fileno())
            tmp.close()
            os.replace(tmp.name, path)
            fd = os.open(path.parent, os.O_RDONLY)
            try:
                os.fsync(fd)
            finally:
                os.close(fd)
        finally:
            Path(tmp.name).unlink(missing_ok=True)


def stage_bundle(args, path, record, phase):
    for stack in ("gak-core", "gak"):
        record.update(phase=phase, stack=stack)
        write_journal(args.journal, record)
        # Recheck bundled bytes before each independently accepted Docker update.
        expected = record["target" if phase == "applying" else "current"]
        p = read_release(path)
        require(p["release"]["id"] == expected, "bundle changed during rollback")
        verified = check_bundle(path, p)
        spec = verified[stack]
        for svc in spec["services"].values():
            svc["deploy"]["labels"][RELEASE_LABEL] = expected
        # Deploy exactly the bytes just checked, even if someone subsequently
        # edits the original directory. These files contain resolved secrets.
        with tempfile.TemporaryDirectory() as temp:
            manifest = Path(temp) / (stack + ".json")
            save(manifest, spec)
            docker(
                "stack",
                "deploy",
                "--detach=false",
                "--resolve-image",
                "never",
                "--with-registry-auth",
                "-c",
                str(manifest),
                stack,
                timeout=900,
            )
        check = verify_live(
            argparse.Namespace(
                plan=path, gateway_url=args.gateway_url, attempts=args.attempts
            ),
            with_node_reports=False,
            stack_filter="gak-core" if stack == "gak-core" else None,
        )
        require(
            check["ready"], "stack acceptance failed: " + ", ".join(check["blockers"])
        )


ROLLBACK_LOCK = "gak-ha-application-release-lock"


def acquire_release_config(record, recover):
    # Docker config names are unique across all Swarm managers. Match the
    # random owner in the operator's protected journal before reclaiming it.
    if recover:
        existing = docker(
            "config", "ls", "--filter", "name=" + ROLLBACK_LOCK, "--format", "{{.Name}}"
        ).stdout.split()
        if ROLLBACK_LOCK in existing:
            saved = json.loads(docker("config", "inspect", ROLLBACK_LOCK).stdout)[0]
            require(
                saved["Spec"].get("Labels", {}).get("gak.ha.operation")
                == record["owner"],
                "another manager owns the release lock",
            )
            return saved["ID"]
    with tempfile.TemporaryDirectory() as temp:
        marker = Path(temp) / "operation.json"
        save(marker, {"current": record["current"], "target": record["target"]})
        result = docker(
            "config",
            "create",
            "--label",
            "gak.ha.operation=" + record["owner"],
            ROLLBACK_LOCK,
            str(marker),
            fail=False,
        )
    require(
        result.returncode == 0,
        "could not acquire the cluster release lock; inspect the outstanding operation",
    )
    return result.stdout.strip()


def rollback(args):
    require(
        not args.recover or args.apply,
        "use --apply --recover to restore the journal's original bundle",
    )
    require(
        not args.apply or args.journal, "--apply requires a new private --journal path"
    )
    gateway_origin(args.gateway_url)
    require(1 <= args.attempts <= 10, "probe attempts must be between 1 and 10")
    plans = rollback_inputs(args)
    releases = {side: p["release"]["id"] for side, p in plans.items()}
    if not args.apply:
        live_releases(plans, args.from_mixed)
        return {"action": "preview", "stacks": ["gak-core", "gak"], **releases}
    require_local_docker()
    manager = docker("info", "--format", "{{.Swarm.NodeID}}").stdout.strip()
    require(manager, "local manager identity missing")
    if args.recover:
        record = load(args.journal)
        require(
            record.get("manager") == manager,
            "recover on the same manager as the original operation",
        )
        require(
            all(record[k] == v for k, v in releases.items())
            and record["mixed"] == args.from_mixed
            and re.fullmatch("[0-9a-f]{32}", record["owner"])
            and record["phase"] not in ("target_converged", "restored"),
            "journal does not match an unfinished operation",
        )
    else:
        record = {
            **releases,
            "manager": manager,
            "mixed": args.from_mixed,
            "owner": uuid.uuid4().hex,
            "phase": "planned",
        }
        save(args.journal, record)  # reserve the path exclusively
        write_journal(
            args.journal, record
        )  # persist owner before taking the cluster lease
    lease = acquire_release_config(record, args.recover)
    try:
        live_releases(plans, args.recover or args.from_mixed)
    except Exception:
        if not args.recover:
            docker("config", "rm", lease)
        raise
    target_error = None
    if not args.recover or args.from_mixed:
        try:
            stage_bundle(args, args.plan, record, "applying")
        except (Failure, OSError, ValueError, KeyError, IndexError) as exc:
            target_error = str(exc)
    if args.from_mixed and target_error:
        record.update(phase="recovery_required", error=target_error)
        write_journal(args.journal, record)
        raise Failure(
            "target still incomplete; retry the same --from-mixed operation with --apply --recover: "
            + target_error
        )
    if (args.recover and not args.from_mixed) or target_error:
        try:
            stage_bundle(args, args.current, record, "restoring")
        except (Failure, OSError, ValueError, KeyError, IndexError) as exc:
            record.update(phase="recovery_required", error=str(exc))
            write_journal(args.journal, record)
            raise Failure(
                "bundle restoration incomplete; keep the journal and retry --apply --recover: "
                + str(exc)
            ) from exc
        status = "restored"
    else:
        status = "target_converged"
    # Record which outcome actually converged. A fresh per-node verify remains
    # required for container-health evidence independent of the manager.
    record.update(phase="releasing", outcome=status)
    write_journal(args.journal, record)
    docker("config", "rm", lease)
    record.update(phase=status)
    write_journal(args.journal, record)
    if target_error:
        raise Failure(
            "target rollback failed; original bundle restored: " + target_error
        )
    return {
        "status": status,
        **releases,
        "journal": str(args.journal),
        "post_node_verify_required": True,
    }


def gateway_args(cmd):
    cmd.add_argument(
        "--gateway-url",
        default=os.environ.get(
            "GAK_GATEWAY_URL",
            "http://127.0.0.1:" + os.environ.get("GATEWAY_PORT", "18100"),
        ),
    )
    cmd.add_argument("--attempts", type=int, default=3)


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    sub = cli.add_subparsers(dest="action", required=True)
    cmd = sub.add_parser("render")
    cmd.add_argument("--plan", required=True)
    cmd.add_argument("--out", required=True)
    cmd.add_argument("--microservices", default=str(ROOT / "microservices"))
    cmd.add_argument("--env-file")
    cmd = sub.add_parser("node-check")
    cmd.add_argument("--plan", required=True)
    cmd.add_argument("--out", required=True)
    cmd = sub.add_parser("rollback")
    gateway_args(cmd)
    cmd.add_argument("--current", required=True)
    cmd.add_argument("--current-nodes", required=True)
    cmd.add_argument("--plan", required=True)
    cmd.add_argument("--nodes", required=True)
    cmd.add_argument("--journal")
    cmd.add_argument("--apply", action="store_true")
    cmd.add_argument("--recover", action="store_true")
    cmd.add_argument(
        "--from-mixed",
        action="store_true",
        help="finish a partial two-release rollout toward the explicitly selected good bundle",
    )
    cmd = sub.add_parser("probe")
    gateway_args(cmd)
    cmd.add_argument("routes", choices=GATEWAY_PATHS, nargs="+")
    for name in ("preflight", "verify"):
        cmd = sub.add_parser(name)
        cmd.add_argument("--plan", required=name == "verify")
        cmd.add_argument("--nodes")
        if name == "verify":
            gateway_args(cmd)
    args = cli.parse_args()
    try:
        if args.action == "rollback" and args.apply:
            helper = ROOT / "scripts/deploy-lock.py"
            lock = [sys.executable, str(helper)]
            done = run([*lock, "check", "remote", str(ROOT)], fail=False)
            if done.returncode:
                os.execv(
                    sys.executable,
                    [
                        *lock,
                        "run",
                        "remote",
                        str(ROOT),
                        sys.executable,
                        str(Path(__file__).resolve()),
                        *sys.argv[1:],
                    ],
                )
        result = {
            "rollback": rollback,
            "probe": probe,
            "preflight": preflight,
            "verify": verify,
            "render": render,
            "node-check": node_check,
        }[args.action](args)
        print(json.dumps(result, ensure_ascii=False, indent=2))
        return 0 if result.get("ready", True) else 1
    except (Failure, OSError, ValueError, TypeError, KeyError, IndexError) as exc:
        print(json.dumps({"ready": False, "blockers": [str(exc)]}, ensure_ascii=False))
        return 1


if __name__ == "__main__":
    sys.exit(main())
