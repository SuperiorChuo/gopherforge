"""Offline asset/archive checks. Subprocess tests use only private command doubles."""

import hashlib
import importlib.util
import io
import json
import os
import subprocess
import sys
import tarfile
import tempfile
import unittest
import zlib
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

HERE = Path(__file__).resolve().parents[1] / "ops" / "assets"


def load(name):
    spec = importlib.util.spec_from_file_location(name, HERE / (name + ".py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


assets, pull = load("assets"), load("pull")
FILES = {
    "core/folder/document": b"sample upload",
    "im/pic": bytes(range(255)),
    "nats/expected.json": b'{"stream":[0,0,0,[]]}',
    "minio/fixture": b"sample object",
}


def digest(data):
    return hashlib.sha256(data).hexdigest()


def entry(name, data):
    info = tarfile.TarInfo(name)
    info.size = len(data)
    return info, data


def make_archive(files=FILES, extra=(), manifest=None):
    table = {k: [len(v), digest(v)] for k, v in files.items()}
    summary = json.dumps(
        {"version": 1, "files": table} if manifest is None else manifest
    ).encode()
    out = io.BytesIO()
    with tarfile.open(fileobj=out, mode="w:gz") as tar:
        for item, data in [
            entry("manifest.json", summary),
            *(entry(k, v) for k, v in files.items()),
            *extra,
        ]:
            tar.addfile(item, io.BytesIO(data))
    return out.getvalue()


def bad_streams(blob):
    return {
        "missing trailer": blob[:-8],
        "bad CRC": blob[:-8] + bytes([blob[-8] ^ 1]) + blob[-7:],
        "trailing junk": blob + b"not a gzip member",
    }


class ArchiveTests(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        self.docker = mock.patch.object(
            assets, "docker", side_effect=AssertionError("real Docker forbidden")
        ).start()
        self.addCleanup(mock.patch.stopall)

    def target(self):
        return Path(tempfile.mkdtemp(dir=self.root))

    def test_pack_unpack_roundtrip(self):
        src = self.target()
        for name, content in FILES.items():
            path = src / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(content)
        archive = io.BytesIO()
        assets.pack(src, archive)
        dst = self.target()
        assets.unpack(dst, io.BytesIO(archive.getvalue()))
        self.assertEqual(
            {
                f.relative_to(dst).as_posix(): f.read_bytes()
                for f in dst.rglob("*")
                if f.is_file()
            },
            FILES,
        )
        first = self.target()
        assets.unpack(first, io.BytesIO(make_archive({})))
        self.assertTrue((first / "core").is_dir() and (first / "im").is_dir())

    def test_tar_end_at_record_boundary(self):
        destination = self.target()
        assets.unpack(destination, io.BytesIO(make_archive({"core/test": b"x" * 8192})))
        self.assertEqual((destination / "core/test").read_bytes(), b"x" * 8192)

    def test_each_upload_replica_requires_the_same_volume(self):
        root = self.target().resolve() / "_data"
        root.mkdir()
        other = self.target().resolve() / "_data"
        other.mkdir()
        correct = {"Destination": "/app/uploads", "Type": "volume", "Source": str(root)}
        self.docker.side_effect = None
        self.docker.return_value = "replica1 replica2"
        for label, second in [
            ("valid", [correct]),
            ("missing", []),
            ("bind", [{**correct, "Type": "bind"}]),
            ("wrong-volume", [{**correct, "Source": str(other)}]),
        ]:
            with (
                self.subTest(label=label),
                mock.patch.dict(assets.UPLOADS, {"core-service": "core"}, clear=True),
                mock.patch.object(
                    assets,
                    "inspect",
                    side_effect=[
                        {"Config": {"Env": []}, "Mounts": [correct]},
                        {"Config": {"Env": []}, "Mounts": second},
                    ],
                ),
            ):
                if label == "valid":
                    self.assertEqual(assets.upload_paths(), {"core": root})
                else:
                    with self.assertRaises(ValueError):
                        assets.upload_paths()

    def test_input_links_are_not_followed(self):
        source = self.target()
        other = self.root / "outside"
        other.write_bytes(b"outside")
        link = source / "local"
        link.symlink_to(other)
        with self.assertRaises(ValueError):
            assets.index(source)
        link.unlink()
        os.link(other, link)
        with self.assertRaises(ValueError):
            assets.index(source)

    def test_tar_members_must_be_unique_regular_and_contained(self):
        symlink = tarfile.TarInfo("core/link")
        symlink.type = tarfile.SYMTYPE
        symlink.linkname = "../outside"
        hardlink = tarfile.TarInfo("im/link")
        hardlink.type = tarfile.LNKTYPE
        hardlink.linkname = "core/folder/document"
        outside = self.root / "outside"
        for item in [
            entry("../outside", b"x"),
            entry("core/../../outside", b"x"),
            entry("/absolute", b"x"),
            entry("unsupported/file", b"x"),
            (symlink, b""),
            (hardlink, b""),
            entry("core/folder/document", b"replacement"),
            entry("manifest.json", b"{}"),
        ]:
            with (
                self.subTest(name=item[0].name),
                self.assertRaises((ValueError, OSError, tarfile.TarError)),
            ):
                assets.unpack(self.target(), io.BytesIO(make_archive(extra=[item])))
        self.assertFalse(outside.exists())

    def test_member_hash_size_and_manifest_inventory(self):
        expected = {k: [len(v), digest(v)] for k, v in FILES.items()}
        for broken in [
            {**expected, "im/pic": [255, "0" * 64]},
            {**expected, "im/pic": [1, digest(FILES["im/pic"])]},
            {k: v for k, v in expected.items() if k != "im/pic"},
            {**expected, "core/absent": [0, digest(b"")]},
        ]:
            with self.subTest(files=tuple(broken)), self.assertRaises(ValueError):
                assets.unpack(
                    self.target(),
                    io.BytesIO(make_archive(manifest={"version": 1, "files": broken})),
                )

    def test_tar_gzip_must_be_complete(self):
        for name, bad in bad_streams(make_archive()).items():
            with (
                self.subTest(name=name),
                self.assertRaises(
                    (ValueError, OSError, EOFError, tarfile.TarError, zlib.error)
                ),
            ):
                assets.unpack(self.target(), io.BytesIO(bad))

    def test_remote_drill_only_after_validation(self):
        root = self.root
        for valid in (True, False):
            with self.subTest(valid=valid):
                payload = (
                    make_archive()
                    if valid
                    else make_archive(manifest={"version": 1, "files": {}})
                )
                with (
                    mock.patch.object(assets, "HERE", root),
                    mock.patch.object(assets, "Job") as job,
                    mock.patch.object(assets.os, "getuid", return_value=0),
                    mock.patch.object(assets.os, "umask"),
                    mock.patch.object(
                        assets.shutil,
                        "disk_usage",
                        return_value=SimpleNamespace(free=assets.LIMIT * 5),
                    ),
                    mock.patch.dict(os.environ, {}, clear=True),
                    mock.patch.object(sys, "argv", ["assets.py", "drill"]),
                    mock.patch.object(
                        sys, "stdin", SimpleNamespace(buffer=io.BytesIO(payload))
                    ),
                ):
                    job.return_value.drill.side_effect = lambda p: self.assertEqual(
                        (p / "im/pic").read_bytes(), FILES["im/pic"]
                    )
                    if valid:
                        assets.main()
                        job.return_value.drill.assert_called_once()
                    else:
                        with self.assertRaises(ValueError):
                            assets.main()
                        job.return_value.drill.assert_not_called()
                    job.return_value.cleanup.assert_called_once()

    def test_stream_inventory_closed_and_complete(self):
        stream = {
            "name": "S",
            "config": {"storage": "file"},
            "state": {
                "consumer_count": 2,
                "messages": 3,
                "first_seq": 8,
                "last_seq": 10,
            },
            "consumer_detail": [{"name": "B"}, {"name": "A"}],
        }

        def js(streams, total=1, account="$G"):
            self.docker.side_effect = None
            self.docker.return_value = json.dumps(
                {
                    "account_details": [{"name": account, "stream_detail": streams}],
                    "streams": total,
                }
            )
            return assets.js_state("synthetic")

        self.assertEqual(js([stream]), {"S": [3, 8, 10, ["A", "B"]]})
        for rows, n, account in [
            ([stream], 2, "$G"),
            ([stream], 1, "other"),
            ([stream, stream], 2, "$G"),
            ([{**stream, "consumer_detail": [{"name": "A"}, {"name": "A"}]}], 1, "$G"),
            ([{**stream, "consumer_detail": []}], 1, "$G"),
            ([{**stream, "config": {"storage": "memory"}}], 1, "$G"),
        ]:
            with (
                self.subTest(count=n, account=account),
                self.assertRaises((ValueError, KeyError)),
            ):
                js(rows, n, account)

    def test_export_requires_stable_streams_and_all_backup_files(self):
        state = {"S": [3, 4, 6, ["A", "B"]]}
        job = object.__new__(assets.Job)
        job.minio = {
            "Id": "source-minio",
            "Config": {
                "Env": ["MINIO_ROOT_USER=fixture", "MINIO_ROOT_PASSWORD=fixture"]
            },
            "NetworkSettings": {
                "Ports": {"9000/tcp": [{"HostIp": "127.0.0.1", "HostPort": "9000"}]}
            },
        }
        job.nats = {"Id": "source-nats"}
        for failure in (
            "ok",
            "missing-stream",
            "empty-metadata",
            "missing-data",
            "changed-stream",
        ):
            with self.subTest(failure=failure):
                root = self.target()

                def save_stream(_, folder, operation):
                    self.assertEqual(operation, "backup")
                    d = folder / "js"
                    d.mkdir()
                    if failure == "missing-stream":
                        return
                    stream = d / "S"
                    stream.mkdir()
                    (stream / "backup.json").write_bytes(
                        b"" if failure == "empty-metadata" else b"fixture"
                    )
                    if failure != "missing-data":
                        (stream / "stream.tar.s2").write_bytes(b"fixture")

                updated = (
                    state
                    if failure != "changed-stream"
                    else {"S": [4, 4, 7, ["A", "B"]]}
                )
                with (
                    mock.patch.object(assets, "upload_snapshot"),
                    mock.patch.object(assets, "inspect", return_value=job.minio),
                    mock.patch.object(assets, "run", return_value="synthetic"),
                    mock.patch.object(assets, "js_state", side_effect=[state, updated]),
                    mock.patch.object(job, "cli", side_effect=save_stream),
                ):
                    manifest = root / "nats" / "expected.json"
                    if failure == "ok":
                        job.export(root)
                        self.assertEqual(json.loads(manifest.read_bytes()), state)
                    else:
                        with self.assertRaises((ValueError, OSError)):
                            job.export(root)
                        self.assertFalse(manifest.exists())

    def test_only_normalize_first_sequence_of_never_written_stream(self):
        compare = assets.equivalent_streams
        self.assertTrue(compare({"s": [0, 0, 0, []]}, {"s": [0, 1, 0, []]}))
        self.assertFalse(compare({}, {}))
        for count, last in ((1, 1), (0, 3), (2, 4)):
            self.assertFalse(
                compare({"s": [count, 0, last, []]}, {"s": [count, 1, last, []]})
            )
        for observed in ([0, 2, 0, []], [1, 1, 1, []], [0, 1, 0, ["lost"]]):
            self.assertFalse(compare({"s": [0, 0, 0, []]}, {"s": observed}))

    def test_missing_stream_status_is_not_an_empty_server(self):
        self.docker.side_effect = None
        self.docker.return_value = "{}"
        with self.assertRaises((KeyError, ValueError)):
            assets.js_state("synthetic")


AGE = r"""#!/usr/bin/env python3
import os, sys
from pathlib import Path
a=sys.argv[1:]
fault=os.environ.get("ASSET_TEST_FAULT")
if "-d" in a:
    i=a.index("-i"); rest=a[i+2:]
    ciphertext=(Path(rest[0]).read_bytes() if rest and rest[0]!="-" else sys.stdin.buffer.read())
    if not ciphertext.startswith(b"TESTCIPHER"): sys.exit(5)
    sys.stdout.buffer.write(ciphertext[10:])
    sys.exit(3 if fault=="decrypt" else 0)
else:
    sys.stdout.buffer.write(b"TESTCIPHER"+sys.stdin.buffer.read())
    sys.exit(4 if fault=="encrypt" else 0)
"""


class ReceiverTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.dest = self.root / "archives"
        self.dest.mkdir(mode=0o700)
        self.key = self.root / "test-key"
        self.key.write_bytes(b"fixture identity")
        self.key.chmod(0o600)
        self.data = self.root / "fixture"
        self.data.write_bytes(make_archive())
        for name, script in [
            ("age", AGE),
            ("age-keygen", "#!/bin/sh\nprintf 'fixture-recipient\\n'\n"),
        ]:
            exe = self.root / name
            exe.write_text(script)
            exe.chmod(0o700)
        mock.patch.object(pull, "TOOLS", self.root).start()
        mock.patch.object(pull, "KEY", self.key).start()
        mock.patch.object(
            pull.shutil, "disk_usage", return_value=SimpleNamespace(free=pull.MAX * 5)
        ).start()
        self.addCleanup(mock.patch.stopall)

    def sender(self, code=0):
        return [
            sys.executable,
            "-c",
            "import sys; from pathlib import Path; sys.stdout.buffer.write(Path(sys.argv[1]).read_bytes()); sys.exit(int(sys.argv[2]))",
            str(self.data),
            str(code),
        ]

    def test_encrypt_ssh_authentication_failure_never_publish(self):
        for fault, code in [("encrypt", 0), ("", 1), ("decrypt", 0)]:
            with (
                self.subTest(fault=fault, code=code),
                mock.patch.dict(os.environ, {"ASSET_TEST_FAULT": fault}),
            ):
                with self.assertRaises(
                    (ValueError, subprocess.CalledProcessError, BrokenPipeError)
                ):
                    pull.receive(self.sender(code), self.dest)
                self.assertEqual(list(self.dest.iterdir()), [])

    def test_success_verifies_then_forwards_and_digest_failure_never_starts_remote(
        self,
    ):
        pull.receive(self.sender(), self.dest)
        (archive,) = self.dest.iterdir()
        self.assertEqual(
            pull.NAME.fullmatch(archive.name).group(2), digest(self.data.read_bytes())
        )
        self.assertEqual(archive.stat().st_mode & 0o077, 0)
        self.assertTrue(archive.read_bytes().startswith(b"TESTCIPHER"))
        marker = self.root / "forwarded"
        sink = [
            sys.executable,
            "-c",
            "from pathlib import Path; import sys; Path(sys.argv[1]).write_bytes(sys.stdin.buffer.read())",
            str(marker),
        ]
        pull.drill(sink, archive)
        self.assertEqual(marker.read_bytes(), self.data.read_bytes())
        marker.unlink()
        with (
            mock.patch.dict(os.environ, {"ASSET_TEST_FAULT": "decrypt"}),
            self.assertRaises(ValueError),
        ):
            pull.drill(sink, archive)
        self.assertFalse(marker.exists())
        content = archive.read_bytes()
        archive.write_bytes(content[:-1] + bytes([content[-1] ^ 1]))
        with self.assertRaises((ValueError, OSError, EOFError, zlib.error)):
            pull.drill(sink, archive)
        self.assertFalse(marker.exists())

    def test_verified_file_is_pinned_across_path_replacement(self):
        pull.receive(self.sender(), self.dest)
        (archived,) = self.dest.iterdir()
        original = self.data.read_bytes()
        replacement = self.root / "replacement"
        replacement.write_bytes(
            b"TESTCIPHER" + make_archive({"im/new": b"unverified bytes"})
        )
        replacement.chmod(0o600)
        forwarded = self.root / "received"
        receiver = [
            sys.executable,
            "-c",
            "from pathlib import Path; import sys; Path(sys.argv[1]).write_bytes(sys.stdin.buffer.read())",
            str(forwarded),
        ]
        real_popen = subprocess.Popen
        calls = 0

        def launch(args, *a, **kw):
            nonlocal calls
            if args[0] == str(self.root / "age") and "-d" in args:
                calls += 1
                if calls == 2:
                    os.replace(replacement, archived)
            return real_popen(args, *a, **kw)

        with mock.patch.object(pull.subprocess, "Popen", side_effect=launch):
            pull.drill(receiver, archived)
        self.assertEqual(calls, 2)
        self.assertEqual(forwarded.read_bytes(), original)

    def test_receive_rejects_invalid_gzip_despite_successful_producer(self):
        for name, bad in bad_streams(make_archive()).items():
            self.data.write_bytes(bad)
            with self.subTest(name=name):
                with self.assertRaises(
                    (ValueError, OSError, EOFError, tarfile.TarError, zlib.error)
                ):
                    pull.receive(self.sender(), self.dest)
                self.assertEqual(list(self.dest.iterdir()), [])


if __name__ == "__main__":
    unittest.main()
