"""scripts/check-repo-guards.py 的正负控单元测试。"""

import importlib.util
from pathlib import Path
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("check_repo_guards", ROOT / "scripts/check-repo-guards.py")
MOD = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(MOD)


def make_fixture(root: Path) -> None:
    for svc in ("auth", "shared", "api", "migrator"):
        (root / "microservices/services" / svc).mkdir(parents=True)
    (root / "microservices/docker-stack.yml").write_text(
        "services:\n"
        "  auth-service:\n"
        "    deploy:\n"
        "      labels:\n"
        '        - "traefik.http.routers.auth.rule=PathPrefix(`/api/v1/auth`)"\n',
        encoding="utf-8",
    )
    (root / "microservices/docker-compose.yml").write_text(
        "services:\n"
        "  auth-service:\n"
        "    profiles:\n"
        "      - compose-fallback\n"
        "  frontend:\n"
        "    profiles:\n"
        "      - compose-fallback\n",
        encoding="utf-8",
    )
    css = root / "microservices/web/src/index.css"
    css.parent.mkdir(parents=True)
    css.write_text("body { margin: 0; }\n", encoding="utf-8")


class RepoGuardsTests(unittest.TestCase):
    def test_runtime_uploads_is_not_a_service_but_a_new_command_still_needs_routing(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_fixture(root)
            uploads = root / "microservices/services/uploads"
            uploads.mkdir()
            self.assertEqual(MOD.check_traefik_service_parity(root), [])
            (uploads / "cmd").mkdir()
            self.assertTrue(MOD.check_traefik_service_parity(root))

    def test_valid_fixture_passes(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_fixture(root)
            self.assertEqual(MOD.run_all_checks(root), [])

    def test_rejects_service_missing_traefik_router(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_fixture(root)
            (root / "microservices/services/billing").mkdir(parents=True)
            errs = MOD.check_traefik_service_parity(root)
            self.assertTrue(any("billing-service" in e for e in errs), errs)
            self.assertTrue(any("routers.billing.rule" in e for e in errs), errs)

    def test_rejects_ungated_compose_app_service(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_fixture(root)
            (root / "microservices/docker-compose.yml").write_text(
                "services:\n  auth-service:\n    image: auth:latest\n",
                encoding="utf-8",
            )
            errs = MOD.check_compose_fallback_profiles(root)
            self.assertTrue(any("auth-service" in e for e in errs), errs)

    def test_rejects_bloated_index_css(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_fixture(root)
            (root / "microservices/web/src/index.css").write_text("/* line */\n" * 501, encoding="utf-8")
            errs = MOD.check_index_css_ratchet(root)
            self.assertEqual(len(errs), 1)
            self.assertIn("501", errs[0])

    def test_rejects_stale_retired_repo_instructions(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_fixture(root)
            (root / "docs").mkdir(parents=True)
            (root / "docs/PRODUCT_LINES.md").write_text(
                "单体工作目录在 ../go-admin-kit-monolith\n",
                encoding="utf-8",
            )
            errs = MOD.check_no_stale_retired_refs(root)
            self.assertEqual(len(errs), 1)
            self.assertIn("PRODUCT_LINES.md:1", errs[0])


if __name__ == "__main__":
    unittest.main()
