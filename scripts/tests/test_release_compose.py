"""Contracts for the documented complete-product Compose fallback."""
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SCHEMAS = {
    "ai": "ai_svc", "im": "im_svc", "monitor": "monitor_svc",
    "audit": "audit_svc", "cc": "cc_svc", "ticket": "ticket_svc",
    "notify": "notify_svc", "bpm": "bpm_svc",
}
IDENTITY_CLIENTS = ("ai", "notify", "bpm")
IM_VISITOR_PREFIXES = (
    "/api/v1/im/visitor", "/api/v1/im/conversations",
    "/api/v1/im/widget", "/api/v1/im/attachments",
)


def environment(source, service):
    blocks = re.findall(
        rf"^  {re.escape(service)}-service:\n(.*?)(?=^  \S|\Z)",
        source, re.M | re.S,
    )
    if len(blocks) != 1:
        raise AssertionError(f"expected one service block: {service}")
    maps = re.findall(r"^    environment:\n((?:^      .*\n|^\s*\n)*)", blocks[0], re.M)
    if len(maps) != 1:
        raise AssertionError(f"expected one environment map: {service}")
    pairs = re.findall(r"^      ([A-Z][A-Z0-9_]*):\s*([^\n]*)$", maps[0], re.M)
    if len(dict(pairs)) != len(pairs):
        raise AssertionError(f"duplicate environment key: {service}")
    return dict(pairs)


class ComposeRuntimeContracts(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.compose = (ROOT / "microservices/docker-compose.yml").read_text()
        cls.stack = (ROOT / "microservices/docker-stack.yml").read_text()

    def test_schema_paths_resolve_migrated_tables_in_both_deployment_modes(self):
        for name, schema in SCHEMAS.items():
            for mode, source in (("compose", self.compose), ("stack", self.stack)):
                with self.subTest(service=name, mode=mode):
                    self.assertEqual(environment(source, name).get("DB_SEARCH_PATH"), f"{schema},public")

    def test_identity_owner_and_clients_share_explicit_internal_credential(self):
        for mode, source in (("compose", self.compose), ("stack", self.stack)):
            for name in ("identity", *IDENTITY_CLIENTS):
                with self.subTest(service=name, mode=mode):
                    env = environment(source, name)
                    self.assertEqual(env.get("INTERNAL_TOKEN"), "${INTERNAL_TOKEN:-}")
                    if name != "identity":
                        self.assertEqual(env.get("IDENTITY_API_BASE"), "http://go-admin-kit-identity:8083")

    def test_audit_delivery_has_event_bus_and_authenticated_notify(self):
        expected = {
            ("audit", "NOTIFY_API_BASE"): "${NOTIFY_API_BASE:-http://go-admin-kit-notify:8095}",
            ("audit", "NOTIFY_INTERNAL_TOKEN"): "${NOTIFY_INTERNAL_TOKEN:-}",
            ("notify", "NOTIFY_INTERNAL_TOKEN"): "${NOTIFY_INTERNAL_TOKEN:-}",
            ("audit", "NATS_URL"): "nats://go-admin-kit-nats:4222",
        }
        for mode, source in (("compose", self.compose), ("stack", self.stack)):
            for (service, key), value in expected.items():
                with self.subTest(mode=mode, service=service, key=key):
                    self.assertEqual(environment(source, service).get(key), value)

    def test_im_backend_router_leaves_management_routes_to_frontend(self):
        permissions = (ROOT / "microservices/web/src/router/route-permissions.ts").read_text()
        admin_paths = re.findall(r"^\s*'(/im/[^']+)':", permissions, re.M)
        self.assertIn("/im/sites", admin_paths)
        backend_paths = (
            "/api/v1/im/health/live", "/api/v1/im/admin/sites", "/api/v1/im/visitor/session",
            "/im/ws", "/im/visitor", "/im/visitor/static", "/im/visitor/static/main.js",
            "/im/widget", "/im/widget/widget.js", "/im/uploads", "/im/uploads/file.jpg",
        )
        for mode, source in (("compose", self.compose), ("stack", self.stack)):
            blocks = re.findall(r"^  im-service:\n(.*?)(?=^  \S|\Z)", source, re.M | re.S)
            self.assertEqual(len(blocks), 1)
            rules = re.findall(r"^ +traefik\.http\.routers\.im\.rule: ([^\n]+)$", blocks[0], re.M)
            self.assertEqual(len(rules), 1)
            terms = []
            for term in rules[0].strip("\"'").split(" || "):
                match = re.fullmatch(r"(Path|PathPrefix)\(`([^`]+)`\)", term)
                self.assertIsNotNone(match, term)
                terms.append(match.groups())

            def matches(path):
                return any(path == value if kind == "Path" else path.startswith(value)
                           for kind, value in terms)

            for path in backend_paths:
                with self.subTest(mode=mode, backend=path):
                    self.assertTrue(matches(path))
            for path in (*admin_paths, "/im/widget-settings", "/im/visitor-admin", "/im/ws-debug", "/im/uploads-manager"):
                with self.subTest(mode=mode, frontend=path):
                    self.assertFalse(matches(path))

    def test_im_visitor_router_skips_access_token_but_strips_client_identity(self):
        for mode, source in (("compose", self.compose), ("stack", self.stack)):
            blocks = re.findall(r"^  im-service:\n(.*?)(?=^  \S|\Z)", source, re.M | re.S)
            self.assertEqual(len(blocks), 1)
            rules = re.findall(r"^ +traefik\.http\.routers\.im-open\.rule: ([^\n]+)$", blocks[0], re.M)
            self.assertEqual(len(rules), 1)
            terms = []
            for term in rules[0].strip("\"'").split(" || "):
                match = re.fullmatch(r"(Path|PathPrefix)\(`([^`]+)`\)", term)
                self.assertIsNotNone(match, term)
                terms.append(match.groups())
            priorities = re.findall(
                r"^ +traefik\.http\.routers\.im-open\.priority: ['\"]?(\d+)['\"]?$", blocks[0], re.M)
            self.assertEqual(len(priorities), 1)
            self.assertGreater(int(priorities[0]), 100)
            middlewares = re.findall(
                r"^ +traefik\.http\.routers\.im-open\.middlewares: ([^\n]+)$", blocks[0], re.M)
            self.assertEqual(middlewares, ["auth-sanitize@docker" if mode == "stack" else "auth-sanitize"])
            main_middlewares = re.findall(
                r"^ +traefik\.http\.routers\.im\.middlewares: ([^\n]+)$", blocks[0], re.M)
            self.assertEqual(main_middlewares, ["auth-chain@docker" if mode == "stack" else "auth-chain"])

            def matches(path):
                return any(path == value if kind == "Path" else path.startswith(value)
                           for kind, value in terms)

            for prefix in IM_VISITOR_PREFIXES:
                with self.subTest(mode=mode, visitor=prefix):
                    self.assertTrue(matches(prefix))
                    self.assertTrue(matches(prefix + "/item"))
            for path in ("/api/v1/im/agent/me", "/api/v1/im/admin/sites",
                         "/im/visitor", "/api/v1/imx/conversations", "/api/v1/other"):
                with self.subTest(mode=mode, protected=path):
                    self.assertFalse(matches(path))

    def test_im_service_verifies_agent_tokens_with_their_owner(self):
        for mode, source in (("compose", self.compose), ("stack", self.stack)):
            with self.subTest(mode=mode):
                self.assertEqual(
                    environment(source, "im").get("AUTH_API_BASE"),
                    "${AUTH_API_BASE:-http://go-admin-kit-auth:8082}",
                )

    def test_cc_open_router_strips_client_identity_and_wires_auth_env(self):
        expected_env = {
            "AUTH_API_BASE": "${AUTH_API_BASE:-http://go-admin-kit-auth:8082}",
            "CC_CID_AUTH": "${CC_CID_AUTH:-}",
            "CC_WS_ALLOWED_ORIGINS": "${CC_WS_ALLOWED_ORIGINS:-}",
            "CC_SIP_DOMAIN": "${CC_SIP_DOMAIN:-}",
            "CC_SIP_WSS_URL": "${CC_SIP_WSS_URL:-}",
            "CC_ICE_SERVERS_JSON": "${CC_ICE_SERVERS_JSON:-}",
            "CC_AUTO_QC_ENABLED": "${CC_AUTO_QC_ENABLED:-false}",
            "CC_QC_LLM_URL": "${CC_QC_LLM_URL:-}",
            "CC_QC_LLM_API_KEY": "${CC_QC_LLM_API_KEY:-}",
            "CC_QC_LLM_MODEL": "${CC_QC_LLM_MODEL:-}",
            "CC_TRANSCRIBE_CONCURRENCY": "${CC_TRANSCRIBE_CONCURRENCY:-1}",
            "AI_API_BASE": "${AI_API_BASE:-http://ai-service:8087}",
            "AI_INTERNAL_TOKEN": "${AI_INTERNAL_TOKEN:-}",
        }
        for mode, source in (("compose", self.compose), ("stack", self.stack)):
            with self.subTest(mode=mode):
                blocks = re.findall(r"^  cc-service:\n(.*?)(?=^  \S|\Z)", source, re.M | re.S)
                self.assertEqual(len(blocks), 1)
                middlewares = re.findall(
                    r"^ +traefik\.http\.routers\.cc-open\.middlewares: ([^\n]+)$", blocks[0], re.M)
                self.assertEqual(middlewares, ["auth-sanitize@docker" if mode == "stack" else "auth-sanitize"])
                env = environment(source, "cc")
                for key, value in expected_env.items():
                    with self.subTest(mode=mode, key=key):
                        self.assertEqual(env.get(key), value)


if __name__ == "__main__":
    unittest.main()
