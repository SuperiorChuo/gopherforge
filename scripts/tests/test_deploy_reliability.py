"""Run real entry points with isolated commands; no Docker, SSH or HTTP access."""
import json
import os
from pathlib import Path
import selectors
import shlex
import shutil
import signal
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
SCRIPTS = ["deploy-lock.py", "deploy-lock.sh", "dev-sync-core.sh", "fast-deploy.sh",
           "swarm-redeploy.sh", "deploy.sh", "redeploy-visibility.sh", "build-info.sh"]
SERVICES = "monitor auth identity system audit file ai im cc crm mp visibility ticket notify bpm pay".split()

FAKE = r'''import json, os, pathlib, shlex, subprocess, sys, time
name = pathlib.Path(sys.argv[0]).name
args = sys.argv[1:]
root = pathlib.Path(os.environ['FIXTURE_ROOT'])
event = {'command': name, 'args': args if name != 'ssh' else ['local SSH replacement']}
fd = os.open(os.environ['CALL_LOG'], os.O_CREAT | os.O_APPEND | os.O_WRONLY, 0o600)
os.write(fd, (json.dumps(event) + '\n').encode()); os.close(fd)
def block(phase):
    if os.environ.get('BLOCK_PHASE') != phase: return
    try:
        fd = os.open(os.environ['BLOCK_USED'], os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
        os.close(fd)
    except FileExistsError: return
    with open(os.environ['READY_PIPE'], 'w') as stream: stream.write(phase + '\n')
    with open(os.environ['RELEASE_PIPE']) as stream: stream.readline()
def finish(key, default=0): sys.exit(int(os.environ.get(key, default)))
if name == 'git':
    if 'status' in args: sys.exit(0)
    print('fixture' if '--abbrev-ref' in args else 'abc123abc123'); sys.exit(0)
if name == 'rsync':
    if '--server' in args:
        block('receive'); finish('RSYNC_STATUS')
    rsh = shlex.split(args[args.index('-e') + 1])
    destination = args[-1].split(':', 1)[1]
    sys.exit(subprocess.run(rsh + ['fixture', '__gak_deploy_receiver__', '--server', '.', destination]).returncode)
if name == 'ssh':
    if os.environ.get('SSH_STATUS'): finish('SSH_STATUS')
    os.execv('/bin/bash', ['bash', '-c', args[-1]])
if name == 'go':
    if args == ['version']: print('go version go1.27.4 darwin/arm64'); sys.exit(0)
    block('build')
    if os.environ.get('BUILD_STATUS'): finish('BUILD_STATUS')
    output = pathlib.Path(args[args.index('-o') + 1]); output.parent.mkdir(parents=True, exist_ok=True)
    output.write_text('fixture binary'); sys.exit(0)
if name == 'npm':
    block('build')
    if os.environ.get('BUILD_STATUS'): finish('BUILD_STATUS')
    dist = pathlib.Path.cwd() / 'dist'; dist.mkdir(exist_ok=True)
    (dist / 'index.html').write_text('fixture frontend')
    (dist / 'version.json').write_text((pathlib.Path.cwd() / 'public/version.json').read_text())
    sys.exit(0)
if name == 'install': sys.exit(0)
if name == 'sleep':
    block('idle'); sys.exit(0)
if name == 'stat': print(int(time.time())); sys.exit(0)
if name == 'curl':
    if '/visibility/health/ready' in args[-1]:
        block('visibility-check'); finish('VISIBILITY_STATUS')
    if '/captcha' in args[-1]:
        block('verify'); print(os.environ.get('CAPTCHA_CODE', '200'), end=''); finish('CURL_STATUS')
    if args[-1].endswith('/version.json') and (root / 'BUILD_INFO.json').exists():
        print(os.environ.get('LIVE_FINGERPRINT', (root / 'BUILD_INFO.json').read_text()), end='')
    finish('CURL_STATUS')
if name == 'docker':
    if args[:2] == ['service', 'ls'] and '--filter' in args:
        if os.environ.get('QUERY_STATUS'):
            if os.environ.get('QUERY_PARTIAL'): print('gak_frontend')
            print('fixture manager unavailable', file=sys.stderr); finish('QUERY_STATUS')
        print(os.environ.get('EXISTING', 'gak_frontend')); sys.exit(0)
    if args[:2] == ['network', 'inspect']:
        form = args[-1]
        print('overlay' if form == '{{.Driver}}' else 'swarm' if form == '{{.Scope}}' else 'true' if form == '{{.Attachable}}' else '{}')
        sys.exit(0)
    if args[0] == 'inspect': print('healthy'); sys.exit(0)
    if args[:2] == ['secret', 'inspect']: sys.exit(0)
    if args[0] == 'build':
        block('image-build'); finish('IMAGE_BUILD_STATUS')
    if args[0] == 'compose':
        if 'config' in args: print('services: {}')
        if 'build' in args: block('image-build'); finish('IMAGE_BUILD_STATUS')
        if 'run' in args: finish('MIGRATE_STATUS')
        sys.exit(0)
    if args[:2] == ['stack', 'deploy']:
        sys.stdin.read(); finish('STACK_STATUS')
    if args[:2] == ['service', 'update']:
        block('update'); finish('UPDATE_STATUS')
    if args[:2] == ['service', 'inspect']:
        print('0' if args[-1] == os.environ.get('ZERO_REPLICA_SERVICE') else '1'); sys.exit(0)
    if args[:2] in [['service', 'ls'], ['stack', 'services']]:
        if args[:2] == ['stack', 'services'] and os.environ.get('STACK_QUERY_STATUS'):
            finish('STACK_QUERY_STATUS')
        services = 'monitor auth identity system audit file ai im cc crm mp visibility ticket notify bpm pay'.split()
        for service in services: print('gak_' + service + '-service 1/1')
        print('gak-core_allinone-core 1/1')
        print('gak_frontend ' + os.environ.get('FRONTEND_REPLICAS', '1/1')); sys.exit(0)
print('unexpected command: ' + name + ' ' + repr(args), file=sys.stderr)
sys.exit(99)
'''


class DeployTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="deploy-reliability-")
        self.addCleanup(self.temp.cleanup)
        self.base = Path(self.temp.name)
        self.repo = self.make_repo("source")
        self.bin = self.base / "bin"
        self.bin.mkdir()
        # A strict PATH prevents a missing replacement from reaching real tools.
        for tool in ["bash", "dirname", "cat", "seq", "sed", "awk", "grep", "date", "wc", "tr", "mkdir", "rm", "cp", "env"]:
            executable = shutil.which(tool)
            self.assertIsNotNone(executable, tool)
            (self.bin / tool).symlink_to(executable)
        (self.bin / "python3").symlink_to(sys.executable)
        fake = self.bin / "fake-command.py"
        fake.write_text("#!" + sys.executable + "\n" + FAKE)
        fake.chmod(0o755)
        for tool in ["docker", "ssh", "rsync", "git", "go", "npm", "curl", "install", "sleep", "stat"]:
            (self.bin / tool).symlink_to(fake)
        self.log = self.base / "calls.jsonl"
        self.env = {**os.environ, "PATH": str(self.bin), "FIXTURE_ROOT": str(self.repo),
                    "CALL_LOG": str(self.log), "REMOTE": "fixture", "REMOTE_DIR": str(self.repo),
                    "REMOTE_SRC": str(self.repo), "MS": str(self.repo / "microservices"),
                    "DEPLOY_LOG": str(self.base / "deploy.jsonl"), "EDGE_CERT_HOST_DIR": "/opt/go-admin-kit/certs",
                    "GAK_LOCAL_LOCK_DIR": str(self.base / "locks"),
                    "GAK_DEPLOY_LOCK_FILE": str(self.base / "remote.lock"),
                    "GAK_SSH_CONTROL_DIR": str(self.base / "sockets")}
        self.env.pop("GAK_DEPLOY_LOCK_FDS", None)
        self.env.pop("SKIP_BUILD_INFO", None)

    def make_repo(self, name):
        repo = self.base / name
        (repo / "scripts").mkdir(parents=True)
        for script in SCRIPTS:
            shutil.copy2(ROOT / "scripts" / script, repo / "scripts" / script)
        (repo / "microservices/web/public").mkdir(parents=True)
        for service in [*SERVICES, "migrator", "cmd/allinone"]:
            (repo / "microservices/services" / service).mkdir(parents=True)
        return repo

    def command(self, script, *args, repo=None):
        return [str(self.bin / "bash"), str((repo or self.repo) / "scripts" / script), *args]

    def run_script(self, script, *args, env=None, repo=None):
        return subprocess.run(self.command(script, *args, repo=repo), env={**self.env, **(env or {})},
                              text=True, encoding="utf-8", errors="replace", capture_output=True, timeout=25)

    def calls(self, command=None):
        rows = [json.loads(line) for line in self.log.read_text().splitlines()] if self.log.exists() else []
        return [row for row in rows if command is None or row["command"] == command]

    def block(self, script, *args, phase, repo=None):
        ready, release = self.base / "ready", self.base / "release"
        os.mkfifo(ready); os.mkfifo(release)
        ready_fd = os.open(ready, os.O_RDWR | os.O_NONBLOCK)
        release_fd = os.open(release, os.O_RDWR)
        self.addCleanup(os.close, ready_fd); self.addCleanup(os.close, release_fd)
        env = {**self.env, "BLOCK_PHASE": phase, "READY_PIPE": str(ready),
               "RELEASE_PIPE": str(release), "BLOCK_USED": str(self.base / "blocked")}
        process = subprocess.Popen(self.command(script, *args, repo=repo), env=env,
                                   text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                   start_new_session=True)
        def cleanup():
            if process.poll() is None:
                os.killpg(process.pid, signal.SIGKILL)
            process.communicate(timeout=5)
        self.addCleanup(cleanup)
        with selectors.DefaultSelector() as selector:
            selector.register(ready_fd, selectors.EVENT_READ)
            if not selector.select(15):
                if process.poll() is not None:
                    out, err = process.communicate()
                    self.fail(f"barrier not reached, exit={process.returncode}: {out}\n{err}")
                self.fail("barrier not reached: " + phase)
        self.assertIn(phase.encode(), os.read(ready_fd, 1024))
        return process, lambda: os.write(release_fd, b"release\n")

    def assert_success(self, result):
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_query_errors_stop_before_any_mutation(self):
        for partial in ["", "1"]:
            with self.subTest(partial=partial):
                if self.log.exists(): self.log.unlink()
                result = self.run_script("swarm-redeploy.sh", "frontend", env={"QUERY_STATUS": "42", "QUERY_PARTIAL": partial})
                self.assertEqual(result.returncode, 42, result.stderr)
                self.assertIn("fixture manager unavailable", result.stderr)
                self.assertIn("停止部署", result.stderr)
                self.assertEqual(len(self.calls("docker")), 1)
                self.assertFalse(self.calls("install"))
                self.assertFalse((self.base / "deploy.jsonl").exists())

    def test_existing_target_forced_once_without_touching_other_services(self):
        self.assert_success(self.run_script("swarm-redeploy.sh", "frontend", env={"EXISTING": "gak_frontend\ngak_auth-service"}))
        updates = [row["args"] for row in self.calls("docker") if row["args"][:2] == ["service", "update"]]
        self.assertEqual(len(updates), 1)
        self.assertEqual(updates[0][-1], "gak_frontend")
        self.assertIn("--force", updates[0])
        self.assertEqual(updates[0][updates[0].index("--image") + 1], "go-admin-kit-frontend:latest")

    def test_explicit_image_uses_configured_prefix_and_tag(self):
        (self.repo / "microservices/.env").write_text(
            "IMAGE_PREFIX=registry.example/team/go-admin-kit\nIMAGE_TAG=v0.9.0\n")
        for env, expected in [({}, "registry.example/team/go-admin-kit-frontend:v0.9.0"),
                              ({"IMAGE_TAG": "candidate"}, "registry.example/team/go-admin-kit-frontend:candidate")]:
            with self.subTest(env=env):
                if self.log.exists(): self.log.unlink()
                self.assert_success(self.run_script("swarm-redeploy.sh", "frontend", env=env))
                updates = [row["args"] for row in self.calls("docker") if row["args"][:2] == ["service", "update"]]
                self.assertEqual(len(updates), 1)
                self.assertEqual(updates[0][updates[0].index("--image") + 1], expected)

    def test_frontend_fingerprint_mismatch_or_absence_fails_without_success_record(self):
        self.assert_success(self.run_script("build-info.sh", "-q"))
        expected = (self.repo / "BUILD_INFO.json").read_text()
        self.assertEqual((self.repo / "microservices/web/public/version.json").read_text(), expected)
        for actual in ['{"sha":"stale"}', ""]:
            with self.subTest(actual=actual):
                result = self.run_script("swarm-redeploy.sh", "frontend", env={"LIVE_FINGERPRINT": actual})
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("前端上线指纹与源码指纹不一致", result.stderr)
                self.assertNotIn("部署已留痕", result.stdout)
                self.assertFalse((self.base / "deploy.jsonl").exists())
        self.assert_success(self.run_script("swarm-redeploy.sh", "frontend", env={"LIVE_FINGERPRINT": expected}))
        self.assertTrue((self.base / "deploy.jsonl").exists())

    def test_zero_replica_target_fails_but_non_target_only_warns(self):
        result = self.run_script("swarm-redeploy.sh", "frontend", env={"ZERO_REPLICA_SERVICE": "gak_frontend"})
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("期望副本数为 0", result.stderr)
        self.assertFalse((self.base / "deploy.jsonl").exists())
        result = self.run_script("swarm-redeploy.sh", "frontend", env={"ZERO_REPLICA_SERVICE": "gak_auth-service"})
        self.assert_success(result)
        self.assertIn("未参与本次滚动", result.stderr)

    def test_successful_empty_query_allows_new_service(self):
        result = self.run_script("swarm-redeploy.sh", "frontend", env={"EXISTING": ""})
        self.assert_success(result)
        self.assertIn("为新建服务", result.stdout)
        self.assertFalse([row for row in self.calls("docker") if row["args"][:2] == ["service", "update"]])

    def test_update_failure_propagates_without_success_record(self):
        result = self.run_script("swarm-redeploy.sh", "frontend", env={"UPDATE_STATUS": "37"})
        self.assertEqual(result.returncode, 37)
        self.assertNotIn("部署已留痕", result.stdout)
        self.assertFalse((self.base / "deploy.jsonl").exists())
        self.assert_success(self.run_script("swarm-redeploy.sh", "frontend"))

    def test_once_excludes_once_and_releases_after_success(self):
        first, release = self.block("dev-sync-core.sh", "once", phase="receive")
        self.assertEqual(self.run_script("dev-sync-core.sh", "once").returncode, 75)
        release(); out, err = first.communicate(timeout=15)
        self.assertEqual(first.returncode, 0, out + err)
        self.assert_success(self.run_script("dev-sync-core.sh", "once"))

    def test_fast_build_excludes_fast_and_once(self):
        first, release = self.block("fast-deploy.sh", "frontend", phase="build")
        self.assertEqual(self.run_script("fast-deploy.sh", "frontend").returncode, 75)
        self.assertEqual(self.run_script("dev-sync-core.sh", "once").returncode, 75)
        self.assertFalse(self.calls("rsync"))
        release(); out, err = first.communicate(timeout=20)
        self.assertEqual(first.returncode, 0, out + err)

    def test_fast_retains_local_and_remote_locks_through_update(self):
        first, release = self.block("fast-deploy.sh", "frontend", phase="update")
        self.assertEqual(self.run_script("dev-sync-core.sh", "once").returncode, 75)
        other = self.make_repo("other-source")
        self.assertEqual(self.run_script("dev-sync-core.sh", "once", repo=other).returncode, 75)
        # Direct server entry points must join the same lock too.
        self.assertEqual(self.run_script("swarm-redeploy.sh", "frontend").returncode, 75)
        release(); out, err = first.communicate(timeout=20)
        self.assertEqual(first.returncode, 0, out + err)
        self.assert_success(self.run_script("dev-sync-core.sh", "once", repo=other))

    def test_transfer_failure_never_starts_deployment(self):
        result = self.run_script("fast-deploy.sh", "frontend", env={"RSYNC_STATUS": "23"})
        self.assertEqual(result.returncode, 23, result.stderr)
        self.assertFalse(self.calls("docker"))
        self.assertNotIn("操作已完成", result.stdout)
        self.assert_success(self.run_script("dev-sync-core.sh", "once"))

    def test_build_and_ssh_failures_release_local_lock(self):
        for failure, code in [("BUILD_STATUS", 31), ("SSH_STATUS", 32)]:
            with self.subTest(failure=failure):
                result = self.run_script("fast-deploy.sh", "frontend", env={failure: str(code)})
                self.assertEqual(result.returncode, code, result.stderr)
                self.assert_success(self.run_script("dev-sync-core.sh", "once"))

    def test_term_releases_transaction_locks(self):
        first, _ = self.block("fast-deploy.sh", "frontend", phase="update")
        os.killpg(first.pid, signal.SIGTERM)
        first.communicate(timeout=10)
        self.assertNotEqual(first.returncode, 0)
        self.assert_success(self.run_script("dev-sync-core.sh", "once"))
        self.assert_success(self.run_script("swarm-redeploy.sh", "frontend"))

    def test_children_keep_locks_when_launcher_exits(self):
        first, release = self.block("fast-deploy.sh", "frontend", phase="update")
        # Terminate only the launcher, simulating a lost caller while work survives.
        first.terminate()
        first.wait(timeout=5)
        self.assertEqual(self.run_script("dev-sync-core.sh", "once").returncode, 75)
        self.assertEqual(self.run_script("swarm-redeploy.sh", "frontend").returncode, 75)
        release(); first.communicate(timeout=20)
        self.assertNotEqual(first.returncode, 0)
        self.assert_success(self.run_script("dev-sync-core.sh", "once"))

    def test_daemon_idle_does_not_hold_sync_lock(self):
        daemon, _ = self.block("dev-sync-core.sh", phase="idle")
        self.assertEqual(self.run_script("dev-sync-core.sh").returncode, 75)
        self.assert_success(self.run_script("fast-deploy.sh", "frontend"))
        os.killpg(daemon.pid, signal.SIGTERM)
        daemon.communicate(timeout=10)

    def test_fast_deploy_backend_builds_migrator_without_monitor_coupling(self):
        result = self.run_script("fast-deploy.sh", "auth-service", env={"EXISTING": "gak_frontend\ngak_auth-service"})
        self.assert_success(result)
        self.assertTrue((self.repo / "microservices/services/auth/.bin/main").is_file())
        self.assertTrue((self.repo / "microservices/services/migrator/.bin/migrate").is_file())
        self.assertFalse((self.repo / "microservices/services/monitor/.bin/main").exists())
        compose_builds = [row["args"] for row in self.calls("docker") if row["args"][:1] == ["compose"] and "build" in row["args"]]
        self.assertEqual(len(compose_builds), 1)
        self.assertEqual(compose_builds[0][-2:], ["auth-service", "migrate"])

    def test_deploy_holds_lock_through_verification(self):
        first, release = self.block("deploy.sh", "gateway", phase="verify")
        other = self.make_repo("other-source")
        self.assertEqual(self.run_script("dev-sync-core.sh", "once", repo=other).returncode, 75)
        release(); out, err = first.communicate(timeout=15)
        self.assertEqual(first.returncode, 0, out + err)

    def test_deploy_no_verify_keeps_explicit_skip(self):
        self.assert_success(self.run_script("deploy.sh", "--no-verify", "gateway"))
        self.assertFalse(self.calls("curl"))

    def test_failed_deploy_verification_is_failure(self):
        for env in [{"FRONTEND_REPLICAS": "0/1"}, {"CAPTCHA_CODE": "503"}, {"STACK_QUERY_STATUS": "44"}]:
            with self.subTest(env=env):
                result = self.run_script("deploy.sh", "gateway", env=env)
                self.assertNotEqual(result.returncode, 0)
                self.assertNotIn("[deploy] 完成", result.stdout)
        self.assert_success(self.run_script("dev-sync-core.sh", "once"))

    def test_visibility_readiness_is_part_of_remote_transaction(self):
        first, release = self.block("redeploy-visibility.sh", "frontend", phase="visibility-check")
        other = self.make_repo("other-source")
        self.assertEqual(self.run_script("dev-sync-core.sh", "once", repo=other).returncode, 75)
        release(); out, err = first.communicate(timeout=15)
        self.assertEqual(first.returncode, 0, out + err)
        result = self.run_script("redeploy-visibility.sh", "frontend", env={"VISIBILITY_STATUS": "7"})
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("健康检查超时", result.stderr)

    def test_invalid_inherited_descriptor_cannot_bypass_active_lock(self):
        first, release = self.block("dev-sync-core.sh", "once", phase="receive")
        fake = json.dumps({self.env["GAK_DEPLOY_LOCK_FILE"]: 99})
        result = self.run_script("swarm-redeploy.sh", "frontend", env={"GAK_DEPLOY_LOCK_FDS": fake})
        self.assertEqual(result.returncode, 75)
        release(); first.communicate(timeout=15)

    def test_relative_lock_configuration_is_rejected_before_work(self):
        result = self.run_script("swarm-redeploy.sh", "frontend", env={"GAK_DEPLOY_LOCK_FILE": "relative.lock"})
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(self.calls("docker"))
        helper = self.repo / "scripts/deploy-lock.py"
        result = subprocess.run([sys.executable, str(helper), "run", "local", str(self.repo),
                                 sys.executable, "-c", "print('UNEXPECTED_WORK')"],
                                cwd=self.repo, env={**self.env, "GAK_LOCAL_LOCK_DIR": "relative-locks"},
                                text=True, capture_output=True, timeout=5)
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn("UNEXPECTED_WORK", result.stdout)

    def test_relative_swarm_entry_point_reexecutes_correctly(self):
        result = subprocess.run([str(self.bin / "bash"), "scripts/swarm-redeploy.sh", "frontend"],
                                cwd=self.repo, env={**self.env, "MS": "./microservices"}, text=True, capture_output=True, timeout=20)
        self.assert_success(result)

    def test_remote_lock_inside_sync_target_is_rejected(self):
        real_rsync = shutil.which("rsync")
        self.assertIsNotNone(real_rsync)
        (self.bin / "rsync").unlink(); (self.bin / "rsync").symlink_to(real_rsync)
        source = self.base / "minimal-source"; source.mkdir()
        (source / "input.txt").write_text("must not be transferred")
        destination = self.base / "remote-source"; destination.mkdir()
        helper = self.repo / "scripts/deploy-lock.py"
        result = subprocess.run([sys.executable, str(helper), "sync", str(source), "fixture", str(destination)],
                                env={**self.env, "GAK_DEPLOY_LOCK_FILE": str(destination / ".deploy.lock")},
                                text=True, capture_output=True, timeout=15)
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("outside", result.stderr)
        self.assertFalse((destination / "input.txt").exists())

    def test_local_lock_inside_build_tree_is_rejected(self):
        result = self.run_script("fast-deploy.sh", "frontend", env={
            "GAK_LOCAL_LOCK_DIR": str(self.repo / "microservices/web/.bin/html")})
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertFalse(self.calls("npm"))
        self.assertFalse(self.calls("rsync"))

    def test_real_rsync_transfer_and_post_command_exit_status(self):
        real_rsync = shutil.which("rsync")
        self.assertIsNotNone(real_rsync, "rsync is required for the transport protocol regression")
        (self.bin / "rsync").unlink(); (self.bin / "rsync").symlink_to(real_rsync)
        destination = self.base / "remote-source"; destination.mkdir()
        source = self.base / "minimal-source"; source.mkdir()
        (source / "input.txt").write_text("transport fixture\n")
        helper = self.repo / "scripts/deploy-lock.py"
        # Quoted data must survive rsync's shell-argument boundary unchanged.
        argument = "space ' quote ; $(not-a-command)"
        for code in [0, 42]:
            command = [sys.executable, str(helper), "sync", str(source), "fixture", str(destination),
                       sys.executable, "-c", "import sys; print(repr(sys.argv[1])); sys.exit(int(sys.argv[2]))", argument, str(code)]
            result = subprocess.run(command, env=self.env, text=True, capture_output=True, timeout=20)
            self.assertEqual(result.returncode == 0, code == 0, result.stdout + result.stderr)
            self.assertIn(repr(argument), result.stderr)
            self.assertEqual((destination / "input.txt").read_text(), "transport fixture\n")

    def test_fast_deploy_allinone_core_builds_and_updates_core_stack(self):
        env = {"EXISTING": "gak_frontend\ngak-core_allinone-core", "EDGE_CERT_CURRENT_KEY_ID": "v1"}
        result = self.run_script("fast-deploy.sh", "allinone-core", env=env)
        self.assert_success(result)
        self.assertTrue((self.repo / "microservices/services/cmd/allinone/.bin/allinone").is_file())
        self.assertTrue((self.repo / "microservices/services/migrator/.bin/migrate").is_file())
        docker_builds = [row["args"] for row in self.calls("docker") if row["args"][:1] == ["build"]]
        self.assertEqual(len(docker_builds), 1)
        self.assertIn("services/Dockerfile.allinone", docker_builds[0])
        self.assertIn("MAIN_SRC=prebuilt", docker_builds[0])
        updates = [row["args"] for row in self.calls("docker") if row["args"][:2] == ["service", "update"]]
        self.assertEqual(len(updates), 1)
        self.assertEqual(updates[0][-1], "gak-core_allinone-core")
        self.assertIn("--no-resolve-image", updates[0])

    def test_allinone_mode_blocks_legacy_core_service_resurrection(self):
        env = {"EXISTING": "gak_frontend\ngak-core_allinone-core"}
        result = self.run_script("swarm-redeploy.sh", "auth-service", env=env)
        self.assertEqual(result.returncode, 2)
        self.assertIn("allinone-core", result.stderr)
        self.assertFalse([row for row in self.calls("docker") if row["args"][:2] == ["stack", "deploy"]])

    def test_allinone_mode_frontend_and_full_redeploy_skip_legacy_core(self):
        env = {"EXISTING": "gak_frontend\ngak-core_allinone-core", "EDGE_CERT_CURRENT_KEY_ID": "v1"}
        self.assert_success(self.run_script("swarm-redeploy.sh", "frontend", env=env))
        if self.log.exists():
            self.log.unlink()
        self.assert_success(self.run_script("swarm-redeploy.sh", env=env))
        compose_configs = [row["args"] for row in self.calls("docker") if row["args"][:1] == ["compose"] and "config" in row["args"]]
        gak_configs = [c for c in compose_configs if "docker-stack.yml" in c]
        self.assertEqual(len(gak_configs), 1)
        for legacy in ["auth-service", "identity-service", "system-service", "audit-service", "file-service", "monitor-service"]:
            self.assertNotIn(legacy, gak_configs[0])
        self.assertIn("ai-service", gak_configs[0])
        self.assertIn("frontend", gak_configs[0])


if __name__ == "__main__":
    unittest.main()
