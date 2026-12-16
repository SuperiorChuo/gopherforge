import datetime as dt
import importlib.util
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import unittest

TOOLS = Path(__file__).resolve().parents[1] / "ops/pitr"
spec = importlib.util.spec_from_file_location("pitr_retention", TOOLS / "retention.py")
retention = importlib.util.module_from_spec(spec)
spec.loader.exec_module(retention)
UTC = dt.timezone.utc
MIB = 1024 * 1024


def write(path, contents):
    path.write_text(contents)
    path.chmod(0o600)


class Archive(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.repo = self.root / "repo"
        self.repo.mkdir(mode=0o700)
        (self.repo / "wal").mkdir(mode=0o700)
        (self.repo / "bases").mkdir(mode=0o700)
        write(self.repo / "cluster", "SYSTEM_ID=123\nMAJOR=18\nSLOT=gak_pitr\nTIMELINE=00000001\nSEGMENT_BYTES=1048576\n")
        self.now = dt.datetime.now(UTC)
        self.env = {**os.environ, "PITR_REPO": str(self.repo)}
        self.env.pop("PGPASSWORD", None)

    def base(self, age, start):
        t = self.now - dt.timedelta(days=age)
        name = f"base-{t:%Y%m%dT%H%M%SZ}-abcdef"
        path = self.repo / "bases" / name
        path.mkdir(mode=0o700)
        write(path / "meta", f"BASE={name}\nSYSTEM_ID=123\nTIMELINE=1\nSTART_SEG={self.seg(start)}\nEND_SEG={self.seg(start)}\nCOMPLETED_UTC={t:%Y-%m-%dT%H:%M:%S.%fZ}\n")
        for member in ("base.tar", "pg_wal.tar", "backup_manifest"):
            write(path / member, member)
        return name

    @staticmethod
    def seg(n):
        return f"0000000100000000{n:08X}"

    def wal(self, n):
        path = self.repo / "wal" / self.seg(n)
        path.touch(mode=0o600)
        with path.open("r+b") as f:
            f.truncate(MIB)
        return path

    def export(self, name):
        return subprocess.run([TOOLS / "pitr.sh", "export", name], env=self.env, capture_output=True)

    def test_export_excludes_partial_and_other_timeline_and_rejects_gap(self):
        name = self.base(1, 3)
        self.wal(3)
        self.wal(5)
        result = self.export(name)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(b"archive gap", result.stderr)
        self.wal(4)
        write(self.repo / "wal" / (self.seg(6) + ".partial"), "in progress")
        write(self.repo / "wal" / "000000020000000000000001", "other timeline")
        result = self.export(name)
        self.assertEqual(result.returncode, 0, result.stderr)
        with tarfile.open(fileobj=io.BytesIO(result.stdout)) as archive:
            paths = archive.getnames()
        self.assertEqual(len([p for p in paths if p.startswith("wal/")]), 3)
        self.assertFalse(any("partial" in p or "0000000200" in p for p in paths))
        self.wal(4).write_bytes(b"truncated")
        self.assertNotEqual(self.export(name).returncode, 0)

    def test_retention_keeps_anchor_two_bases_and_open_segment(self):
        first, anchor, newest = (self.base(40, 2), self.base(15, 4), self.base(2, 6))
        for i in range(2, 8):
            self.wal(i)
        partial = self.repo / "wal" / (self.seg(1) + ".partial")
        write(partial, "preserve")
        plan = retention.plan(self.repo, 14, self.now)
        self.assertEqual(plan["anchor"], anchor)
        self.assertEqual(plan["remove_bases"], [first])
        self.assertEqual(plan["remove_wal"], [self.seg(2), self.seg(3)])
        self.assertTrue((self.repo / "bases" / newest).exists())
        receipt = self.root / "receipt"
        write(receipt, json.dumps({"system_id": "123", "anchor": newest, "archive_reference": "offsite/123", "restored_read_only": True, "ciphertext_sha256": "a" * 64}))
        cmd = [TOOLS / "retention.py", self.repo, "--days", "14", "--apply", receipt]
        result = subprocess.run(cmd, env=self.env, capture_output=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue((self.repo / "bases" / first).exists())
        contents = json.loads(receipt.read_text())
        contents["anchor"] = anchor
        write(receipt, json.dumps(contents))
        result = subprocess.run(cmd, env=self.env, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse((self.repo / "bases" / first).exists())
        self.assertTrue((self.repo / "bases" / anchor).exists())
        self.assertTrue(partial.exists())

    def test_fetch_rejects_traversal_partial_and_links(self):
        real = self.wal(4)
        alias = self.repo / "wal" / self.seg(5)
        alias.symlink_to(real)
        out = self.root / "out"
        for name in ("../cluster", self.seg(6) + ".partial", alias.name):
            result = subprocess.run([TOOLS / "wal-fetch.sh", real.parent, name, out], capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(out.exists())
        history = real.parent / "00000002.history"
        write(history, "history")
        subprocess.run([TOOLS / "wal-fetch.sh", real.parent, history.name, out], check=True)
        self.assertEqual(out.read_text(), "history")

    def test_real_age_stream_and_failed_transfer_do_not_publish_partial(self):
        age = os.getenv("AGE_BIN") or shutil.which("age")
        keygen = os.getenv("AGE_KEYGEN_BIN") or shutil.which("age-keygen")
        if not age or not keygen:
            self.skipTest("requires age and age-keygen")
        name = self.base(1, 2)
        self.wal(2)
        payload = self.root / "payload.tar"
        payload.write_bytes(self.export(name).stdout)
        identity = self.root / "identity"
        subprocess.run([keygen, "-o", identity], check=True, capture_output=True)
        identity.chmod(0o600)
        dest = self.root / "cipher"
        dest.mkdir(mode=0o700)
        # A local byte source stands in for the pinned SSH transport; age itself is real.
        ssh = self.root / "ssh"
        ssh.write_text('#!/bin/sh\ncat "$LOCAL_TAR"\nexit "${SSH_EXIT:-0}"\n')
        ssh.chmod(0o700)
        env = {**self.env, "PATH": str(self.root) + ":" + os.environ["PATH"], "LOCAL_TAR": str(payload),
               "AGE_BIN": str(age), "AGE_KEYGEN_BIN": str(keygen)}
        cmd = [TOOLS / "age-pull.sh", "fixture", "/opt/export", name, identity, dest]
        failure = subprocess.run(cmd, env={**env, "SSH_EXIT": "1"}, capture_output=True)
        self.assertNotEqual(failure.returncode, 0)
        self.assertEqual(list(dest.iterdir()), [])
        success = subprocess.run(cmd, env=env, capture_output=True)
        self.assertEqual(success.returncode, 0, success.stderr)
        result = list(dest.iterdir())
        self.assertEqual(len(result), 1)
        restored = subprocess.check_output([age, "-d", "-i", identity, result[0]])
        self.assertEqual(restored, payload.read_bytes())


if __name__ == "__main__":
    unittest.main()
