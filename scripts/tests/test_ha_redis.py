"""Offline checks for Redis/Sentinel node generation and isolated lab cleanup."""

import argparse
import contextlib
import hashlib
import importlib.util
import io
import json
import os
import secrets
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

SCRIPT = Path(__file__).resolve().parents[1] / "ops/ha/redis-ha.py"
spec = importlib.util.spec_from_file_location("redis_ha", SCRIPT)
ha = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ha)


class RedisNodes(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.credentials = []
        for name in ("redis", "sentinel", "discovery"):
            file = self.root / name
            file.write_text(secrets.token_hex(32))
            file.chmod(0o600)
            self.credentials.append(file)
        self.args = argparse.Namespace(
            ip="10.20.0.1",
            primary="10.20.0.1",
            name="gak-primary",
            uid=os.getuid() or 999,
            gid=os.getgid() or 1000,
            out=self.root / "node",
            password_file=self.credentials[0],
            sentinel_admin_password_file=self.credentials[1],
            sentinel_password_file=self.credentials[2],
        )

    def test_distinct_hosts_and_discovery_account(self):
        data, admin, app = [p.read_text() for p in self.credentials]
        for num in range(1, 4):
            a = self.args
            a.out = self.root / f"node{num}"
            a.ip = f"10.20.0.{num}"
            log = io.StringIO()
            with (
                contextlib.redirect_stdout(log),
                patch.object(ha, "docker", side_effect=AssertionError),
            ):
                ha.render(a)
            spec = (a.out / "compose.json").read_text()
            self.assertEqual(a.out.stat().st_mode & 0o777, 0o700)
            for role, service in json.loads(spec)["services"].items():
                self.assertEqual(service["network_mode"], "host")
                self.assertEqual(service["volumes"], [f"./{role}:/data"])
                self.assertNotIn("environment", service)
                self.assertEqual(
                    (a.out / role / "node.conf").stat().st_mode & 0o777, 0o600
                )
            node = (a.out / "redis/node.conf").read_text()
            monitor = (a.out / "sentinel/node.conf").read_text()
            for password in (data, admin, app):
                self.assertNotIn(password, log.getvalue() + spec)
            self.assertIn(f"requirepass {data}", node)
            self.assertIn("min-replicas-to-write 1", node)
            self.assertEqual("replicaof 10.20.0.1 6379" in node, num > 1)
            self.assertIn("sentinel monitor gak-primary 10.20.0.1 6379 2", monitor)
            self.assertIn(f"requirepass {admin}", monitor)
            self.assertIn(
                "user gak-discovery reset on #"
                + hashlib.sha256(app.encode()).hexdigest(),
                monitor,
            )
            self.assertNotIn(app, node + monitor)
            self.assertNotIn(admin, node)
            self.assertNotIn("+sentinel|set ", monitor)
            with self.assertRaises(FileExistsError):
                ha.render(a)

    def test_reject_unsafe_targets(self):
        for target in ("8.8.8.8", "127.0.0.1", "0.0.0.0", "10.1.2.3\nport 0", "::1"):
            self.args.ip = target
            with self.assertRaises(ValueError):
                ha.render(self.args)
            self.assertFalse(self.args.out.exists())

    def test_bad_credentials_and_permissions(self):
        data, admin, app = self.credentials
        with self.assertRaises(ValueError):
            self.args.sentinel_password_file = admin
            ha.render(self.args)
        self.args.sentinel_password_file = app
        data.chmod(0o644)
        with self.assertRaises(ValueError):
            ha.render(self.args)
        data.chmod(0o600)
        data.write_text("x" * 48 + "\nport 0")
        with self.assertRaises(ValueError):
            ha.render(self.args)
        data.unlink()
        data.symlink_to(admin)
        with self.assertRaises(ValueError):
            ha.render(self.args)
        self.assertFalse(self.args.out.exists())

    def test_interrupted_lab_only_removes_labelled_resources(self):
        calls = []

        def fake(*args, **kwargs):
            calls.append(args)
            if args[:2] == ("image", "inspect"):
                return "image-id"
            if args[:2] == ("network", "create"):
                raise RuntimeError("interrupted")
            if args[0] == "ps":
                return "owned"
            if args[:2] == ("network", "ls"):
                return "owned-net"
            return ""

        with (
            patch.object(ha, "docker", side_effect=fake),
            self.assertRaisesRegex(RuntimeError, "interrupted"),
        ):
            ha.drill("host")
        label = calls[1][-2]
        self.assertTrue(label.startswith("gak.ha.drill=gak-redis-drill-"))
        self.assertIn("--internal", calls[1])
        self.assertEqual(
            calls[2:],
            [
                ("ps", "-aq", "--filter", "label=" + label),
                ("rm", "-fv", "owned"),
                ("network", "ls", "-q", "--filter", "label=" + label),
                ("network", "rm", "owned-net"),
            ],
        )


if __name__ == "__main__":
    unittest.main()
