#!/usr/bin/env python3
"""Contract tests for the enterprise Kubernetes Helm Chart (platform/deploy/helm/go-admin-kit)."""

from __future__ import annotations

from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[2]
CHART_DIR = ROOT / "platform/deploy/helm/go-admin-kit"
SERVICES_DIR = ROOT / "microservices/services"
NON_HTTP_DIRS = {"shared", "api", "migrator", "cmd", "internal", "uploads"}

REQUIRED_AUTH_HEADERS = (
    "X-Auth-User-ID",
    "X-Auth-Username",
    "X-Auth-Tenant-ID",
    "X-Auth-Platform-Admin",
    "X-Auth-Permissions",
    "X-Auth-Token-Type",
)


class HelmChartContractTest(unittest.TestCase):
    def test_chart_files_and_metadata_exist(self):
        for rel in (
            "Chart.yaml",
            "values.yaml",
            "values-prod.yaml",
            "templates/_helpers.tpl",
            "templates/configmap.yaml",
            "templates/secret.yaml",
            "templates/migrator-job.yaml",
            "templates/allinone-core.yaml",
            "templates/deployments.yaml",
            "templates/services.yaml",
            "templates/traefik-ingressroute.yaml",
            "templates/networkpolicy.yaml",
            "templates/hpa-pdb.yaml",
            "templates/servicemonitor.yaml",
            "templates/grpc-mtls.yaml",
        ):
            self.assertTrue((CHART_DIR / rel).is_file(), f"missing Helm chart file: {rel}")

        chart_yaml = (CHART_DIR / "Chart.yaml").read_text(encoding="utf-8")
        self.assertIn("apiVersion: v2", chart_yaml)
        self.assertIn("name: go-admin-kit", chart_yaml)

    def test_values_cover_all_http_microservices_and_ports(self):
        values_text = (CHART_DIR / "values.yaml").read_text(encoding="utf-8")
        http_services = sorted(
            p.name
            for p in SERVICES_DIR.iterdir()
            if p.is_dir() and not p.name.startswith(".") and p.name not in NON_HTTP_DIRS
        )
        self.assertEqual(len(http_services), 12)
        for svc in http_services:
            self.assertRegex(
                values_text,
                rf"(?m)^  {re.escape(svc)}:\s*$",
                f"values.yaml missing service definition for {svc}",
            )
            self.assertIn(f"dnsName: go-admin-kit-{svc}", values_text)

        # Compatibility DNS alias ai-service must be declared for im/cc/ticket/bpm default URLs.
        self.assertIn("aliasService: ai-service", values_text)

        # All 12 microservices now use leader.RunSingleton / Redis PubSub fanout / SKIP LOCKED
        # and must default to HA replicas >= 2 with PodDisruptionBudget enabled.
        for svc in http_services:
            m = re.search(rf"(?ms)^  {svc}:\n(.*?)(?=^  [a-z]+:|\Z)", values_text)
            self.assertIsNotNone(m, f"missing block for {svc}")
            block = m.group(1)
            self.assertIn("replicas: 2", block, f"{svc} should run at least 2 HA replicas by default")
            self.assertIn("singleLeaderLock: false", block, f"{svc} should unlock singleLeaderLock")
            self.assertIn("pdb:\n      enabled: true", block, f"{svc} should enable PodDisruptionBudget")

    def test_zero_trust_gateway_and_grpc_guards(self):
        ingress_tpl = (CHART_DIR / "templates/traefik-ingressroute.yaml").read_text(encoding="utf-8")
        self.assertIn("name: auth-sanitize", ingress_tpl)
        self.assertIn("name: auth-verify", ingress_tpl)
        self.assertIn("name: auth-chain", ingress_tpl)
        self.assertIn("name: internal-api-deny", ingress_tpl)
        for hdr in REQUIRED_AUTH_HEADERS:
            # Must appear in both auth-sanitize (strip) and auth-verify (forward response)
            self.assertGreaterEqual(
                ingress_tpl.count(hdr),
                2,
                f"header {hdr} must be present in both auth-sanitize and auth-verify",
            )

        # Migrator job must use dedicated -migrate image, never monitor-service.
        migrator_tpl = (CHART_DIR / "templates/migrator-job.yaml").read_text(encoding="utf-8")
        self.assertIn("-migrate:", migrator_tpl)
        self.assertNotIn("monitor-service", migrator_tpl)

        # NetworkPolicy must isolate internal gRPC ports (:9081-9087) from external ingress controller.
        netpol_tpl = (CHART_DIR / "templates/networkpolicy.yaml").read_text(encoding="utf-8")
        in_cluster_part, ingress_part = netpol_tpl.split("namespaceSelector:", 1)
        for grpc_port in ("9081", "9082", "9083", "9085", "9086", "9087"):
            self.assertIn(grpc_port, in_cluster_part)
            self.assertNotIn(grpc_port, ingress_part)

    def test_production_values_enforce_rls_and_verify_schema(self):
        prod_text = (CHART_DIR / "values-prod.yaml").read_text(encoding="utf-8")
        self.assertIn("appEnv: production", prod_text)
        self.assertIn("schemaMode: verify", prod_text)
        self.assertIn("grpcAuthRequired: true", prod_text)
        self.assertIn("enabled: true", prod_text)
        for strict_dom in ("core", "ai", "notify", "im", "cc", "bpm", "ticket"):
            self.assertRegex(
                prod_text,
                rf"{strict_dom}:\s*\{{[^}}]*scope:\s*strict\s*\}}",
                f"values-prod.yaml must enforce strict RLS scope for {strict_dom}",
            )

    def test_cert_manager_grpc_mtls_template_and_mounts(self):
        mtls_tpl = (CHART_DIR / "templates/grpc-mtls.yaml").read_text(encoding="utf-8")
        self.assertIn("apiVersion: cert-manager.io/v1", mtls_tpl)
        self.assertIn("kind: Certificate", mtls_tpl)
        self.assertIn("- server auth", mtls_tpl)
        self.assertIn("- client auth", mtls_tpl)
        self.assertIn("rotationPolicy: Always", mtls_tpl)
        self.assertIn("go-admin-kit-allinone", mtls_tpl)

        helpers_tpl = (CHART_DIR / "templates/_helpers.tpl").read_text(encoding="utf-8")
        for env_key in ("TLS_CERT_PATH", "TLS_KEY_PATH", "TLS_CA_PATH"):
            self.assertIn(env_key, helpers_tpl)

        cm_tpl = (CHART_DIR / "templates/configmap.yaml").read_text(encoding="utf-8")
        self.assertIn(".Values.security.grpcMtls.enabled", cm_tpl)
        for workload_tpl in ("templates/allinone-core.yaml", "templates/deployments.yaml"):
            text = (CHART_DIR / workload_tpl).read_text(encoding="utf-8")
            self.assertIn("gak.grpcTlsEnv", text)
            self.assertIn("gak.grpcTlsVolumeMount", text)
            self.assertIn("gak.grpcTlsVolume", text)


if __name__ == "__main__":
    unittest.main()
