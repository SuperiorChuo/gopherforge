"""Strictly restore trusted pg_dumpall archives into isolated local Docker containers."""
import argparse
import contextlib
import gzip
import os
from pathlib import Path
import re
import secrets
import signal
import stat
import subprocess
import sys
import threading
import time
import zlib


MAIN_IMAGE = "pgvector/pgvector:0.8.7-pg18"
FSCC_IMAGE = "postgres:16-alpine"
LABEL = "gak.restore-drill"
IDENTIFIER = re.compile(r"[a-z_][a-z0-9_]{0,62}")
STAMP = re.compile(r"[0-9]{8}-[0-9]{4}")
TAGGED_STAMP = re.compile(r"(?:[A-Za-z0-9]+(?:[._-][A-Za-z0-9]+)*-)?[0-9]{8}-[0-9]{4}")
HEADER = b"-- PostgreSQL database cluster dump"
FOOTER = b"-- PostgreSQL database cluster dump complete"
MAIN_SCHEMAS = ("public", "audit_svc", "monitor_svc", "ai_svc", "bpm_svc",
                "cc_svc", "im_svc", "notify_svc", "ticket_svc")
SEEDS = ("public.tenants", "public.users", "public.roles", "public.permissions", "public.menus")
MAIN_TABLES = SEEDS + (
    "public.goose_db_version", "audit_svc.security_events", "monitor_svc.scheduled_jobs",
    "ai_svc.ai_models", "bpm_svc.bpm_process_instance", "cc_svc.cc_calls",
    "im_svc.im_conversations", "ticket_svc.ticket_tickets",
)
FSCC_TABLES = ("public.cc_calls", "public.cc_extensions", "public.cc_gateways")


class DrillError(Exception):
    """Safe diagnostic: never include raw archive content or child output."""


class DrillTimeout(DrillError):
    pass


def env_int(key, default, low, high):
    text = os.getenv(key, str(default))
    if not text.isascii() or not text.isdigit() or len(text) > 12 or not low <= int(text) <= high:
        raise DrillError(f"{key} must be an integer in [{low}, {high}]")
    return int(text)


def identifier(text):
    if not IDENTIFIER.fullmatch(text):
        raise DrillError("invalid database or schema identifier")
    return text


def archives(directory, stamp, require_fscc):
    names = {f.name for f in directory.iterdir()}
    scheduled = sorted(name[5:-7] for name in names if name.startswith("main-")
                       and name.endswith(".sql.gz") and STAMP.fullmatch(name[5:-7]))
    all_generations = {name[5:-7] for name in names if name.startswith("main-")
                       and name.endswith(".sql.gz") and len(name[5:-7]) <= 80
                       and TAGGED_STAMP.fullmatch(name[5:-7])}
    if not all_generations:
        raise DrillError("no main pg_dumpall archive found")
    if not stamp:
        stamp = scheduled[-1] if scheduled else max(all_generations, key=lambda s: (s[-13:], s))
    if len(stamp) > 80 or not TAGGED_STAMP.fullmatch(stamp) or stamp not in all_generations:
        raise DrillError("requested main archive generation is missing or invalid")
    fscc = "fscc-" + stamp + ".sql.gz"
    has_fscc = any(n.startswith("fscc-") and n.endswith(".sql.gz")
                   and len(n[5:-7]) <= 80 and TAGGED_STAMP.fullmatch(n[5:-7]) for n in names)
    if (has_fscc or require_fscc) and fscc not in names:
        raise DrillError(f"generation {stamp} is missing its FSCC archive")
    selected = [("main", directory / ("main-" + stamp + ".sql.gz"))]
    if fscc in names:
        selected.append(("fscc", directory / fscc))
    return stamp, selected


@contextlib.contextmanager
def verified_archive(path, limit):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as archive:
        if not stat.S_ISREG(os.fstat(fd).st_mode):
            raise DrillError("archive is not a regular file")
        first, last, total = b"", b"", 0
        try:
            with gzip.GzipFile(fileobj=archive) as source:
                while chunk := source.read(256 * 1024):
                    total += len(chunk)
                    if total > limit:
                        raise DrillError("archive exceeds DRILL_MAX_SQL_BYTES")
                    if len(first) < 16384:
                        first = (first + chunk)[:16384]
                    last = (last + chunk)[-16384:]
        except (gzip.BadGzipFile, EOFError, OSError, zlib.error) as exc:
            raise DrillError("invalid or incomplete gzip archive") from exc
        lines = last.splitlines()
        if HEADER not in first.splitlines() or FOOTER not in lines:
            raise DrillError("missing pg_dumpall cluster header or completion footer")
        after = lines[len(lines) - lines[::-1].index(FOOTER):]
        if any(line.strip() not in (b"", b"--") and not re.fullmatch(rb"\\unrestrict [a-zA-Z0-9]+", line) for line in after):
            raise DrillError("unexpected content after pg_dumpall completion footer")
        archive.seek(0)
        yield archive


def docker(*args, capture=False, stdin=subprocess.DEVNULL, timeout=45, check=True, step=None):
    step = step or f"docker {args[0]}"
    try:
        proc = subprocess.run(["docker", *args], stdin=stdin,
                              stdout=subprocess.PIPE if capture else subprocess.DEVNULL,
                              stderr=subprocess.DEVNULL, timeout=timeout)
    except subprocess.TimeoutExpired as exc:
        raise DrillTimeout(f"{step} timed out after {timeout:g}s") from exc
    if check and proc.returncode:
        raise DrillError(f"{step} failed (exit {proc.returncode})")
    return proc


def local_image(ref):
    if not ref or ref.startswith("-"):
        raise DrillError("invalid scratch image reference")
    image = docker("image", "inspect", "--format", "{{.Id}}", ref, capture=True,
                   step="local scratch image inspection").stdout.decode().strip()
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", image):
        raise DrillError("local image ID unavailable")
    return image


def require_local_daemon():
    endpoint = os.getenv("DOCKER_HOST", "") if not os.getenv("DOCKER_CONTEXT") else ""
    if not endpoint:
        endpoint = docker("context", "inspect", "--format", '{{(index .Endpoints "docker").Host}}',
                          capture=True, step="Docker context check").stdout.decode().strip()
    if not endpoint.startswith("unix:///"):
        raise DrillError("restore and heartbeat require a local Unix-socket Docker daemon")


def scan_diagnostics(stream, found):
    # SQLSTATE-only psql diagnostics can still include object names or row context.
    # Keep only the presence of an error, including if an archive changes psql's
    # ON_ERROR_STOP during execution. Never write the stream to the host.
    tail = b""
    pattern = re.compile(rb"(?:^|\n)(?:psql:[^\n]{0,250}:\s*)?(?:ERROR|FATAL|PANIC):", re.I)
    while chunk := stream.read(8192):
        data = tail + chunk
        if pattern.search(data):
            found.set()
        tail = data[-300:]


class Scratch:
    def __init__(self, kind, image, memory, disk, timeout):
        self.kind, self.image, self.memory, self.disk = kind, image, memory, disk
        self.timeout = timeout
        self.ready_seconds = env_int("DRILL_READY_SECONDS", 180, 15, 900)
        self.token = secrets.token_hex(16)
        self.admin = "restore_" + self.token
        self.cid = None

    def create(self):
        # Cover the declared image VOLUME. PGDATA is a child of the capped mount,
        # so the unprivileged postgres OS user can create it with mode 0700.
        mount = "/var/lib/postgresql" if self.kind == "main" else "/var/lib/postgresql/data"
        value = docker("create", "--pull=never", "--network=none", "--read-only",
                       "--user=postgres", "--cap-drop=ALL", "--security-opt=no-new-privileges",
                       "--log-driver=none", "--pids-limit=96", "--cpus=1", "--ulimit", "core=0:0",
                       f"--memory={self.memory}m", f"--memory-swap={self.memory}m",
                       "--shm-size=32m", "--label", LABEL + "=" + self.token,
                       "--name", "gak-restore-" + self.kind + "-" + self.token,
                       "--tmpfs", mount + f":rw,nosuid,nodev,noexec,mode=1777,size={self.disk}m",
                       "--tmpfs", "/var/run/postgresql:rw,nosuid,nodev,noexec,mode=1777,size=4m",
                       "--tmpfs", "/tmp:rw,nosuid,nodev,noexec,mode=1777,size=16m",
                       "-e", "PGDATA=" + mount + "/restore-pgdata", "-e", "POSTGRES_HOST_AUTH_METHOD=trust",
                       "-e", "POSTGRES_USER=" + self.admin, "-e", "POSTGRES_DB=postgres",
                       self.image, "postgres", "-c", "listen_addresses=", "-c", "max_connections=20",
                       "-c", "shared_buffers=32MB", "-c", "unix_socket_directories=/var/run/postgresql",
                       capture=True, step=f"{self.kind} scratch creation", timeout=90).stdout.decode().strip()
        if not re.fullmatch(r"[0-9a-f]{64}", value):
            raise DrillError("invalid scratch container ID")
        self.cid = value
        docker("start", self.cid, step=f"{self.kind} scratch start", timeout=90)
        ready_seconds = self.ready_seconds
        deadline = time.monotonic() + ready_seconds
        probes = 0
        while (remaining := deadline - time.monotonic()) > 0:
            # The image starts a temporary server while initdb runs. Wait for
            # the final PID 1 server before feeding any part of the archive.
            probes += 1
            try:
                ping = docker("exec", self.cid, "sh", "-ec",
                              'test "$(cat /proc/1/comm)" = postgres && exec pg_isready -q -h /var/run/postgresql -d postgres -U "$POSTGRES_USER"',
                              check=False, timeout=min(15, remaining), step=f"{self.kind} readiness probe")
                if ping.returncode == 0:
                    return
            except DrillTimeout:
                pass
            time.sleep(max(0, min(1, deadline - time.monotonic())))
        raise DrillTimeout(f"{self.kind} PostgreSQL readiness timed out after {ready_seconds}s ({probes} probes)")

    def cleanup(self):
        try:
            self.remove_owned()
        except DrillTimeout:
            # A timed-out rm may already have succeeded. Re-read ownership.
            self.remove_owned()

    def remove_owned(self):
        # When create times out it may already have created a container. Only
        # this invocation's exact label is a candidate; never delete by name.
        ids = docker("ps", "-aq", "--no-trunc", "--filter", "label=" + LABEL + "=" + self.token,
                     capture=True, step=f"{self.kind} cleanup discovery", timeout=90).stdout.decode().split()
        if len(ids) > 1 or (ids and self.cid and ids != [self.cid]):
            raise DrillError("refused cleanup of unexpected container IDs")
        for cid in ids:
            if not re.fullmatch(r"[0-9a-f]{64}", cid):
                raise DrillError("refused cleanup of invalid container ID")
            token = docker("inspect", "--format", '{{index .Config.Labels "' + LABEL + '"}}', cid,
                           capture=True, step=f"{self.kind} cleanup ownership check", timeout=90).stdout.decode().strip()
            if token != self.token:
                raise DrillError("refused cleanup of an unowned container")
            docker("rm", "-fv", cid, step=f"{self.kind} cleanup removal", timeout=90)
        self.cid = None

    def psql(self, db):
        return ("exec", "-i", self.cid, "psql", "-X", "-q", "-A", "-t", "-w", "-h", "/var/run/postgresql",
                "-U", self.admin, "-d", db, "-v", "ON_ERROR_STOP=on", "-v", "VERBOSITY=sqlstate")

    def restore(self, archive):
        with subprocess.Popen(["gzip", "-dc"], stdin=archive, stdout=subprocess.PIPE,
                              stderr=subprocess.DEVNULL) as decoder:
            errors = threading.Event()
            try:
                with subprocess.Popen(["docker", *self.psql("postgres")], stdin=decoder.stdout,
                                      stdout=subprocess.DEVNULL, stderr=subprocess.PIPE) as psql:
                    reader = threading.Thread(target=scan_diagnostics, args=(psql.stderr, errors))
                    reader.start()
                    try:
                        status = psql.wait(self.timeout)
                    except subprocess.TimeoutExpired as exc:
                        raise DrillTimeout(f"{self.kind} psql restore timed out after {self.timeout}s") from exc
                    finally:
                        if psql.poll() is None:
                            psql.kill()
                        psql.wait()
                        reader.join()
            finally:
                decoder.stdout.close()
                if decoder.poll() is None:
                    # A psql failure closes its pipe. Do not hang on malformed input.
                    try:
                        decoder.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        decoder.kill()
            gzip_status = decoder.wait()
            if status or gzip_status or errors.is_set():
                raise DrillError(f"{self.kind} restore failed (psql={status}, gzip={gzip_status}, SQL error={errors.is_set()}); raw SQL suppressed")

    def verify(self, db, extra_schemas, min_version):
        schemas = MAIN_SCHEMAS + extra_schemas if self.kind == "main" else ("public",)
        tables = MAIN_TABLES if self.kind == "main" else FSCC_TABLES
        checks = [(name, f"to_regnamespace('{name}') IS NOT NULL") for name in schemas]
        def relation(name):
            return f"EXISTS (SELECT FROM pg_catalog.pg_class WHERE oid=to_regclass('{name}') AND relkind IN ('r','p'))"
        checks.extend((table, relation(table)) for table in tables)
        if self.kind == "main":
            # Notification tables may live in public on older supported installations.
            checks.append(("notify messages", "(" + relation("public.notify_messages") + " OR " + relation("notify_svc.notify_messages") + ")"))
            checks.append(("vector extension", "EXISTS (SELECT FROM pg_catalog.pg_extension WHERE extname='vector')"))
            checks.extend(("seed " + table, "EXISTS (SELECT FROM " + table + " LIMIT 1)") for table in SEEDS)
            checks.append(("Goose migration", f"EXISTS (SELECT FROM (SELECT DISTINCT ON(version_id) version_id,is_applied FROM public.goose_db_version ORDER BY version_id,id DESC) g WHERE is_applied AND version_id>={min_version})"))
        else:
            for table, column in zip(FSCC_TABLES, ("call_id", "ext", "name")):
                checks.append((f"{table}.{column}", f"EXISTS (SELECT FROM pg_catalog.pg_attribute WHERE attrelid=to_regclass('{table}') AND attname='{column}' AND NOT attisdropped)"))
                checks.append((f"{table} primary key", f"EXISTS (SELECT FROM pg_catalog.pg_constraint WHERE conrelid=to_regclass('{table}') AND contype='p' AND convalidated)"))
        # Results contain only booleans and fixed check labels. Never display rows,
        # raw psql diagnostics, SCRAM hashes, or data-dependent SQL statements.
        query = "SELECT " + ",".join(expr for _, expr in checks)
        result = docker(*self.psql(db), "-c", query, capture=True, check=False,
                        step=f"{self.kind} key object verification", timeout=90)
        if result.returncode:
            raise DrillError(f"{self.kind} key-object or seed query failed (database, table or column missing)")
        values = result.stdout.strip().split(b"|")
        if len(values) != len(checks):
            raise DrillError(f"{self.kind} validation returned an unexpected result")
        failed = [label for (label, _), value in zip(checks, values) if value != b"t"]
        if failed:
            raise DrillError(f"{self.kind} missing validation requirements: " + ", ".join(failed))
        return len(checks)


def drill(args):
    if os.getenv("DRILL_CTR"):
        raise DrillError("DRILL_CTR is unsupported; only generated scratch containers can be used")
    if os.getenv("SKIP_JOBBEAT", "0") not in ("0", "1"):
        raise DrillError("SKIP_JOBBEAT must be 0 or 1")
    require = os.getenv("DRILL_REQUIRE_FSCC", "0")
    if require not in ("0", "1"):
        raise DrillError("DRILL_REQUIRE_FSCC must be 0 or 1")
    memory = env_int("DRILL_MEMORY_MB", 1024, 128, 16384)
    disk = env_int("DRILL_DATA_MB", 512, 64, 8192)
    if disk >= memory:
        raise DrillError("DRILL_DATA_MB must leave room within DRILL_MEMORY_MB for PostgreSQL")
    limit = env_int("DRILL_MAX_SQL_BYTES", 1024**3, 4096, 32 * 1024**3)
    timeout = env_int("DRILL_TIMEOUT_SECONDS", 600, 15, 7200)
    min_version = env_int("DRILL_MIN_MIGRATION", 1, 1, 1000000)
    extras = tuple(identifier(x.strip()) for x in os.getenv("DRILL_EXTRA_SCHEMAS", "").split(",") if x.strip())
    dbs = {"main": identifier(os.getenv("DRILL_DB", "go_admin_kit")),
           "fscc": identifier(os.getenv("DRILL_FSCC_DB", "fs_cc"))}
    refs = {"main": os.getenv("DRILL_IMAGE", MAIN_IMAGE), "fscc": os.getenv("DRILL_FSCC_IMAGE", FSCC_IMAGE)}
    stamp, files = archives(args.backup_dir, args.stamp, require == "1")
    print(f"[restore-drill] generation={stamp} archives={','.join(k for k, _ in files)}", flush=True)
    with contextlib.ExitStack() as stack:
        # Preflight the complete generation before creating any resources.
        checked = [(kind, stack.enter_context(verified_archive(path, limit))) for kind, path in files]
        require_local_daemon()
        for kind, archive in checked:
            scratch = Scratch(kind, local_image(refs[kind]), memory, disk, timeout)
            print(f"[restore-drill] {kind} scratch label {LABEL}={scratch.token}", flush=True)
            try:
                scratch.create()
                scratch.restore(archive)
                checks = scratch.verify(dbs[kind], extras, min_version)
            finally:
                original_error = sys.exc_info()[0] is not None
                try:
                    scratch.cleanup()
                except DrillError as exc:
                    if not original_error:
                        raise
                    print(f"[restore-drill] cleanup also failed: {exc}", file=sys.stderr)
            print(f"[restore-drill] {kind} restored, checks={checks}, scratch removed", flush=True)


def report(ok):
    helper = Path(__file__).resolve().with_name("jobbeat.sh")
    if os.getenv("SKIP_JOBBEAT", "0") != "0" or not helper.is_file():
        return
    try:
        require_local_daemon()
        subprocess.run(["bash", "-c", 'source "$1" && report_beat ops.restore_drill '
                        '"备份恢复演练（校验归档、恢复、核对关键对象）" 604800 "$2" "$3"',
                        "restore-drill", str(helper), "ok" if ok else "error", "" if ok else "隔离恢复演练失败"],
                       check=True, timeout=15, stdin=subprocess.DEVNULL,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    except (DrillError, OSError, subprocess.SubprocessError):
        print("[restore-drill] heartbeat reporting failed", file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--backup-dir", type=Path, default=Path(os.getenv("BACKUP_DIR", "/var/backups/pgsql")))
    parser.add_argument("--stamp", default=os.getenv("BACKUP_STAMP"), help="select YYYYMMDD-HHMM or <tag>-YYYYMMDD-HHMM; defaults to latest scheduled main")
    args = parser.parse_args()
    def interrupt(signum, _frame):
        raise DrillError(f"interrupted by signal {signum}")
    for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
        signal.signal(sig, interrupt)
    try:
        drill(args)
    except DrillError as exc:
        print(f"[restore-drill] FAILED: {exc}", file=sys.stderr)
    except subprocess.TimeoutExpired:
        print("[restore-drill] FAILED: operation timed out", file=sys.stderr)
    except (OSError, ValueError) as exc:
        print(f"[restore-drill] FAILED: local file or process error ({type(exc).__name__})", file=sys.stderr)
    else:
        report(True)
        print("[restore-drill] verified")
        return 0
    report(False)
    return 1


if __name__ == "__main__":
    sys.exit(main())
