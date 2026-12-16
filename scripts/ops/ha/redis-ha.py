#!/usr/bin/env python3
"""Render one fresh Redis/Sentinel node, or exercise isolated Docker replicas.

Never attaches to an existing server. Production files contain passwords and
must be generated locally on each intended host, outside the source tree.
"""

import argparse
import concurrent.futures
import hashlib
import ipaddress
import json
import os
import re
import secrets
import signal
import stat
import subprocess as sp
import sys
import time
from pathlib import Path

IMAGE = "redis:8-alpine"
MASTER = "gak-primary"


def address(text):
    ip = ipaddress.IPv4Address(text)
    if ip.is_loopback or not any(
        ip in ipaddress.ip_network(net)
        for net in ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16")
    ):
        raise ValueError("a private non-loopback IPv4 address is required")
    return str(ip)


def secret(path):
    info = path.lstat()
    if (
        not stat.S_ISREG(info.st_mode)
        or info.st_mode & 0o077
        or info.st_uid != os.getuid()
    ):
        raise ValueError("each password must be in an owner-only regular file")
    password = path.read_text().rstrip("\r\n")
    if not re.fullmatch(r"[A-Za-z0-9_+=./-]{32,256}", password):
        raise ValueError(
            "use a single-line base64 or hexadecimal password of at least 32 characters"
        )
    return password


def configs(
    ip,
    primary,
    name,
    data_pw,
    sentinel_pw,
    discovery_pw,
    *,
    sentinel_ip=None,
    lab=False,
):
    ip, primary = address(ip), address(primary)
    sip = address(sentinel_ip or ip)
    if len({data_pw, sentinel_pw, discovery_pw}) != 3:
        raise ValueError(
            "use distinct Redis, Sentinel administrator and discovery passwords"
        )
    if not re.fullmatch(r"[A-Za-z0-9_.-]{1,64}", name):
        raise ValueError("invalid Sentinel master name")
    data = f"""bind 127.0.0.1 {ip}
protected-mode yes
port 6379
dir /data
requirepass {data_pw}
masterauth {data_pw}
appendonly yes
appendfsync everysec
save ""
maxmemory {"48mb" if lab else "512mb"}
maxmemory-policy noeviction
replica-announce-ip {ip}
replica-announce-port 6379
replica-read-only yes
min-replicas-to-write 1
min-replicas-max-lag 10
"""
    if ip != primary:
        data += f"replicaof {primary} 6379\n"
    sentinel = f"""bind 127.0.0.1 {sip}
protected-mode yes
port 26379
dir /data
requirepass {sentinel_pw}
user gak-discovery reset on #{hashlib.sha256(discovery_pw.encode()).hexdigest()} resetchannels &+switch-master &+slave-reconf-done +auth +hello +ping +client|setinfo +subscribe +sentinel|get-master-addr-by-name +sentinel|sentinels
sentinel announce-ip {sip}
sentinel announce-port 26379
sentinel monitor {name} {primary} 6379 2
sentinel auth-pass {name} {data_pw}
sentinel down-after-milliseconds {name} {"5000" if lab else "15000"}
sentinel failover-timeout {name} 60000
sentinel parallel-syncs {name} 1
"""
    return data, sentinel


def render(args):
    if os.getuid() == 0 and args.uid == 0:
        raise ValueError("Redis must run unprivileged")
    if min(args.uid, args.gid) < 1:
        raise ValueError("invalid Redis user or group")
    if os.getuid() != 0 and (os.getuid(), os.getgid()) != (args.uid, args.gid):
        raise ValueError(
            "render locally as root or the intended Redis uid/gid to preserve 0600 files"
        )
    data, sentinel = configs(
        args.ip,
        args.primary,
        args.name,
        secret(args.password_file),
        secret(args.sentinel_admin_password_file),
        secret(args.sentinel_password_file),
    )
    args.out.mkdir(mode=0o700, parents=False, exist_ok=False)
    # Mount writable directories, not individual files. Both Redis and Sentinel
    # persist topology changes using an atomic rename in the same directory.
    spec = {"services": {}}
    for role, contents in (("redis", data), ("sentinel", sentinel)):
        root = args.out / role
        root.mkdir(mode=0o700)
        conf = root / "node.conf"
        with conf.open("x") as stream:
            os.fchmod(stream.fileno(), 0o600)
            stream.write(contents)
        if os.getuid() == 0:
            os.chown(conf, args.uid, args.gid)
            os.chown(root, args.uid, args.gid)
        spec["services"][role] = {
            "image": IMAGE,
            "user": f"{args.uid}:{args.gid}",
            "network_mode": "host",
            "command": ["redis-server", "/data/node.conf"]
            + (["--sentinel"] if role == "sentinel" else []),
            "restart": "unless-stopped",
            "volumes": [f"./{role}:/data"],
            "security_opt": ["no-new-privileges:true"],
            "cap_drop": ["ALL"],
        }
    with (args.out / "compose.json").open("x") as stream:
        os.fchmod(stream.fileno(), 0o600)
        json.dump(spec, stream, indent=2)
        stream.write("\n")
    print("Wrote private node configuration. No services started.")


def docker(*args, stdin=None, timeout=120, check=True):
    result = sp.run(
        ["docker", *args],
        input=stdin,
        capture_output=True,
        text=True,
        timeout=timeout,
        check=False,
    )
    if check and result.returncode:
        # Config or command output can contain credentials. Never echo it.
        raise RuntimeError(f"docker {args[0]} exited {result.returncode}")
    return result.stdout.strip()


# Running inside a lab Sentinel. Input passwords are only passed via stdin.
PROBE = r"""
set -eu
read -r REDISCLI_AUTH
export REDISCLI_AUTH
read -r spass
read -r discovery
r() { local h="$1"; shift; redis-cli --raw -h "$h" -p 6379 "$@"; }
s() { local h="$1"; shift; REDISCLI_AUTH="$spass" redis-cli --raw -h "$h" -p 26379 sentinel "$@"; }
d() { local h="$1"; shift; REDISCLI_AUTH="$discovery" redis-cli --raw --user gak-discovery -h "$h" -p 26379 sentinel "$@"; }
primary=$1; second=$2; third=$3; shift 3
for attempt in $(seq 1 150); do
    votes=0
    leader=""
    for host in "$@"; do
        candidate=$(d "$host" get-master-addr-by-name gak-primary 2>/dev/null | head -1 || true)
        case "$candidate" in "$primary"|"$second"|"$third") ;; *) continue ;; esac
        [ -n "$leader" ] || leader=$candidate
        [ "$leader" = "$candidate" ] || continue
        s "$host" ckquorum gak-primary 2>/dev/null | grep -q '^OK' || continue
        votes=$((votes+1))
    done
    if [ "$votes" -eq "$#" ]; then
        d "$1" set gak-primary parallel-syncs 1 2>/dev/null | grep -q 'NOPERM' || exit 1
        if [ "$PHASE" = before ] && [ "$leader" = "$primary" ]; then
            if r "$primary" info replication | grep -q 'connected_slaves:2'; then
                result=$(printf 'SET ha-drill before\nWAIT 2 5000\n' | redis-cli --raw -h "$leader" -p 6379)
                if [ "$(echo "$result" | head -1)" = OK ] && [ "$(echo "$result"|tail -1)" = 2 ] &&
                   [ "$(r "$second" get ha-drill)" = before ] && [ "$(r "$third" get ha-drill)" = before ]; then
                    echo 'quorum=3 synced_replicas=2'; exit 0
                fi
            fi
        elif [ "$PHASE" = after ] && [ "$leader" != "$primary" ]; then
            follower=$second; [ "$leader" != "$second" ] || follower=$third
            if [ "$(r "$leader" get ha-drill)" = before ] && [ "$(r "$leader" set ha-recovered yes)" = OK ] &&
               [ "$(r "$follower" get ha-recovered)" = yes ]; then
                echo "quorum=$votes old_value=ok new_write=ok replica_read=ok"; exit 0
            fi
        fi
    fi
    sleep 1
done
exit 1
"""


def drill(failure):
    """One primary, two replicas, three distinct Sentinel processes, no host ports."""
    image = docker("image", "inspect", "--format", "{{.Id}}", IMAGE)
    prefix = "gak-redis-drill-" + secrets.token_hex(6)
    label = "gak.ha.drill=" + prefix
    pw, spw, discovery = (secrets.token_hex(32) for _ in range(3))
    print("isolated lab label:", label, flush=True)
    try:
        network = docker("network", "create", "--internal", "--label", label, prefix)

        def start(i):
            return docker(
                "run",
                "-d",
                "--pull=never",
                "--network",
                network,
                "--label",
                label,
                "--name",
                prefix + "-" + str(i),
                "--user",
                "999:1000",
                "--memory",
                "144m",
                "--cpus",
                "0.4",
                "--cap-drop=ALL",
                "--read-only",
                "--tmpfs",
                "/data:rw,uid=999,gid=1000,mode=0700,size=40m",
                "--entrypoint",
                "sh",
                image,
                "-ec",
                "while [ ! -f /data/ready ]; do sleep 1; done; exec redis-server /data/node.conf"
                + (" --sentinel" if i >= 3 else ""),
            )

        with concurrent.futures.ThreadPoolExecutor(3) as workers:
            ids = list(workers.map(start, range(6)))
            rows = json.loads(docker("inspect", *ids))
            ips = [
                address(row["NetworkSettings"]["Networks"][prefix]["IPAddress"])
                for row in rows
            ]

            def configure(i):
                conf = configs(
                    ips[i % 3],
                    ips[0],
                    MASTER,
                    pw,
                    spw,
                    discovery,
                    sentinel_ip=ips[3 + i % 3],
                    lab=True,
                )[i // 3]
                docker(
                    "exec",
                    "-i",
                    ids[i],
                    "sh",
                    "-ec",
                    "umask 077; cat > /data/node.conf; touch /data/ready",
                    stdin=conf,
                )

            list(workers.map(configure, range(6)))

        def probe(phase):
            first = 4 if phase == "after" and failure == "host" else 3
            out = docker(
                "exec",
                "-i",
                "-e",
                "PHASE=" + phase,
                ids[first],
                "sh",
                "-c",
                PROBE,
                "sh",
                *ips[:3],
                *ips[first:],
                stdin=pw + "\n" + spw + "\n" + discovery + "\n",
                timeout=230,
            )
            if not out.startswith(f"quorum={6 - first} "):
                raise RuntimeError("unexpected probe output")
            print(phase, out, "discovery_admin_denied=yes", flush=True)

        probe("before")
        at = time.monotonic()
        victims = [ids[0], ids[3]] if failure == "host" else [ids[0]]
        docker("stop", "--time", "8", *victims)
        probe("after")
        print(
            "stop and verification elapsed %.1fs" % (time.monotonic() - at), flush=True
        )
    finally:
        # Only resources with this unique invocation label, even after partial creation.
        try:
            remaining = docker("ps", "-aq", "--filter", "label=" + label).split()
            if remaining:
                docker("rm", "-fv", *remaining, timeout=180)
        finally:
            networks = docker(
                "network", "ls", "-q", "--filter", "label=" + label
            ).split()
            if networks:
                docker("network", "rm", *networks)
        print("removed isolated Redis lab", flush=True)


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    test = commands.add_parser("drill")
    test.add_argument(
        "--failure",
        choices=["host", "process"],
        default="host",
        help="stop both colocated processes or just the original Redis primary",
    )
    init = commands.add_parser("render")
    init.add_argument("--ip", required=True)
    init.add_argument("--primary", required=True)
    init.add_argument("--name", default=MASTER)
    init.add_argument("--password-file", required=True, type=Path)
    init.add_argument("--sentinel-admin-password-file", required=True, type=Path)
    init.add_argument("--sentinel-password-file", required=True, type=Path)
    init.add_argument("--uid", default=999, type=int)
    init.add_argument("--gid", default=1000, type=int)
    init.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    if args.action == "drill":

        def shutdown(signum, frame):
            raise SystemExit(128 + signum)

        signal.signal(signal.SIGTERM, shutdown)
        signal.signal(signal.SIGHUP, shutdown)
        drill(args.failure)
    else:
        render(args)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, OSError, sp.TimeoutExpired, RuntimeError) as err:
        print("redis-ha:", err, file=sys.stderr)
        raise SystemExit(1)
