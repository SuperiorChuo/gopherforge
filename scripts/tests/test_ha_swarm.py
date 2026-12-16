"""Run with python3 -m unittest discover -s scripts/tests -p 'test_ha_swarm.py'."""

import argparse
import importlib.util
import json
import os
import subprocess
import tempfile
import threading
import time
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "scripts/ops/ha/swarm-ha.py"
SPEC = importlib.util.spec_from_file_location("swarm_ha", SCRIPT)
ha = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(ha)
EXAMPLE = SCRIPT.with_name("swarm-plan.example.json")


def node(name):
    return {
        "id": name,
        "host": name,
        "app_label": "ha",
        "os": "linux",
        "availability": "active",
        "state": "ready",
    }


def inventory():
    return {
        "overlay_id": "overlay-id",
        "eligible_nodes": ["node-0", "node-1"],
        "stacks": {"gak": [], "gak-core": []},
        "blockers": [],
        "local_containers": {"gateway": None},
    }, [node("node-0"), node("node-1")]


def proof(p, n):
    return {
        "release": p["release"]["id"],
        "observed_at": int(time.time()),
        "node_id": n,
        "machine": ha.hash_obj(n),
        "mount_origins": {
            k: ["nfs4", "fileserver:/gak", k]
            for k in ("im_uploads", "core_uploads", "edge_cert")
        },
        "data_sha256": "c" * 64,
        "dependencies": p["release"]["dependencies"],
        "images": sorted({*p["images"].values(), p["probe_image"]}),
        "gateway": n == "node-0",
        "task_health": {},
    }


class Gates(unittest.TestCase):
    def test_plan_refuses_tags_foreign_registries_and_local_paths(self):
        for key, ref in (
            ("ai-service", "registry.example.internal:5000/ai:latest"),
            ("ai-service", "other.example.com/ai@sha256:" + "a" * 64),
            ("probe_image", "busybox:latest"),
        ):
            with self.subTest(ref=ref):
                p = ha.load(EXAMPLE)
                (p if key == "probe_image" else p["images"])[key] = ref
                with self.assertRaises(ha.Failure):
                    ha.validate_plan(p)
        p = ha.load(EXAMPLE)
        p["mounts"]["data"] = "../data"
        with self.assertRaises(ha.Failure):
            ha.validate_plan(p)

    def test_sentinel_addresses(self):
        self.assertEqual(
            ha.sentinel_targets("redis-a:26379, [fd00::10]:26379"),
            [["redis-a", 26379], ["fd00::10", 26379]],
        )
        for raw in (
            "",
            " ",
            "a:1,,b:1",
            "node:26379,",
            "redis",
            "a:0",
            "a:65536",
            "a:one",
            "bad..name:9",
            "127.0.0.1:26379",
            "https://redis:26379",
            "user@redis:1",
            "redis/path:1",
            "a:1,a:1",
        ):
            with self.subTest(raw=raw), self.assertRaises((ha.Failure, ValueError)):
                ha.sentinel_targets(raw)

    def test_no_plan_only_uses_read_commands(self):
        def read(*args, **kw):
            if args[0] == "info":
                value = json.dumps(
                    {"ControlAvailable": True, "LocalNodeState": "active"}
                )
            elif args[:2] == ("node", "ls"):
                value = "n1"
            elif args[:2] == ("node", "inspect"):
                value = json.dumps(
                    [
                        {
                            "ID": "n1",
                            "Description": {
                                "Hostname": "host",
                                "Platform": {"Architecture": "amd64", "OS": "linux"},
                            },
                            "Status": {"State": "ready"},
                            "Spec": {
                                "Availability": "active",
                                "Role": "manager",
                                "Labels": {},
                            },
                        }
                    ]
                )
            elif args[:2] == ("network", "inspect"):
                value = json.dumps(
                    [
                        {
                            "Driver": "overlay",
                            "Scope": "swarm",
                            "Attachable": True,
                            "Id": "net",
                        }
                    ]
                )
            elif args[:2] == ("container", "inspect"):
                return subprocess.CompletedProcess(args, 1, "", "")
            elif args[:2] == ("stack", "ls"):
                value = "gak\ngak-core\n"
            elif args[:2] == ("stack", "services"):
                value = ""
            else:
                self.fail("unexpected manager operation " + repr(args))
            return subprocess.CompletedProcess(args, 0, value, "")

        with patch.object(ha, "docker", side_effect=read):
            report = ha.preflight(argparse.Namespace(plan=None, nodes=None))
        self.assertFalse(report["ready"])
        self.assertTrue(any("Ready/Active" in v for v in report["blockers"]))
        self.assertTrue(any("release evidence" in v for v in report["blockers"]))

    def test_remote_context_cannot_be_masked_by_local_docker_host(self):
        def context(*args):
            if args[:2] == ("context", "show"):
                value = "deployed"
            elif args[:3] == ("context", "inspect", "deployed"):
                value = "ssh://production"
            else:
                self.fail("unexpected Docker action " + repr(args))
            return subprocess.CompletedProcess(args, 0, value, "")

        with (
            patch.dict(
                os.environ,
                {
                    "DOCKER_CONTEXT": "deployed",
                    "DOCKER_HOST": "unix:///var/run/docker.sock",
                },
            ),
            patch.object(ha, "read_release", return_value={}),
            patch.object(ha, "docker", side_effect=context),
            self.assertRaisesRegex(ha.Failure, "local Docker socket"),
        ):
            ha.node_check(argparse.Namespace(plan="unused", out="unused"))

    def test_shared_data_content(self):
        with tempfile.TemporaryDirectory() as d:
            old = Path(d) / "old"
            new = Path(d) / "new"
            old.mkdir()
            new.mkdir()
            (old / "obj").write_bytes(b"real")
            self.assertFalse(ha.compare_uploads(old, new))
            (new / "obj").write_bytes(b"fake")
            self.assertFalse(ha.compare_uploads(old, new))
            (new / "obj").write_bytes(b"real")
            self.assertTrue(ha.compare_uploads(old, new))
            (old / "link").symlink_to(old / "obj")
            self.assertFalse(ha.compare_uploads(old, new))

    def test_registry_rejects_public_or_unreachable_and_accepts_denial(self):
        for code, err, ok in (
            (0, "", False),
            (1, "connection timed out", False),
            (1, "manifest unknown", False),
            (1, "unauthorized: authentication required", True),
        ):
            with (
                self.subTest(code=code, err=err),
                patch.object(
                    ha,
                    "docker",
                    return_value=subprocess.CompletedProcess([], code, "", err),
                ),
            ):
                if ok:
                    ha.check_private("ref", "/tmp/unused")
                else:
                    with self.assertRaises(ha.Failure):
                        ha.check_private("ref", "/tmp/unused")

    def test_evidence_rejects_missing_stale_wrong_machine_storage_gateway(self):
        p = ha.load(EXAMPLE)
        p["release"] = {"id": "x", "dependencies": [["postgres", 5432]]}
        for case in (
            "good",
            "missing",
            "stale",
            "machine",
            "mount",
            "data",
            "gateway",
            "release",
            "wrong-task",
            "missing-migration",
        ):
            with self.subTest(case=case), tempfile.TemporaryDirectory() as d:
                report, ns = inventory()
                reports = [proof(p, n["id"]) for n in ns]
                if case == "missing":
                    reports.pop()
                if case == "stale":
                    reports[1]["observed_at"] -= 4000
                if case == "machine":
                    reports[1]["machine"] = reports[0]["machine"]
                if case == "mount":
                    reports[1]["mount_origins"]["edge_cert"][1] = "elsewhere:/gak"
                if case == "data":
                    reports[1]["data_sha256"] = "e" * 64
                if case == "gateway":
                    reports[0]["gateway"] = False
                if case == "release":
                    reports[0]["release"] = "other"
                if case == "wrong-task":
                    report["services"] = {
                        "gak_ai-service": {"tasks": {"new": "node-1"}}
                    }
                if case == "missing-migration":
                    report["stacks"]["gak-core"] = ["gak-core_" + ha.CORE]
                for i, doc in enumerate(reports):
                    ha.save(Path(d) / (str(i) + ".json"), doc)

                def old_task(*args):
                    if args[:2] == ("service", "inspect"):
                        value = [
                            {
                                "Spec": {
                                    "TaskTemplate": {
                                        "ContainerSpec": {
                                            "Env": ["UPLOAD_STORAGE_TYPE=local"]
                                        }
                                    }
                                }
                            }
                        ]
                    elif args[:2] == ("service", "ps"):
                        return subprocess.CompletedProcess(args, 0, "oldid", "")
                    elif args[:2] == ("inspect", "--type"):
                        value = [{"NodeID": "node-0"}]
                    else:
                        self.fail(str(args))
                    return subprocess.CompletedProcess(args, 0, json.dumps(value), "")

                with patch.object(ha, "docker", side_effect=old_task):
                    ha.check_reports(p, d, ns, report)
                self.assertEqual(
                    not report["blockers"], case == "good", report["blockers"]
                )


class GatewayHTTP(unittest.TestCase):
    def test_typed_routes_over_real_local_http(self):
        answers = {
            "/api/v1/health/ready": {"status": "ok"},
            "/api/v1/oauth/providers": {"providers": {"github": True, "wechat": False}},
            "/api/v1/ticket/health/live": {
                "status": "alive",
                "service": "ticket-service",
            },
        }

        class Gateway(BaseHTTPRequestHandler):
            mode = "healthy"

            def do_GET(self):
                status = 200
                if self.mode == "redirect":
                    status = 302
                if self.mode == "unavailable":
                    status = 503
                self.send_response(status)
                self.end_headers()
                if self.mode == "html" or self.path == "/":
                    body = '<html><div id="root"></div></html>'
                else:
                    data = (
                        answers.get(self.path)
                        if self.mode == "healthy"
                        else {"service": "wrong"}
                    )
                    body = json.dumps({"code": 200, "data": data})
                self.wfile.write(body.encode())

            def log_message(self, *args):
                pass

        with ThreadingHTTPServer(("127.0.0.1", 0), Gateway) as server:
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                origin = "http://127.0.0.1:" + str(server.server_port)
                self.assertEqual(
                    set(ha.probe_gateway(origin, ha.GATEWAY_PATHS)["routes"]),
                    set(ha.GATEWAY_PATHS),
                )
                for mode in ("redirect", "unavailable", "html", "wrong-service"):
                    with self.subTest(mode=mode):
                        Gateway.mode = mode
                        with self.assertRaises(ha.Failure):
                            ha.probe_gateway(origin, ["ticket"])
            finally:
                server.shutdown()
                thread.join()


class DockerRender(unittest.TestCase):
    """Uses the actual Compose and stack parsers offline. No daemon or image pull."""

    @classmethod
    def setUpClass(cls):
        try:
            ha.docker("compose", "version")
            ha.docker("stack", "config", "--help")
        except ha.Failure as exc:
            raise unittest.SkipTest(
                "Docker CLI with Compose v2 needed for real manifest parsing"
            ) from exc

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.out = self.root / "bundle"
        self.source = self.root / "source.json"
        self.env = self.root / "input.env"
        self.env.touch()
        self.args = argparse.Namespace(
            plan=self.source,
            out=self.out,
            microservices=ROOT / "microservices",
            env_file=self.env,
        )

    def build(self, mode=False):
        p = ha.load(EXAMPLE)
        p["sentinel"] = mode
        ha.save(self.source, p)
        ha.render(self.args)
        return ha.read_release(self.out / "plan.json")

    def test_real_manifests_preserve_literal_dollars_and_spread(self):
        token = "sample$token+" + "$$" + "end"
        with patch.dict(os.environ, {"JWT_SECRET": token}):
            p = self.build()
        bundle = ha.check_bundle(self.out / "plan.json", p)
        self.assertEqual(set(bundle["gak"]["services"]), set(ha.BUSINESS))
        self.assertEqual(self.out.stat().st_mode & 0o777, 0o700)
        for stack, spec in bundle.items():
            file = self.out / (stack + ".json")
            self.assertEqual(file.stat().st_mode & 0o777, 0o600)
            actual = ha.docker("stack", "config", "-c", str(file)).stdout
            self.assertIn(token, actual)
            self.assertNotIn(token.replace("$", "$$"), actual)
            for name, svc in spec["services"].items():
                self.assertEqual(svc["image"], p["images"][name])
                self.assertIn(ha.CONSTRAINT, svc["deploy"]["placement"]["constraints"])
                self.assertEqual(set(svc["networks"]), {ha.NETWORK})
                self.assertTrue(
                    all(
                        m["type"] == "bind" and m["source"].startswith("/")
                        for m in svc.get("volumes", [])
                    )
                )
                if svc["deploy"]["replicas"] > 1:
                    self.assertEqual(
                        svc["deploy"]["placement"]["max_replicas_per_node"], 1
                    )
                    self.assertEqual(
                        svc["deploy"]["update_config"]["order"], "stop-first"
                    )
        with self.assertRaisesRegex(ha.Failure, "already exists"):
            ha.render(self.args)
        path = self.out / "gak-core.json"
        tamper = ha.load(path)
        tamper["services"][ha.CORE]["image"] = "other"
        path.write_text(json.dumps(tamper))
        with self.assertRaisesRegex(ha.Failure, "changed after render"):
            ha.check_bundle(self.out / "plan.json", p)

    def test_sentinel_and_writer_endpoint_are_in_both_stacks(self):
        with patch.dict(
            os.environ,
            {
                "REDIS_PASSWORD": "test-fixture-only",
                "REDIS_SENTINEL_USERNAME": "gak-discovery",
                "REDIS_SENTINEL_ADDRS": "a:26379,b:26379,c:26379",
                "REDIS_SENTINEL_MASTER": "prod",
                "REDIS_SENTINEL_SECRET_NAME": "cache-sentinel-v1",
                "GAK_DB_HOST": "pg-writer",
                "GAK_DB_PORT": "6432",
            },
        ):
            p = self.build(True)
        self.assertIn(["pg-writer", 6432], p["release"]["dependencies"])
        self.assertNotIn(["go-admin-kit-redis", 6379], p["release"]["dependencies"])
        for host in ("a", "b", "c"):
            self.assertIn([host, 26379], p["release"]["dependencies"])
        self.assertIn("cache-sentinel-v1", p["release"]["secrets"])
        specs = ha.check_bundle(self.out / "plan.json", p)
        for spec in specs.values():
            for svc in spec["services"].values():
                env = svc.get("environment", {})
                if env.get("REDIS_HOST"):
                    self.assertEqual(env["REDIS_SENTINEL_USERNAME"], "gak-discovery")
                    self.assertEqual(
                        env["REDIS_SENTINEL_PASSWORD_FILE"],
                        "/run/secrets/redis_sentinel_password",
                    )
                    self.assertIn(
                        "redis_sentinel_password", [s["target"] for s in svc["secrets"]]
                    )
                else:
                    self.assertNotIn("REDIS_SENTINEL_ADDRS", env)

    def test_release_preflight_requires_secrets_and_preserves_live_fscc(self):
        p = self.build()
        folder = self.root / "nodes"
        folder.mkdir()
        for number in range(2):
            ha.save(folder / f"{number}.json", proof(p, f"node-{number}"))
        for case in ("ready", "missing-secret", "lose-fscc"):
            with self.subTest(case=case):
                report, nodes = inventory()
                report["stacks"]["gak"] = ["gak_cc-service"]

                def inspect(*cmd, case=case):
                    if cmd[:2] == ("secret", "ls"):
                        value = "\n".join(
                            p["release"]["secrets"] if case != "missing-secret" else []
                        )
                    elif cmd[:2] == ("service", "inspect"):
                        value = json.dumps(
                            [
                                {
                                    "Spec": {
                                        "TaskTemplate": {
                                            "ContainerSpec": {
                                                "Env": ["CC_FS_API_BASE=http://fscc:90"]
                                                if case == "lose-fscc"
                                                else []
                                            }
                                        }
                                    }
                                }
                            ]
                        )
                    else:
                        self.fail(str(cmd))
                    return subprocess.CompletedProcess(cmd, 0, value, "")

                with (
                    patch.object(ha, "docker", side_effect=inspect),
                    patch.object(ha, "snapshot", return_value=(report, nodes)),
                ):
                    actual = ha.preflight(
                        argparse.Namespace(plan=self.out / "plan.json", nodes=folder)
                    )
                self.assertEqual(actual["ready"], case == "ready", actual["blockers"])

    def test_rollback_preserves_active_writer_after_an_infrastructure_cutover(self):
        current = self.build()
        old = self.root / "previous"
        source = self.root / "previous.json"
        ha.save(source, ha.load(EXAMPLE))
        with patch.dict(os.environ, {"GAK_DB_HOST": "other-writer"}):
            ha.render(
                argparse.Namespace(**{**vars(self.args), "plan": source, "out": old})
            )
        args = argparse.Namespace(
            current=self.out / "plan.json",
            plan=old / "plan.json",
            nodes="old",
            current_nodes="now",
            recover=False,
            from_mixed=False,
        )
        self.assertNotEqual(
            current["release"]["id"], ha.read_release(args.plan)["release"]["id"]
        )
        with (
            patch.object(ha, "preflight", return_value={"ready": True, "blockers": []}),
            self.assertRaisesRegex(ha.Failure, "destination changed"),
        ):
            ha.rollback_inputs(args)

    def test_rollback_compensation_lock_and_recovery(self):
        current = self.build()
        source = ha.load(EXAMPLE)
        source["images"] = {
            name: ref.replace("0" * 64, "b" * 64)
            for name, ref in source["images"].items()
        }
        source_file = self.root / "old-source.json"
        ha.save(source_file, source)
        older = self.root / "older"
        ha.render(
            argparse.Namespace(**{**vars(self.args), "out": older, "plan": source_file})
        )
        target = ha.read_release(older / "plan.json")
        ci = current["release"]["id"]
        ti = target["release"]["id"]
        for case in (
            "preview",
            "success",
            "second-fails",
            "mixed-retry",
            "crash",
            "compensation-fails",
            "other-owner",
            "untracked",
            "stale-proof",
            "failed-gateway",
        ):
            with self.subTest(case=case):
                args = argparse.Namespace(
                    current=self.out / "plan.json",
                    current_nodes=self.root / "current-proofs",
                    plan=older / "plan.json",
                    nodes=self.root / "target-proofs",
                    journal=self.root / (case + ".json"),
                    recover=False,
                    from_mixed=case == "mixed-retry",
                    apply=case != "preview",
                    gateway_url="http://127.0.0.1:18100",
                    attempts=1,
                )
                state = {
                    "gak": ci,
                    "gak-core": "unknown"
                    if case == "untracked"
                    else ti
                    if case == "mixed-retry"
                    else ci,
                }
                guard = {"owner": "foreign" if case == "other-owner" else None}
                activity = []
                fault = case

                def dock(*cmd, state=state, guard=guard, activity=activity, **kw):
                    nonlocal fault
                    output = ""
                    if cmd[0] == "info":
                        output = "manager-1"
                    elif cmd[:2] == ("service", "inspect"):
                        fq = cmd[-1]
                        stack, name = fq.split("_", 1)
                        seen = state[stack]
                        p = current if seen == ci else target
                        output = json.dumps(
                            [
                                {
                                    "Spec": {
                                        "Labels": {ha.RELEASE_LABEL: seen},
                                        "TaskTemplate": {
                                            "ContainerSpec": {
                                                "Image": p["images"][name]
                                            }
                                        },
                                    }
                                }
                            ]
                        )
                    elif cmd[:2] == ("config", "create"):
                        if guard["owner"]:
                            return subprocess.CompletedProcess(cmd, 1, "", "duplicate")
                        guard["owner"] = cmd[cmd.index("--label") + 1].partition("=")[2]
                        output = "lock-id"
                    elif cmd[:2] == ("config", "rm"):
                        self.assertEqual(cmd[-1], "lock-id")
                        guard["owner"] = None
                    elif cmd[:2] == ("config", "ls"):
                        output = ha.ROLLBACK_LOCK if guard["owner"] else ""
                    elif cmd[:2] == ("config", "inspect"):
                        output = json.dumps(
                            [
                                {
                                    "ID": "lock-id",
                                    "Spec": {
                                        "Labels": {"gak.ha.operation": guard["owner"]}
                                    },
                                }
                            ]
                        )
                    elif cmd[:2] == ("stack", "deploy"):
                        stack = cmd[-1]
                        manifest = ha.load(cmd[cmd.index("-c") + 1])
                        release = next(iter(manifest["services"].values()))["deploy"][
                            "labels"
                        ][ha.RELEASE_LABEL]
                        p = target if release == ti else current
                        self.assertTrue(
                            all(
                                v["image"] == p["images"][k]
                                for k, v in manifest["services"].items()
                            )
                        )
                        self.assertIn("--with-registry-auth", cmd)
                        self.assertIn("--detach=false", cmd)
                        activity.append((stack, release))
                        state[stack] = release
                        if fault == "mixed-retry" and stack == "gak":
                            fault = "none"
                            raise ha.Failure("second stack briefly failed")
                        if (
                            stack == "gak"
                            and release == ti
                            and fault in ("second-fails", "compensation-fails")
                        ):
                            raise ha.Failure("second stack failed")
                        if stack == "gak-core" and fault == "crash":
                            fault = "none"
                            raise KeyboardInterrupt
                        if release == ci and fault == "compensation-fails":
                            raise ha.Failure("baseline failed")
                    else:
                        self.fail(str(cmd))
                    return subprocess.CompletedProcess(cmd, 0, output, "")

                def verify(candidate, with_node_reports, stack_filter=None, case=case):
                    release = ha.read_release(candidate.plan)["release"]["id"]
                    good = not (case == "failed-gateway" and release == ti)
                    return {
                        "ready": good,
                        "blockers": [] if good else ["ingress returned 503"],
                    }

                def gate(candidate, case=case, args=args):
                    ok = not (case == "stale-proof" and candidate.plan == args.plan)
                    return {
                        "ready": ok,
                        "blockers": [] if ok else ["stale target report"],
                    }

                with (
                    patch.object(ha, "docker", side_effect=dock),
                    patch.object(ha, "require_local_docker"),
                    patch.object(ha, "preflight", side_effect=gate),
                    patch.object(ha, "verify_live", side_effect=verify),
                ):
                    if case == "preview":
                        self.assertEqual(ha.rollback(args)["action"], "preview")
                        self.assertFalse(activity)
                        self.assertFalse(args.journal.exists())
                    elif case == "success":
                        self.assertEqual(
                            ha.rollback(args)["status"], "target_converged"
                        )
                        self.assertEqual(state, {"gak": ti, "gak-core": ti})
                        self.assertIsNone(guard["owner"])
                    elif case == "mixed-retry":
                        with self.assertRaises(ha.Failure):
                            ha.rollback(args)
                        self.assertTrue(guard["owner"])
                        self.assertTrue(all(release == ti for _, release in activity))
                        args.recover = True
                        self.assertEqual(
                            ha.rollback(args)["status"], "target_converged"
                        )
                        self.assertEqual(state, {"gak": ti, "gak-core": ti})
                        self.assertIsNone(guard["owner"])
                    elif case == "crash":
                        with self.assertRaises(KeyboardInterrupt):
                            ha.rollback(args)
                        self.assertIsNotNone(guard["owner"])
                        self.assertEqual(state["gak-core"], ti)
                        args.recover = True
                        self.assertEqual(ha.rollback(args)["status"], "restored")
                        self.assertEqual(state, {"gak": ci, "gak-core": ci})
                        self.assertIsNone(guard["owner"])
                    else:
                        with self.assertRaises(ha.Failure):
                            ha.rollback(args)
                        if case in ("stale-proof", "untracked", "other-owner"):
                            self.assertFalse(activity)
                        elif case == "compensation-fails":
                            self.assertEqual(
                                ha.load(args.journal)["phase"], "recovery_required"
                            )
                            self.assertIsNotNone(guard["owner"])
                        else:
                            self.assertEqual(state, {"gak": ci, "gak-core": ci})
                            self.assertIsNone(guard["owner"])
                            self.assertEqual(ha.load(args.journal)["phase"], "restored")

    def test_sentinel_whitespace_aborts_atomic_render(self):
        with (
            patch.dict(
                os.environ,
                {
                    "REDIS_SENTINEL_ADDRS": "   ",
                    "REDIS_SENTINEL_MASTER": "prod",
                    "REDIS_SENTINEL_SECRET_NAME": "cache-v1",
                },
            ),
            self.assertRaises(ha.Failure),
        ):
            self.build(True)
        self.assertFalse(self.out.exists())

    def test_verify_service_health_and_actual_node_placement(self):
        p = self.build()
        stacks = ha.check_bundle(self.out / "plan.json", p)
        for case in (
            "good",
            "colocated",
            "wrong-env",
            "wrong-secret",
            "wrong-rule",
            "wrong-port",
            "wrong-mount",
            "unhealthy",
        ):
            with self.subTest(case=case), tempfile.TemporaryDirectory() as d:
                report, ns = inventory()
                proofs = [proof(p, n["id"]) for n in ns]
                inspect = {}
                tasks = {}
                for stack, body in stacks.items():
                    for name, src in body["services"].items():
                        fq = stack + "_" + name
                        count = p["release"]["replicas"][name]
                        image = p["images"][name]
                        mounts = [
                            {
                                "Type": "bind",
                                "Source": m["source"],
                                "Target": m["target"],
                                "ReadOnly": m["read_only"],
                            }
                            for m in src.get("volumes", [])
                        ]
                        env = [
                            k + "=" + str(v).replace("$$", "$")
                            for k, v in src.get("environment", {}).items()
                        ]
                        secrets = [
                            {
                                "SecretName": body["secrets"][s["source"]]["name"],
                                "File": {"Name": s["target"]},
                            }
                            for s in src.get("secrets", [])
                        ]
                        if name == ha.CORE:
                            if case == "wrong-env":
                                env.append("EXTRA=x")
                            if case == "wrong-secret":
                                secrets = []
                            if case == "wrong-mount":
                                mounts = []
                        spec = {
                            "ContainerSpec": {
                                "Image": image,
                                "Mounts": mounts,
                                "Env": env,
                                "Secrets": secrets,
                            },
                            "Networks": [{"Target": "overlay-id"}],
                            "Placement": {
                                "Constraints": [ha.CONSTRAINT],
                                "MaxReplicas": 1,
                            },
                        }
                        labels = {
                            k: v.replace("$$", "$")
                            for k, v in src["deploy"]["labels"].items()
                        }
                        labels[ha.RELEASE_LABEL] = p["release"]["id"]
                        if name == ha.CORE and case == "wrong-rule":
                            del labels["traefik.http.routers.allinone-core.rule"]
                        if name == ha.CORE and case == "wrong-port":
                            labels[
                                "traefik.http.services.allinone-core.loadbalancer.server.port"
                            ] = "9999"
                        inspect[fq] = [
                            {
                                "Spec": {
                                    "TaskTemplate": spec,
                                    "Labels": labels,
                                    "Mode": {"Replicated": {"Replicas": count}},
                                }
                            }
                        ]
                        for i in range(count):
                            ident = f"{fq}-{i}"
                            j = 0 if name == ha.CORE and case == "colocated" else i
                            host = ns[j]["id"]
                            tasks[ident] = {
                                "ID": ident,
                                "NodeID": host,
                                "DesiredState": "running",
                                "Status": {"State": "running"},
                                "Spec": {"ContainerSpec": {"Image": image}},
                            }
                            proofs[j]["task_health"][ident] = (
                                "unhealthy"
                                if case == "unhealthy" and name == "ai-service"
                                else "healthy"
                            )
                for i, pf in enumerate(proofs):
                    ha.save(Path(d) / (str(i) + ".json"), pf)

                def read(*cmd, inspect=inspect, tasks=tasks):
                    if cmd[:2] == ("service", "inspect"):
                        value = json.dumps(inspect[cmd[-1]])
                    elif cmd[:2] == ("service", "ps"):
                        value = "\n".join(
                            k for k in tasks if k.startswith(cmd[-1] + "-")
                        )
                    elif cmd[:3] == ("inspect", "--type", "task"):
                        value = json.dumps([tasks[t] for t in cmd[3:]])
                    else:
                        self.fail(str(cmd))
                    return subprocess.CompletedProcess(cmd, 0, value, "")

                with (
                    patch.object(ha, "snapshot", return_value=(report, ns)),
                    patch.object(ha, "docker", side_effect=read),
                    patch.object(
                        ha, "probe_gateway", return_value={"routes": ["ready"]}
                    ),
                ):
                    result = ha.verify(
                        argparse.Namespace(
                            plan=self.out / "plan.json",
                            nodes=d,
                            gateway_url="http://localhost",
                            attempts=1,
                        )
                    )
                self.assertEqual(result["ready"], case == "good", result["blockers"])


if __name__ == "__main__":
    unittest.main()
