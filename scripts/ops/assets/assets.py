#!/usr/bin/env python3
"""Export a private gzip stream to SSH or validate it in disposable, offline services."""

import argparse
import contextlib
import fcntl
import gzip
import hashlib
import json
import os
import secrets
import shutil
import signal
import stat
import subprocess
import sys
import tarfile
import tempfile
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
LIMIT = 2 * 1024**3
MAX_FILES = 150000
LABEL = "gak.assets.job"
UPLOADS = {"gak-core_allinone-core": "core", "gak_im-service": "im"}
MINIO = "go-admin-kit-minio"
NATS = "go-admin-kit-nats"


def require(condition, message):
    if not condition:
        raise ValueError(message)


def run(*cmd, data=b"", cwd=None, timeout=240):
    # Never print command arguments, object names, container metadata or raw diagnostics.
    result = subprocess.run(
        cmd, input=data, cwd=cwd, capture_output=True, timeout=timeout, check=False
    )
    if result.returncode:
        raise RuntimeError(f"{Path(cmd[0]).name} {cmd[1]} failed ({result.returncode})")
    return result.stdout.decode().strip()


def docker(*args, **kwargs):
    return run("docker", *args, **kwargs)


def inspect(name):
    return json.loads(docker("inspect", "--type=container", name))[0]


def image(tag):
    return docker("image", "inspect", "--format", "{{.Id}}", tag)


def sha(path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda: f.read(1024**2), b""):
            h.update(block)
    return h.hexdigest()


def index(root):
    result = {}
    size = 0

    def failed(error):
        raise error

    for folder, dirs, files in os.walk(root, onerror=failed):
        for name in dirs + files:
            p = Path(folder) / name
            info = p.lstat()
            if stat.S_ISDIR(info.st_mode):
                continue
            require(
                stat.S_ISREG(info.st_mode) and info.st_nlink == 1,
                "nonregular or linked asset",
            )
            size += info.st_size
            require(size <= LIMIT and len(result) < MAX_FILES, "asset limit reached")
            result[p.relative_to(root).as_posix()] = [info.st_size, sha(p)]
    return result


def upload_paths():
    paths = {}
    for service, key in UPLOADS.items():
        ids = docker(
            "ps", "-q", "--filter", "label=com.docker.swarm.service.name=" + service
        ).split()
        require(ids, "missing upload service")
        mounts = set()
        for cid in ids:
            obj = inspect(cid)
            env = dict(e.split("=", 1) for e in obj["Config"]["Env"] if "=" in e)
            if key == "core":
                require(
                    env.get("UPLOAD_STORAGE_TYPE", "local") == "local"
                    and env.get("UPLOAD_LOCAL_PATH", "./uploads")
                    in ("./uploads", "uploads", "/app/uploads"),
                    "unrecognized upload config",
                )
            else:
                require(
                    env.get("IM_STORAGE_TYPE") in ("minio", "local"),
                    "unknown IM storage backend",
                )
            selected = [m for m in obj["Mounts"] if m["Destination"] == "/app/uploads"]
            require(
                len(selected) == 1 and selected[0]["Type"] == "volume",
                "unexpected upload mount on a replica",
            )
            mounts.add(selected[0]["Source"])
        require(len(mounts) == 1, "missing or inconsistent upload volume")
        path = Path(mounts.pop())
        require(
            path.is_dir() and path.resolve() == path and path.name == "_data",
            "unexpected volume",
        )
        paths[key] = path
    return paths


def upload_snapshot(root):
    paths = upload_paths()
    for key, source in paths.items():
        expected = index(source)
        dest = root / key
        dest.mkdir()
        for rel in expected:
            target = dest / rel
            target.parent.mkdir(parents=True, exist_ok=True)
            with (
                open(source / rel, "rb", opener=no_follow) as src,
                target.open("xb") as out,
            ):
                shutil.copyfileobj(src, out, 1024**2)
        require(
            index(dest) == expected == index(source), "upload set changed during export"
        )
    require(paths == upload_paths(), "upload service changed during export")


def no_follow(path, flags):
    return os.open(path, flags | os.O_NOFOLLOW)


def js_state(cid):
    value = json.loads(
        docker(
            "exec",
            cid,
            "wget",
            "-qO-",
            "http://127.0.0.1:8222/jsz?streams=true&consumers=true&config=true",
        )
    )
    require(type(value.get("streams")) is int, "missing JetStream state")
    streams = {}
    for account in value.get("account_details", []):
        require(
            account["name"] == "$G",
            "only the dedicated default JetStream account is supported",
        )
        for stream in account.get("stream_detail", []):
            require(
                stream["config"]["storage"] == "file", "memory stream not recoverable"
            )
            consumers = sorted(c["name"] for c in stream.get("consumer_detail", []))
            require(stream["name"] not in streams, "duplicate stream")
            s = stream["state"]
            require(
                len(set(consumers)) == len(consumers) == s["consumer_count"],
                "incomplete JetStream consumer list",
            )
            streams[stream["name"]] = [
                s["messages"],
                s["first_seq"],
                s["last_seq"],
                consumers,
            ]
    require(len(streams) == value.get("streams", 0), "incomplete JetStream stream list")
    return streams


def equivalent_streams(expected, actual):
    # A never-written stream reports first_seq=0 before its first snapshot
    # and first_seq=1 after restore. A purged/expired stream has last_seq>0
    # and must retain its exact cursor. Never normalize nonempty streams.
    def canonical(state):
        return {
            k: [
                count,
                0 if count == last == 0 and first in (0, 1) else first,
                last,
                consumers,
            ]
            for k, (count, first, last, consumers) in state.items()
        }

    return bool(expected) and canonical(expected) == canonical(actual)


class Job:
    def __init__(self):
        self.tag = LABEL + "=" + secrets.token_hex(12)
        self.box = image("natsio/nats-box:latest")
        self.minio = inspect(MINIO)
        self.nats = inspect(NATS)
        self.common = [
            "--pull=never",
            "--label",
            self.tag,
            "--cpus=0.5",
            "--pids-limit=128",
            "--cap-drop=ALL",
            "--security-opt=no-new-privileges",
            "--log-driver=none",
            "-e",
            "GOMAXPROCS=2",
        ]

    def cleanup(self):
        ids = docker("ps", "-aq", "--no-trunc", "--filter", "label=" + self.tag).split()
        if ids:
            docker("rm", "-fv", *ids)
        require(
            not docker("ps", "-aq", "--filter", "label=" + self.tag),
            "cleanup incomplete",
        )

    def cli(self, cid, path, task):
        opts = (
            ["--check", "--consumers", "--critical-warnings", "--force"]
            if task == "backup"
            else []
        )
        mount = f"{path}:/backup" + (":ro" if task == "restore" else "")
        docker(
            "run",
            "--rm",
            *self.common,
            "--network=container:" + cid,
            "--memory=192m",
            "--user=0:0",
            "-v",
            mount,
            "--entrypoint=nats",
            self.box,
            "--server=nats://127.0.0.1:4222",
            "--timeout=60s",
            "account",
            task,
            *opts,
            "/backup/js",
            timeout=900,
        )

    def export(self, root):
        upload_snapshot(root)
        require(
            self.minio["NetworkSettings"]["Ports"].get("9000/tcp")
            == [{"HostIp": "127.0.0.1", "HostPort": "9000"}],
            "unexpected MinIO publishing address",
        )
        env = dict(e.split("=", 1) for e in self.minio["Config"]["Env"] if "=" in e)
        keys = [env["MINIO_ROOT_USER"], env["MINIO_ROOT_PASSWORD"]]
        report = run(
            str(HERE / "minio-transfer"),
            "backup",
            data=json.dumps(keys).encode(),
            cwd=root,
            timeout=840,
        )
        require(inspect(MINIO)["Id"] == self.minio["Id"], "MinIO changed during export")
        cid = self.nats["Id"]
        state = js_state(cid)
        require(state, "no JetStream streams")
        directory = root / "nats"
        directory.mkdir()
        self.cli(cid, directory, "backup")
        require(state == js_state(cid), "JetStream changed during export, retry")
        require(
            {d.name for d in (directory / "js").iterdir() if d.is_dir()} == set(state),
            "missing stream backup",
        )
        for name in state:
            for file in ("backup.json", "stream.tar.s2"):
                require(
                    (directory / "js" / name / file).stat().st_size > 0,
                    "empty stream backup",
                )
        (directory / "expected.json").write_text(json.dumps(state))
        print(
            "snapshot",
            report,
            "streams",
            len(state),
            "consumers",
            sum(len(row[3]) for row in state.values()),
            file=sys.stderr,
        )

    def isolated(self, img, *args):
        cid = docker(
            "run",
            "-d",
            *self.common,
            "--network=none",
            "--memory=512m",
            "--memory-swap=512m",
            "--tmpfs",
            "/data:rw,nosuid,nodev,mode=1777,size=256m",
            "--tmpfs",
            "/tmp:rw,size=32m",
            *args[: args.index("--")],
            img,
            *args[args.index("--") + 1 :],
        )
        obj = inspect(cid)
        require(
            obj["Config"]["Labels"].get(LABEL) == self.tag.split("=")[1]
            and obj["HostConfig"]["NetworkMode"] == "none",
            "drill isolation failed",
        )
        return cid

    def drill(self, root):
        keys = ["isolated-drill", secrets.token_hex(32)]
        print("creating offline MinIO", flush=True)
        minio = self.isolated(
            self.minio["Image"],
            "-e",
            "MINIO_ROOT_USER=" + keys[0],
            "-e",
            "MINIO_ROOT_PASSWORD=" + keys[1],
            "--entrypoint=minio",
            "--",
            "server",
            "/data",
            "--address",
            ":9000",
        )
        print("creating offline NATS", flush=True)
        nats = self.isolated(
            self.nats["Image"],
            "--entrypoint=nats-server",
            "--",
            "-js",
            "-sd",
            "/data",
            "-m",
            "8222",
        )
        for cid, cmd, url in (
            (minio, ["curl", "-fsS"], "http://127.0.0.1:9000/minio/health/ready"),
            (nats, ["wget", "-qO-"], "http://127.0.0.1:8222/healthz"),
        ):
            until = time.monotonic() + 100
            while True:
                try:
                    docker("exec", cid, *cmd, url)
                    break
                except RuntimeError:
                    require(time.monotonic() < until, "drill service readiness timeout")
                    time.sleep(2)
        print("restoring into empty buckets", flush=True)
        print(
            "MinIO readback",
            docker(
                "run",
                "--rm",
                "-i",
                *self.common,
                "--memory=192m",
                "--read-only",
                "--network=container:" + minio,
                "-v",
                f"{root}:/backup:ro",
                "-v",
                str(HERE / "minio-transfer") + ":/transfer:ro",
                "-w",
                "/backup",
                "--entrypoint=/transfer",
                image("alpine:3.24"),
                "drill",
                data=json.dumps(keys).encode(),
                timeout=840,
            ),
            flush=True,
        )
        require(not js_state(nats), "target JetStream not empty")
        self.cli(nats, root / "nats", "restore")
        expected = json.loads((root / "nats" / "expected.json").read_text())
        actual = js_state(nats)
        if not equivalent_streams(expected, actual):
            time.sleep(3)
            actual = js_state(nats)
            for i, k in enumerate(sorted(set(expected) | set(actual))):

                def counters(v):
                    return [*v[:3], len(v[3])] if v else []

                if actual.get(k) != expected.get(k):
                    print(
                        "snapshot comparison",
                        i,
                        "messages first last consumers",
                        counters(expected.get(k)),
                        counters(actual.get(k)),
                        flush=True,
                    )
        require(equivalent_streams(expected, actual), "restored stream state mismatch")
        print(
            "JetStream restored",
            len(actual),
            "streams",
            sum(v[0] for v in actual.values()),
            "messages",
            sum(len(v[3]) for v in actual.values()),
            "consumers",
        )
        print(
            "verified local uploads", len(index(root / "core")), len(index(root / "im"))
        )


def pack(root, stream):
    files = index(root)
    manifest = root / "manifest.json"
    manifest.write_text(json.dumps({"version": 1, "files": files}, sort_keys=True))
    with (
        gzip.GzipFile(fileobj=stream, mode="wb", compresslevel=2) as gz,
        tarfile.open(fileobj=gz, mode="w|") as tf,
    ):
        for rel in ["manifest.json", *sorted(files)]:
            tf.add(root / rel, arcname=rel, recursive=False)


def unpack(root, stream):
    with gzip.GzipFile(fileobj=stream, mode="rb") as gz:
        extract(root, gz)
        # The second zero block can fall beyond tarfile's current buffer.
        # Read until gzip itself reports EOF so CRC and ISIZE are checked.
        tail = gz.read(1024 * 1024 + 1)
        require(
            len(tail) <= 1024 * 1024 and not tail.strip(b"\x00"),
            "unexpected data beyond tar end",
        )
    meta = root / "manifest.json"
    require(meta.stat().st_size < 32 * 1024**2, "oversized manifest")
    expected = json.loads(meta.read_text())
    meta.unlink()
    require(
        expected["version"] == 1 and expected["files"] == index(root),
        "archive integrity failure",
    )
    for key in UPLOADS.values():
        (root / key).mkdir(exist_ok=True)


def extract(root, gz):
    size = 0
    with tarfile.open(fileobj=gz, mode="r|") as tf:
        for i, m in enumerate(tf):
            size += m.size
            require(
                i <= MAX_FILES and 0 <= m.size and size <= LIMIT + 32 * 1024**2,
                "archive exceeds safety limits",
            )
            parts = m.name.split("/")
            require(
                m.isreg()
                and not m.issparse()
                and all(p not in ("", ".", "..") for p in parts)
                and (
                    m.name == "manifest.json"
                    or parts[0] in {"core", "im", "minio", "nats"}
                ),
                "unsafe archive member",
            )
            target = root / m.name
            target.parent.mkdir(parents=True, exist_ok=True)
            with tf.extractfile(m) as src, target.open("xb") as out:
                shutil.copyfileobj(src, out, 1024**2)


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=["export", "drill"])
    args = parser.parse_args()
    require(os.getuid() == 0, "run on the Linux Docker host")
    require(
        not os.getenv("DOCKER_HOST") and not os.getenv("DOCKER_CONTEXT"),
        "use the local daemon",
    )
    os.environ["DOCKER_HOST"] = "unix:///var/run/docker.sock"
    require(shutil.disk_usage(HERE).free > LIMIT * 3, "insufficient staging space")
    with (HERE / ".lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        job = Job()
        with contextlib.ExitStack() as stack:
            root = Path(
                stack.enter_context(
                    tempfile.TemporaryDirectory(dir=HERE, prefix=".snapshot-")
                )
            )
            stack.callback(job.cleanup)
            if args.mode == "export":
                require(not sys.stdout.isatty(), "stdout must be a private pipe")
                job.export(root)
                pack(root, sys.stdout.buffer)
            else:
                unpack(root, sys.stdin.buffer)
                job.drill(root)


if __name__ == "__main__":

    def stop(sig, frame):
        raise SystemExit(128 + sig)

    for sig in (signal.SIGTERM, signal.SIGHUP):
        signal.signal(sig, stop)
    try:
        main()
    except (
        OSError,
        EOFError,
        subprocess.SubprocessError,
        tarfile.TarError,
        RuntimeError,
        ValueError,
        KeyError,
        TypeError,
    ) as exc:
        msg = (
            str(exc) if type(exc) in (ValueError, RuntimeError) else type(exc).__name__
        )
        tb = exc.__traceback__
        while tb.tb_next:
            tb = tb.tb_next
        print(
            "asset job failed:",
            msg,
            tb.tb_frame.f_code.co_name,
            tb.tb_lineno,
            file=sys.stderr,
        )
        raise SystemExit(1)
