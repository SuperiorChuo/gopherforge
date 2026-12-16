"""验证真实工作流调用链；只替代 Docker config，Go workspace 解析仍运行真工具。"""

from contextlib import redirect_stdout
import io
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import textwrap
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]


class WorkflowTests(unittest.TestCase):
    def test_release_requires_auth_regression_before_publishing(self):
        source = (ROOT / ".github/workflows/release.yml").read_text()
        web = source.split("  gate-web:\n", 1)[1].split("  gate-contract:\n", 1)[0]
        self.assertIn("ref: ${{ needs.meta.outputs.source_sha }}", web)
        self.assertIn("- run: npm test\n", web)
        self.assertIn("- run: GAK_ACCOUNT_PREVIEW=1 npm run test:account", web)
        self.assertNotIn("continue-on-error:", web)
        self.assertIn("- gate-web", source.split("  build-push:\n", 1)[1].split("    runs-on:", 1)[0])

    def test_release_matrix_runs_real_workspace_parser(self):
        source = (ROOT / ".github/workflows/release.yml").read_text()
        block = source.split("python3 - <<'PY' >> \"$GITHUB_OUTPUT\"", 1)[1].split("\n          PY", 1)[0]
        actual_run = subprocess.run

        def run(command, **kwargs):
            if command[:2] == ["docker", "compose"]:
                self.assertEqual(command[2:], ["--env-file", ".env.example", "config", "--format", "json"])
                # 与 Compose JSON 同形；独立 migrate 镜像与真实应用镜像都应保留，共享镜像仓库的别名自动去重。
                services = {
                    name: {"image": image, "build": {"context": str(ROOT / "microservices")}}
                    for name, image in [
                        ("monitor-service", "go-admin-kit-monitor-service:latest"),
                        ("ai-service", "go-admin-kit-ai-service:latest"),
                        ("migrate", "go-admin-kit-migrate:latest"),
                        ("monitor-shadow", "go-admin-kit-monitor-service:latest"),
                    ]
                }
                return subprocess.CompletedProcess(command, 0, json.dumps({"services": services}))
            return actual_run(command, **kwargs)

        output = io.StringIO()
        previous = Path.cwd()
        try:
            os.chdir(ROOT)
            with patch("subprocess.run", side_effect=run), redirect_stdout(output):
                exec(compile(textwrap.dedent(block), "release-matrix", "exec"), {})
        finally:
            os.chdir(previous)
        entries = dict(line.split("=", 1) for line in output.getvalue().splitlines())
        self.assertEqual(json.loads(entries["modules"]), ["services", "tools/dbdoc"])
        images = json.loads(entries["services"])["include"]
        self.assertEqual({image["service"] for image in images}, {"monitor-service", "ai-service", "migrate", "allinone"})
        go_shards = json.loads(entries["go_shards"])["include"]
        service_shards = [row for row in go_shards if row["module"] == "services"]
        self.assertEqual(
            [row["name"] for row in service_shards],
            ["services/core", "services/platform", "services/ai-im", "services/biz"],
        )
        self.assertIn({"name": "tools/dbdoc", "module": "tools/dbdoc", "packages": "./..."}, go_shards)

        all_pkgs = set(
            actual_run(
                ["go", "list", "./..."],
                cwd=ROOT / "microservices/services",
                check=True,
                capture_output=True,
                text=True,
            ).stdout.splitlines()
        )
        covered: list[str] = []
        for shard in service_shards:
            patterns = shard["packages"].split()
            shard_pkgs = actual_run(
                ["go", "list", *patterns],
                cwd=ROOT / "microservices/services",
                check=True,
                capture_output=True,
                text=True,
            ).stdout.splitlines()
            self.assertTrue(shard_pkgs, shard["name"])
            covered.extend(shard_pkgs)
        self.assertEqual(len(covered), len(set(covered)), "duplicate Go packages across release shards")
        self.assertEqual(set(covered), all_pkgs)

    def test_security_matrix_runs_real_tracked_module_discovery(self):
        source = (ROOT / ".github/workflows/security-scan.yml").read_text()
        block = source.split("id: modules\n        run: |\n", 1)[1].split("\n  govulncheck:", 1)[0]
        with tempfile.TemporaryDirectory(prefix="security-matrix-") as tmp:
            output = Path(tmp) / "output"
            subprocess.run(["bash", "-c", textwrap.dedent(block)], cwd=ROOT,
                           env={**os.environ, "GITHUB_OUTPUT": str(output)}, check=True)
            name, value = output.read_text().strip().split("=", 1)
        self.assertEqual(name, "modules")
        self.assertEqual(json.loads(value), ["freeswitch-cc/control-api",
                                             "microservices/services", "microservices/tools/dbdoc"])
        self.assertIn("working-directory: ${{ matrix.module }}\n", source)
        self.assertIn("cache-dependency-path: ${{ matrix.module }}/go.*\n", source)
        self.assertIn("path: ${{ matrix.module }}/govulncheck.json\n", source)
        self.assertNotIn("microservices/${{ matrix.module }}", source)

    def test_security_matrix_discovery_failure_does_not_publish_output(self):
        source = (ROOT / ".github/workflows/security-scan.yml").read_text()
        block = source.split("id: modules\n        run: |\n", 1)[1].split("\n  govulncheck:", 1)[0]
        with tempfile.TemporaryDirectory(prefix="security-matrix-failure-") as tmp:
            root = Path(tmp)
            (root / "scripts").mkdir()
            (root / "scripts/scan-go-modules.py").write_bytes((ROOT / "scripts/scan-go-modules.py").read_bytes())
            subprocess.run(["git", "init", "-q", str(root)], check=True)
            output = root / "output"
            for missing in [False, True]:
                with self.subTest(missing_tracked_manifest=missing):
                    if missing:
                        (root / "go.mod").write_text("module example.com/missing\n")
                        subprocess.run(["git", "add", "go.mod"], cwd=root, check=True)
                        (root / "go.mod").unlink()
                    result = subprocess.run(["bash", "-c", textwrap.dedent(block)], cwd=root,
                                            env={**os.environ, "GITHUB_OUTPUT": str(output)},
                                            capture_output=True, text=True)
                    self.assertNotEqual(result.returncode, 0, result.stdout)
                    self.assertFalse(output.exists(), "失败不得发布空矩阵或部分矩阵")

    def test_fixed_cache_paths_exist(self):
        for name in ["ci", "release", "security-scan"]:
            source = (ROOT / f".github/workflows/{name}.yml").read_text()
            for path in re.findall(r"cache-dependency-path: ([^\n]+)", source):
                paths = [path]
                if "${{ matrix.module }}" in path:
                    script, flags = {
                        "ci": ("verify-ancillary-go.py", ["--matrix"]),
                        "security-scan": ("scan-go-modules.py", []),
                        "release": ("release-workspace.py", []),
                    }[name]
                    result = subprocess.run(["python3", "-B", str(ROOT / "scripts" / script), *flags],
                                            cwd=ROOT, check=True, capture_output=True, text=True)
                    modules = json.loads(result.stdout)
                    if name == "ci":
                        modules = sorted({row["module"] for row in modules["include"]})
                    paths = [path.replace("${{ matrix.module }}", module) for module in modules]
                elif "${{ matrix.directory }}" in path:
                    block = source.split("  npm-audit:\n", 1)[1]
                    directories = json.loads(re.search(r"^        directory: (\[[^\n]+\])$", block, re.M).group(1))
                    paths = [path.replace("${{ matrix.directory }}", directory) for directory in directories]
                for expanded in paths:
                    matches = [match for match in ROOT.glob(expanded) if match.is_file()]
                    self.assertTrue(matches, f"{name}: 不存在的依赖缓存路径 {expanded}")

    def test_missing_ancillary_cache_path_is_rejected(self):
        original_glob = Path.glob

        def missing_dbdoc(path, pattern):
            if path == ROOT and pattern == "microservices/tools/dbdoc/go.*":
                return iter(())
            return original_glob(path, pattern)

        with patch.object(Path, "glob", missing_dbdoc):
            with self.assertRaisesRegex(AssertionError, r"ci: .*microservices/tools/dbdoc/go\.\*"):
                self.test_fixed_cache_paths_exist()

    def test_dependabot_tracks_real_product_modules(self):
        source = (ROOT / ".github/dependabot.yml").read_text()
        block = source.split("package-ecosystem: gomod", 1)[1].split("schedule:", 1)[0]
        paths = set(re.findall(r"- /([^\n]+)", block))
        expected = {"microservices/services", "microservices/tools/dbdoc", "freeswitch-cc/control-api"}
        self.assertEqual(paths, expected)
        for path in paths:
            self.assertTrue((ROOT / path / "go.mod").is_file(), path)

        npm_block = source.split("package-ecosystem: npm", 1)[1].split("schedule:", 1)[0]
        npm_paths = set(re.findall(r"- /([^\n]+)", npm_block))
        self.assertEqual(npm_paths, {"microservices/web", "website"})
        for path in npm_paths:
            self.assertTrue((ROOT / path / "package-lock.json").is_file(), path)

        docker_block = source.split("package-ecosystem: docker", 1)[1].split("schedule:", 1)[0]
        docker_paths = set(re.findall(r"- /([^\n]+)", docker_block))
        self.assertIn("microservices/services", docker_paths)
        self.assertIn("microservices/services/migrator", docker_paths)
        self.assertIn("microservices/infra/minio", docker_paths)
        self.assertIn("microservices/web", docker_paths)
        for dead in ("microservices/services/auth", "microservices/services/ai", "microservices/services/ticket"):
            self.assertNotIn(dead, docker_paths)
        for path in docker_paths:
            self.assertTrue((ROOT / path / "Dockerfile").is_file(), path)

    def test_ci_workflow_concurrency_caching_and_migration_down_rehearsal(self):
        workflow = (ROOT / ".github/workflows/ci.yml").read_text()
        self.assertIn("group: ${{ github.workflow }}-${{ github.ref }}", workflow)
        self.assertIn("cancel-in-progress: ${{ github.ref != 'refs/heads/main' }}", workflow)
        for job in ("object-storage-integration", "go-integration"):
            block = re.search(r"(?ms)^  " + job + r":.*?(?=^  [\w-]+:|\Z)", workflow).group()
            self.assertIn("needs: go-mod-cache", block, job)
        frontend = workflow.split("  micro-frontend:", 1)[1].split("  integration:", 1)[0]
        self.assertIn("path: ~/.cache/ms-playwright", frontend)
        integration = workflow.split("  integration:", 1)[1].split("  e2e:", 1)[0]
        rehearsal = integration.split("name: Rehearse migrations in a separate disposable database", 1)[1].split(
            "name: Run API smoke", 1
        )[0]
        self.assertIn("go run ./cmd/migration-rehearsal", rehearsal)
        self.assertNotIn("-forward-only", rehearsal)

    def test_release_preflight_runs_hygiene_directly_without_git_hooks(self):
        script_src = (ROOT / "scripts/release-preflight.sh").read_text()
        self.assertNotIn("scripts/git-hooks/pre-push", script_src)
        self.assertIn("scripts/release-hygiene.py --revision HEAD", script_src)
        self.assertNotIn(">/dev/null 2>&1", script_src)

        with tempfile.TemporaryDirectory(prefix="preflight-public-") as tmp:
            repo = Path(tmp)
            subprocess.run(["git", "init", "-q"], cwd=repo, check=True)
            subprocess.run(["git", "config", "user.name", "Test"], cwd=repo, check=True)
            subprocess.run(["git", "config", "user.email", "test@example.invalid"], cwd=repo, check=True)
            (repo / "scripts").mkdir()
            (repo / "scripts/release-preflight.sh").write_bytes((ROOT / "scripts/release-preflight.sh").read_bytes())
            (repo / "scripts/release-hygiene.py").write_bytes((ROOT / "scripts/release-hygiene.py").read_bytes())
            (repo / "CHANGELOG.md").write_text("## [Unreleased]\n\n## [2.3.0] - 2026-12-15\n- Release\n")
            subprocess.run(["git", "add", "."], cwd=repo, check=True)
            subprocess.run(["git", "commit", "-qm", "clean release"], cwd=repo, check=True)

            ok_res = subprocess.run(
                ["bash", "scripts/release-preflight.sh", "v2.3.0"],
                cwd=repo,
                capture_output=True,
                text=True,
            )
            self.assertEqual(ok_res.returncode, 0, ok_res.stdout + ok_res.stderr)
            self.assertIn("卫生扫描干净", ok_res.stdout)

            # Negative case: internal reference must fail preflight even without scripts/git-hooks/.
            (repo / "README.md").write_text("See " + "AGENTS" + ".md for notes\n")
            subprocess.run(["git", "add", "README.md"], cwd=repo, check=True)
            subprocess.run(["git", "commit", "-qm", "leak internal ref"], cwd=repo, check=True)
            bad_res = subprocess.run(
                ["bash", "scripts/release-preflight.sh", "v2.3.0"],
                cwd=repo,
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(bad_res.returncode, 0)
            self.assertIn("internal-reference", bad_res.stdout + bad_res.stderr)

    def test_frontend_functional_demo_uses_supported_reduced_motion(self):
        config = (ROOT / "microservices/web/playwright.demo.config.ts").read_text()
        spec = (ROOT / "microservices/web/demo-e2e/entry.spec.ts").read_text()
        self.assertIn("contextOptions: { reducedMotion: 'reduce' }", config)
        self.assertIn("retries: 0", config)
        self.assertEqual(spec.count("toHaveCSS('animation-name', 'none')"), 2)
        self.assertNotIn("force: true", spec)
        self.assertIn("expect(backendRequests).toEqual([])", spec)

    def test_dev_only_agent_cases_run_in_the_component_lane(self):
        web = ROOT / "microservices/web"
        config = (web / "playwright.components.config.ts").read_text()
        self.assertIn("testDir: './component-e2e'", config)
        self.assertIn("webServer:", config)
        self.assertIn("testIgnore: ['agent-detail-race.spec.ts']", config)
        agent = (web / "playwright.agent.config.ts").read_text()
        self.assertIn("'**/component-e2e/agent-detail-race.spec.ts'", agent)
        self.assertIn("'**/e2e/agent-events.component.spec.ts'", agent)
        self.assertIn("retries: 0", agent)
        for name, count in [("agent-detail-race.spec.ts", 6), ("agent-run-stream.spec.ts", 2)]:
            self.assertFalse((web / "e2e" / name).exists(), name)
            source = (web / "component-e2e" / name).read_text()
            self.assertEqual(len(re.findall(r"^test\(", source, re.M)), count, name)
            self.assertNotIn("13201", source)
            self.assertNotIn("test.skip", source)
        workflow = (ROOT / ".github/workflows/ci.yml").read_text()
        frontend = workflow.split("  micro-frontend:", 1)[1].split("  integration:", 1)[0]
        self.assertIn("npm run test:components", frontend)
        agent_job = re.search(r"(?ms)^  agent-components:.*?(?=^  [\w-]+:|\Z)", workflow).group()
        self.assertIn("npm run test:agent-components", agent_job)

    def test_full_stack_e2e_retains_real_trace_output(self):
        workflow = (ROOT / ".github/workflows/ci.yml").read_text()
        e2e = workflow.split("  e2e:", 1)[1]
        artifact = e2e.split("name: Upload Playwright report", 1)[1]
        self.assertIn("if: always()", artifact)
        self.assertIn("microservices/web/test-results/", artifact)
        self.assertIn("microservices/web/playwright-report/", artifact)

    def test_stack_builds_bound_builder_parallelism(self):
        workflow = (ROOT / ".github/workflows/ci.yml").read_text()
        for job in ["integration", "e2e"]:
            with self.subTest(job=job):
                block = re.search(r"(?ms)^  " + job + r":.*?(?=^  [\w-]+:|\Z)", workflow).group()
                setup = block.split("- uses: docker/setup-buildx-action@v4", 1)[1].split("- name: Build all 12 backend images and frontend", 1)[0]
                self.assertIn("buildkitd-config-inline: |", setup)
                self.assertRegex(setup, r"\[worker\.oci\]\s+max-parallelism = 2")
                self.assertNotIn("continue-on-error", block)

    def test_ci_keeps_failure_diagnostics_without_bypassing_build(self):
        workflow = (ROOT / ".github/workflows/ci.yml").read_text()
        frontend = workflow.split("  micro-frontend:", 1)[1].split("  integration:", 1)[0]
        artifact = frontend.split("name: Preserve frontend failure diagnostics", 1)[1]
        self.assertIn("if: failure()", artifact)
        self.assertIn("actions/upload-artifact@v7", artifact)
        self.assertIn("path: microservices/web/test-results/", artifact)
        integration = workflow.split("  integration:", 1)[1].split("  e2e:", 1)[0]
        job_limit = int(re.search(r"^    timeout-minutes: (\d+)$", integration, re.M).group(1))
        build = integration.split("name: Build all 12 backend images and frontend", 1)[1].split("name: Start isolated dependencies, migrate, and deploy all Swarm services", 1)[0]
        build_limit = int(re.search(r"timeout-minutes: (\d+)", build).group(1))
        self.assertGreater(build_limit, 0)
        self.assertGreaterEqual(job_limit - build_limit, 5)
        self.assertNotIn("continue-on-error", integration)
        self.assertIn("name: Collect only this run's Swarm diagnostics\n        if: always()", integration)
        self.assertIn("name: Remove only this run's resources\n        if: always()", integration)
        self.assertIn("ci-swarm.mjs diagnostics --state", integration)
        self.assertIn("ci-swarm.mjs down --state", integration)
        self.assertIn("name: Preserve Swarm plan, image identities and diagnostics\n        if: always()", integration)
        self.assertIn("files: ${{ runner.temp }}/ci-swarm/bake.json", build)
        self.assertIn("targets: default", build)
        self.assertNotIn("docker compose --profile compose-fallback up", integration)

    def test_product_entrypoint_standalone_and_rejects_unknown_targets(self):
        # 没有任何本地治理目录的干净目录也能展示用法和拒绝错拼目标。
        source = (ROOT / "scripts/verify-product.sh").read_bytes()
        with tempfile.TemporaryDirectory(prefix="product-verify-") as tmp:
            script = Path(tmp) / "scripts/verify-product.sh"
            script.parent.mkdir()
            script.write_bytes(source)
            (script.parent / "release-workspace.py").write_bytes((ROOT / "scripts/release-workspace.py").read_bytes())
            result = subprocess.run(["bash", str(script), "--help"], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            result = subprocess.run(["bash", str(script), "typo"], capture_output=True, text=True)
            self.assertEqual(result.returncode, 2)
            self.assertNotIn("全绿", result.stdout)
            # 缺 workspace 必须在任何 Go build 之前退出，不得空循环后宣称成功。
            result = subprocess.run(["bash", str(script), "all-go"], capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertNotIn("全绿", result.stdout)


if __name__ == "__main__":
    unittest.main()
