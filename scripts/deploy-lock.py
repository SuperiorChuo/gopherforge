#!/usr/bin/env python3
"""Process-owned deployment locks and an rsync receiver that retains the lock.

The remote receiver runs the post-sync command only after a successful transfer.
Its lock descriptor is inherited by that command, including nested Swarm calls.
No PID leases, TTL lock removal, background SSH lock holders or unlock tokens.
"""
import fcntl
import hashlib
import json
import os
from pathlib import Path
import shlex
import subprocess
import sys
import tempfile

LOCK_ENV = "GAK_DEPLOY_LOCK_FDS"
BUSY = 75


def lock_path(kind, root):
    if kind == "remote":
        path = Path(os.environ.get("GAK_DEPLOY_LOCK_FILE", "/tmp/go-admin-kit-deploy.lock"))
        if not path.is_absolute():
            raise ValueError("GAK_DEPLOY_LOCK_FILE must be an absolute path")
        return path
    if kind not in ("local", "daemon"):
        raise ValueError("unknown lock scope: " + kind)
    digest = hashlib.sha256(os.path.realpath(root).encode()).hexdigest()[:24]
    directory = Path(os.environ.get("GAK_LOCAL_LOCK_DIR", tempfile.gettempdir()))
    if not directory.is_absolute():
        raise ValueError("GAK_LOCAL_LOCK_DIR must be an absolute path")
    if directory.resolve().is_relative_to(Path(root).resolve()):
        raise ValueError("GAK_LOCAL_LOCK_DIR must stay outside the source/build tree")
    return directory / f"go-admin-kit-{kind}-{os.getuid()}-{digest}.lock"


def inherited_locks():
    try:
        value = json.loads(os.environ.get(LOCK_ENV, "{}"))
        return value if isinstance(value, dict) else {}
    except ValueError:
        return {}


def held_fd(path):
    """Validate the actual inherited descriptor, not just an environment flag."""
    try:
        fd = inherited_locks()[str(path)]
        if not isinstance(fd, int) or isinstance(fd, bool) or fd < 3:
            return None
        actual, expected = os.fstat(fd), path.stat()
        if (actual.st_dev, actual.st_ino) != (expected.st_dev, expected.st_ino):
            return None
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        return fd
    except (KeyError, OSError):
        return None


def acquire(path):
    path = path.absolute()
    inherited = held_fd(path)
    if inherited is not None:
        return inherited
    path.parent.mkdir(parents=True, exist_ok=True)
    fd = os.open(path, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        os.close(fd)
        print(f"[deploy-lock] 正在同步或部署，请稍后重试：{path}", file=sys.stderr)
        raise SystemExit(BUSY)
    os.set_inheritable(fd, True)
    locks = inherited_locks()
    locks[str(path)] = fd
    os.environ[LOCK_ENV] = json.dumps(locks)
    return fd


def exit_code(code):
    return 128 - code if code < 0 else code


def main(args):
    action = args[0]
    if action in ("check", "run"):
        path = lock_path(args[1], args[2]).absolute()
        if action == "check":
            return 0 if held_fd(path) is not None else 1
        acquire(path)
        os.execvp(args[3], args[3:])
    if action == "sync":
        root, remote, destination = args[1:4]
        after = args[4:]
        os.environ["GAK_DEPLOY_AFTER"] = json.dumps(after)
        rsh = shlex.join([sys.executable, str(Path(__file__).resolve()), "ssh"])
        excludes = [".git", ".DS_Store", ".claude", ".codex*", "node_modules",
                    ".pnpm-store", "dist", "tmp", ".cache", "logs", "uploads",
                    ".env", ".env.local", "**/.env", ".env.roles.*", "**/configs/config.yaml",
                    "coverage.out", "tsconfig.tsbuildinfo", "bin", "*.exe",
                    "go.work.sum", "microservices/data",
                    "/.worktrees", "/.ui-evidence", "/.pi", "/.agents", "/.harness",
                    "/docs", "/monolith", "/website", "/test-results",
                    "/microservices/web/android", "/microservices/web/ios",
                    "/microservices/web/.agent-components", "/microservices/web/e2e",
                    "/microservices/web/playwright-report", "/microservices/web/test-results",
                    "/microservices/tools/dbdoc/dbdoc"]
        command = ["rsync", "-azi", "--delete", "--timeout=" + ("0" if after else "30"),
                   "-e", rsh, "--rsync-path=__gak_deploy_receiver__"]
        command.extend("--exclude=" + value for value in excludes)
        command.extend([root.rstrip("/") + "/", remote + ":" + destination.rstrip("/") + "/"])
        # Keep the local lock in this process while rsync runs. The SSH shim must
        # not inherit its descriptor mapping: the remote host has its own lock.
        fd = acquire(lock_path("local", root))
        return exit_code(subprocess.run(command, pass_fds=(fd,)).returncode)
    if action == "ssh":
        # Both GNU rsync and macOS openrsync pass this literal marker. Construct
        # ONE quoted remote shell command here, after rsync's argument splitting.
        marker = args.index("__gak_deploy_receiver__")
        connection, server_args = args[1:marker], args[marker + 1:]
        code = Path(__file__).read_text()
        command = ["python3", "-c", code, "receive", os.environ["GAK_DEPLOY_AFTER"],
                   os.environ.get("GAK_DEPLOY_LOCK_FILE", "/tmp/go-admin-kit-deploy.lock"),
                   *server_args]
        sockets = Path(os.environ.get("GAK_SSH_CONTROL_DIR", str(Path.home() / ".ssh/sockets")))
        sockets.mkdir(parents=True, exist_ok=True)
        ssh = ["ssh", "-i", os.environ.get("SSH_KEY", str(Path.home() / ".ssh/id_ed25519")),
               "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes", "-o", "ConnectTimeout=8",
               "-o", "ServerAliveInterval=10", "-o", "ServerAliveCountMax=2",
               "-o", "ControlMaster=auto", "-o", "ControlPath=" + str(sockets / "%r@%h-%p"),
               "-o", "ControlPersist=600", *connection, shlex.join(command)]
        os.environ.pop(LOCK_ENV, None)
        os.execvp("ssh", ssh)
    if action == "receive":
        after = json.loads(args[1])
        if not isinstance(after, list) or not all(isinstance(a, str) for a in after):
            raise ValueError("post-sync command must be an argv array")
        os.environ["GAK_DEPLOY_LOCK_FILE"] = args[2]
        path = lock_path("remote", "")
        destination = Path(args[-1]).resolve()
        if path.resolve().is_relative_to(destination):
            raise ValueError("GAK_DEPLOY_LOCK_FILE must stay outside the sync destination")
        fd = acquire(path)
        # rsync stdout is its wire protocol. Deployment output must go to stderr.
        result = subprocess.run(["rsync", *args[3:]], pass_fds=(fd,))
        if result.returncode:
            return exit_code(result.returncode)
        if after:
            result = subprocess.run(after, stdin=subprocess.DEVNULL,
                                    stdout=sys.stderr, pass_fds=(fd,))
            return exit_code(result.returncode)
        return 0
    raise ValueError("unknown action: " + action)


if __name__ == "__main__":
    try:
        sys.exit(main(sys.argv[1:]))
    except (OSError, ValueError, IndexError) as error:
        print(f"[deploy-lock] {error}", file=sys.stderr)
        sys.exit(1)
