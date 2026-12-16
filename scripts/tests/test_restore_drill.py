"""Offline CLI tests. Only the fake docker executable in a private PATH is invoked."""

import gzip
import importlib.util
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import tempfile
import time
import unittest
from unittest import mock

OPS = Path(__file__).resolve().parents[1] / "ops"
spec = importlib.util.spec_from_file_location(
    "restore_verify", OPS / "restore-verify.py"
)
verify = importlib.util.module_from_spec(spec)
spec.loader.exec_module(verify)

STAMP = "20261212-2226"
DUMP = (
    b"--\n-- PostgreSQL database cluster dump\n--\n\\restrict TestKey123\nSELECT 1;\n"
    b"--\n-- PostgreSQL database cluster dump complete\n--\n\n\\unrestrict TestKey123\n"
)

MOCK = r"""#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
state_file = Path(os.environ["STATE"])
state = json.loads(state_file.read_text())
a = sys.argv[1:]
state["calls"].append(a)
def save():
    state_file.write_text(json.dumps(state))
def end(code=0, value=""):
    save()
    if value: print(value)
    sys.exit(code)
problem = os.getenv("FAULT", "")
if a[0] == "context":
    end(value="tcp://remote:2375" if problem=="remote" else "unix:///var/run/docker.sock")
if a[0] == "image":
    end(value="sha256:"+"e"*64)
if a[0] == "create":
    cid = ("%064x" % (state["created"]+1))
    state["created"] += 1
    state["containers"][cid] = a[a.index("--label")+1]
    if problem == "partial-create": end(1)
    end(value=cid)
if a[0] == "ps":
    end(value="\n".join(i for i,label in state["containers"].items() if a[-1]=="label="+label))
if a[0] == "inspect":
    label = state["containers"][a[-1]].split("=")[1]
    end(value="wrong-label" if problem == "ownership" else label)
if a[0] == "rm":
    if a[-1] not in state["containers"]: end(12)
    del state["containers"][a[-1]]
    end()
if a[0] == "start" or (a[0]=="exec" and "sh" in a): end()
if a[0]=="exec" and "psql" in a:
    if "-c" not in a:
        data=sys.stdin.buffer.read()
        if b"database cluster dump complete" not in data: end(5)
        if problem=="restore-error" or (problem=="fscc-error" and state["created"]==2):
            print("ERROR: PRIVATE_TEST_DATA", file=sys.stderr)
            end(3)
        if problem=="masked-error":
            print("psql:<stdin>:37: ERROR:  XX001 PRIVATE_TEST_DATA",file=sys.stderr)
            end(0)
        if problem=="wait-restore":
            Path(os.environ["READY"]).touch()
            import time
            time.sleep(45)
        end()
    n=int(os.environ["CHECKS"]) if a[a.index("-d")+1]=="go_admin_kit" else 10
    result=["t"]*n
    if problem=="missing-object": result[0]="f"
    if problem=="query-error": end(1)
    end(value="|".join(result))
end(77)
"""


class RestoreTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.archive = self.root / "archives"
        self.archive.mkdir()
        self.state = self.root / "docker.json"
        self.state.write_text(json.dumps(dict(calls=[], containers={}, created=0)))
        binary = self.root / "docker"
        binary.write_text(MOCK)
        binary.chmod(0o700)
        # Test the same deployable pair from a temporary operations directory.
        self.ops = self.root / "ops"
        self.ops.mkdir()
        for name in ("restore-drill.sh", "restore-verify.py"):
            shutil.copy(OPS / name, self.ops / name)
        (self.ops / "jobbeat.sh").write_text(
            'report_beat() { printf "%s" "$4" > "$BEAT"; }\n'
        )
        self.beat = self.root / "beat"
        self.env = {
            "PATH": str(self.root) + ":" + os.environ["PATH"],
            "SKIP_JOBBEAT": "1",
            "STATE": str(self.state),
            "BEAT": str(self.beat),
            "BACKUP_DIR": str(self.archive),
            "CHECKS": str(
                len(verify.MAIN_SCHEMAS)
                + len(verify.MAIN_TABLES)
                + len(verify.SEEDS)
                + 3
            ),
        }
        self.put("main")
        self.put("fscc")

    def put(self, kind, stamp=STAMP, data=DUMP):
        path = self.archive / f"{kind}-{stamp}.sql.gz"
        path.write_bytes(gzip.compress(data))
        return path

    def run_drill(self, **env):
        return subprocess.run(
            ["bash", str(self.ops / "restore-drill.sh")],
            env={**self.env, **env},
            capture_output=True,
            text=True,
            timeout=15,
        )

    def info(self):
        return json.loads(self.state.read_text())

    def test_pair_and_isolation(self):
        result = self.run_drill(DRILL_REQUIRE_FSCC="1")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("fscc restored", result.stdout)
        self.assertFalse(self.beat.exists())
        state = self.info()
        self.assertEqual(state["containers"], {})
        creates = [a for a in state["calls"] if a[0] == "create"]
        self.assertEqual(len(creates), 2)
        self.assertNotEqual(
            creates[0][creates[0].index("--name") + 1],
            creates[1][creates[1].index("--name") + 1],
        )
        for a in creates:
            for flag in (
                "--pull=never",
                "--network=none",
                "--read-only",
                "--user=postgres",
                "--cap-drop=ALL",
                "--security-opt=no-new-privileges",
                "--log-driver=none",
                "--cpus=1",
                "--memory=1024m",
                "--memory-swap=1024m",
                "--pids-limit=96",
            ):
                self.assertIn(flag, a)
            self.assertFalse(
                set(a)
                & {
                    "--privileged",
                    "-p",
                    "-P",
                    "--volume",
                    "-v",
                    "--mount",
                    "--volumes-from",
                }
            )
        restores = [a for a in state["calls"] if "psql" in a and "-c" not in a]
        self.assertEqual(len(restores), 2)
        self.assertTrue(
            all(
                "ON_ERROR_STOP=on" in a
                and "-X" in a
                and a[a.index("-U") + 1].startswith("restore_")
                for a in restores
            )
        )
        self.assertTrue(all(len(a[-1]) == 64 for a in state["calls"] if a[0] == "rm"))

    def test_strict_failure_and_redaction(self):
        for fault, expected in [
            ("restore-error", 1),
            ("masked-error", 1),
            ("fscc-error", 2),
            ("missing-object", 1),
            ("query-error", 1),
        ]:
            with self.subTest(fault=fault):
                self.state.write_text(
                    json.dumps(dict(calls=[], containers={}, created=0))
                )
                result = self.run_drill(FAULT=fault, SKIP_JOBBEAT="0")
                self.assertNotEqual(result.returncode, 0)
                self.assertNotIn("PRIVATE_TEST_DATA", result.stdout + result.stderr)
                self.assertEqual(self.info()["created"], expected)
                self.assertEqual(self.info()["containers"], {})
                self.assertEqual(self.beat.read_text(), "error")

    def test_generation_completeness(self):
        self.put("main", "20261213-0100")
        result = self.run_drill()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("FSCC", result.stderr)
        self.assertEqual(self.info()["calls"], [])
        result = self.run_drill(BACKUP_STAMP=STAMP, SKIP_JOBBEAT="0")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.beat.read_text(), "ok")

    def test_main_only(self):
        (self.archive / f"fscc-{STAMP}.sql.gz").unlink()
        self.assertNotEqual(self.run_drill(DRILL_REQUIRE_FSCC="1").returncode, 0)
        self.assertEqual(self.run_drill().returncode, 0)
        self.assertEqual(self.info()["created"], 1)

    def test_preflight_pair_before_any_restore(self):
        fscc = self.archive / f"fscc-{STAMP}.sql.gz"
        for data in [
            gzip.compress(b""),
            gzip.compress(DUMP[:-60]),
            gzip.compress(DUMP + b"SELECT 2;\n"),
            gzip.compress(DUMP)[:-5],
            gzip.compress(DUMP + b"." * 4200),
        ]:
            with self.subTest(size=len(data)):
                fscc.write_bytes(data)
                self.assertNotEqual(
                    self.run_drill(DRILL_MAX_SQL_BYTES="4096").returncode, 0
                )
                self.assertEqual(self.info()["calls"], [])
        fscc.unlink()
        fscc.symlink_to(self.archive / f"main-{STAMP}.sql.gz")
        self.assertNotEqual(self.run_drill().returncode, 0)
        self.assertEqual(self.info()["calls"], [])

    def test_container_identity_cleanup(self):
        self.assertNotEqual(
            self.run_drill(DRILL_CTR="go-admin-kit-postgres").returncode, 0
        )
        self.assertEqual(self.info()["calls"], [])
        self.assertNotEqual(self.run_drill(FAULT="partial-create").returncode, 0)
        self.assertEqual(self.info()["containers"], {})
        self.assertNotEqual(self.run_drill(FAULT="ownership").returncode, 0)
        self.assertEqual(len(self.info()["containers"]), 1)
        self.assertEqual(sum(a[0] == "rm" for a in self.info()["calls"]), 1)

    def test_remote_daemon_refused_before_create_and_heartbeat(self):
        result = self.run_drill(FAULT="remote", SKIP_JOBBEAT="0")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.info()["created"], 0)
        self.assertFalse(self.beat.exists())
        result = self.run_drill(DOCKER_HOST="ssh://remote", SKIP_JOBBEAT="0")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(self.beat.exists())

    def test_decoder_error_after_complete_sql(self):
        real_gzip = shutil.which("gzip")
        gzip_cli = self.root / "gzip"
        gzip_cli.write_text('#!/bin/sh\n"$REAL_GZIP" "$@"\nexit 7\n')
        gzip_cli.chmod(0o700)
        result = self.run_drill(REAL_GZIP=real_gzip)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.info()["containers"], {})
        self.assertNotIn("verified", result.stdout)

    def test_sigterm_removes_only_owned_scratch(self):
        ready = self.root / "restore-started"
        env = {**self.env, "READY": str(ready), "FAULT": "wait-restore"}
        with subprocess.Popen(
            ["bash", str(self.ops / "restore-drill.sh")],
            env=env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        ) as running:
            try:
                deadline = time.monotonic() + 8
                while not ready.exists() and time.monotonic() < deadline:
                    time.sleep(0.05)
                self.assertTrue(ready.exists())
                running.send_signal(signal.SIGTERM)
                self.assertNotEqual(running.wait(timeout=8), 0)
            finally:
                if running.poll() is None:
                    running.kill()
        self.assertEqual(self.info()["containers"], {})

    def test_slow_readiness_probe_retries_within_deadline(self):
        scratch = verify.Scratch("main", "scratch-image", 1024, 512, 600)
        success = subprocess.CompletedProcess([], 0, stdout=b"")
        created = subprocess.CompletedProcess([], 0, stdout=b"1" * 64)
        slow = verify.DrillTimeout("main readiness probe timed out after 15s")
        with (
            mock.patch.object(
                verify, "docker", side_effect=[created, success, slow, success]
            ) as cmd,
            mock.patch.object(verify.time, "sleep"),
        ):
            scratch.create()
        self.assertEqual(cmd.call_count, 4)
        self.assertEqual(
            [x.kwargs["timeout"] for x in cmd.call_args_list[-2:]], [15, 15]
        )
        with (
            mock.patch.object(verify, "docker", side_effect=[created, success, slow]),
            mock.patch.object(verify.time, "monotonic", side_effect=[0, 0, 180, 180]),
            mock.patch.object(verify.time, "sleep"),
        ):
            with self.assertRaisesRegex(
                verify.DrillTimeout, "main PostgreSQL readiness timed out after 180s"
            ):
                scratch.create()

    def test_cleanup_rechecks_ownership_after_uncertain_removal(self):
        scratch = verify.Scratch("fscc", "scratch-image", 1024, 512, 600)
        scratch.cid = "a" * 64
        output = lambda text: subprocess.CompletedProcess([], 0, stdout=text.encode())
        outcomes = [
            output(scratch.cid),
            output(scratch.token),
            verify.DrillTimeout("removal"),
            output(""),
        ]
        with mock.patch.object(verify, "docker", side_effect=outcomes) as cmd:
            scratch.cleanup()
        self.assertEqual(
            [c.args[0] for c in cmd.call_args_list], ["ps", "inspect", "rm", "ps"]
        )
        self.assertIsNone(scratch.cid)


if __name__ == "__main__":
    unittest.main()
