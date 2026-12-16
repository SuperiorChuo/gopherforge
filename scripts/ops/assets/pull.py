#!/usr/bin/env python3
"""Mac receiver. Only ciphertext and checksums persist on disk."""

import argparse
import fcntl
import hashlib
import os
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import time
import zlib
from pathlib import Path

BASE = Path.home() / "Library/Application Support/GoAdminKit"
TOOLS = BASE / "pg-pull"
KEY = Path.home() / ".config/gak-backup/identity.agekey"
NAME = re.compile(r"assets-(\d{8}T\d{6}Z)\.([0-9a-f]{64})\.tar\.gz\.age")
MAX = 2200 * 1024**2


def require(ok, msg):
    if not ok:
        raise ValueError(msg)


def private(path):
    st = path.lstat()
    require(
        not stat.S_ISLNK(st.st_mode)
        and not st.st_mode & 0o077
        and st.st_uid == os.getuid(),
        "insecure local backup permissions",
    )


def pipe(source, sink=None):
    h = hashlib.sha256()
    decoded = 0
    check = zlib.decompressobj(31)
    n = 0
    while True:
        block = source.read(1024**2)
        if not block:
            break
        if not n:
            require(block.startswith(b"\x1f\x8b"), "not a gzip archive")
        n += len(block)
        require(n <= MAX, "archive limit reached")
        h.update(block)
        chunk = block
        while chunk:
            decoded += len(check.decompress(chunk, 1024**2))
            require(
                decoded < 3 * 1024**3 and not check.unused_data, "invalid gzip payload"
            )
            chunk = check.unconsumed_tail
        if sink is not None:
            sink.write(block)
    require(n > 32, "empty backup")
    require(check.eof, "truncated gzip stream")
    return h.hexdigest()


def decode(path):
    return [str(TOOLS / "age"), "-d", "-i", str(KEY), str(path)]


def verify(path, digest):
    private(path)
    with subprocess.Popen(decode(path), stdout=subprocess.PIPE) as p:
        with p.stdout:
            require(pipe(p.stdout) == digest, "digest mismatch")
        require(p.wait() == 0, "unauthenticated archive")


def receive(command, dest):
    require(shutil.disk_usage(dest).free > MAX * 3, "insufficient free space")
    recipient = subprocess.check_output(
        [str(TOOLS / "age-keygen"), "-y", str(KEY)], text=True
    ).strip()
    with tempfile.NamedTemporaryFile(dir=dest, prefix=".partial-") as out:
        with subprocess.Popen(command, stdout=subprocess.PIPE) as remote:
            with (
                remote.stdout,
                subprocess.Popen(
                    [str(TOOLS / "age"), "-r", recipient],
                    stdin=subprocess.PIPE,
                    stdout=out,
                ) as encrypt,
            ):
                with encrypt.stdin:
                    digest = pipe(remote.stdout, encrypt.stdin)
                require(encrypt.wait() == 0, "age encryption failed")
            require(remote.wait() == 0, "remote export failed")
        out.flush()
        os.fsync(out.fileno())
        verify(Path(out.name), digest)
        stamp = time.strftime("%Y%m%dT%H%M%SZ", time.gmtime())
        final = dest / f"assets-{stamp}.{digest}.tar.gz.age"
        os.link(out.name, final)
    print("encrypted and verified", final.name, final.stat().st_size, flush=True)


def drill(command, path):
    match = NAME.fullmatch(path.name)
    require(match, "unexpected archive name")
    # Validate entire stream, including the final age tag, before forwarding any plaintext.
    private(path)
    with path.open("rb") as source:
        # Hold one descriptor across both passes. A concurrent rename cannot
        # change which ciphertext is forwarded to the isolated service.
        decoder = decode(path)[:-1]
        with subprocess.Popen(decoder, stdin=source, stdout=subprocess.PIPE) as check:
            with check.stdout:
                require(pipe(check.stdout) == match.group(2), "digest mismatch")
            require(check.wait() == 0, "unauthenticated archive")
        source.seek(0)
        with subprocess.Popen(decoder, stdin=source, stdout=subprocess.PIPE) as p:
            with p.stdout:
                subprocess.run(command, stdin=p.stdout, check=True, timeout=2400)
            require(p.wait() == 0, "second decryption failed")


def main():
    os.umask(0o077)
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("host")
    p.add_argument("--dir", type=Path, default=BASE / "asset-pull/archives")
    p.add_argument("--helper", default="/opt/go-admin-kit/ops/assets/assets.py")
    p.add_argument("--drill", action="store_true")
    p.add_argument("--if-due", action="store_true")
    args = p.parse_args()
    require(
        re.fullmatch(r"[a-zA-Z0-9_][a-zA-Z0-9_@.\-]*", args.host), "invalid SSH host"
    )
    require(
        re.fullmatch(
            r"/opt/go-admin-kit/(?:ops|backups)/[a-zA-Z0-9_./-]+/assets.py", args.helper
        )
        and ".." not in args.helper,
        "unsafe helper path",
    )
    args.dir.mkdir(mode=0o700, parents=True, exist_ok=True)
    for path in (args.dir, args.dir.parent, TOOLS, KEY.parent, KEY):
        private(path)
    ssh = [
        "/usr/bin/ssh",
        "-T",
        "-oBatchMode=yes",
        "-oStrictHostKeyChecking=yes",
        "-oConnectTimeout=12",
        "-oServerAliveInterval=25",
        "-oServerAliveCountMax=3",
        args.host,
    ]
    with (args.dir / ".lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        copies = sorted(f for f in args.dir.iterdir() if NAME.fullmatch(f.name))
        if args.drill:
            require(copies, "no verified archive available")
            drill(ssh + ["python3 -B " + args.helper + " drill"], copies[-1])
        elif (
            args.if_due
            and copies
            and 0 <= time.time() - copies[-1].stat().st_mtime < 20 * 3600
        ):
            verify(copies[-1], NAME.fullmatch(copies[-1].name).group(2))
            print("recent backup verified")
        else:
            receive(ssh + ["python3 -B " + args.helper + " export"], args.dir)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, OSError, zlib.error, subprocess.SubprocessError) as exc:
        print(
            "asset pull failed:",
            str(exc) if type(exc) == ValueError else type(exc).__name__,
            file=sys.stderr,
        )
        raise SystemExit(1)
