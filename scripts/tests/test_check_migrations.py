"""scripts/check-migrations.py 的正负控单元测试。"""

import importlib.util
from pathlib import Path
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("check_migrations", ROOT / "scripts/check-migrations.py")
MOD = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(MOD)


class CheckMigrationsTests(unittest.TestCase):
    def test_live_repository_migrations_pass(self):
        mig_dir = ROOT / "microservices/services/monitor/migrations"
        self.assertEqual(MOD.check_migrations_dir(mig_dir), [])

    def test_valid_schema_qualified_business_table_passes(self):
        with tempfile.TemporaryDirectory() as tmp:
            d = Path(tmp)
            (d / "000005_add_ticket_notes.sql").write_text(
                "-- +goose Up\n"
                "-- CREATE TABLE ticket_fake_in_comment (id int);\n"
                "CREATE TABLE IF NOT EXISTS ticket_svc.ticket_notes (\n"
                "  id BIGSERIAL PRIMARY KEY,\n"
                "  tenant_id BIGINT NOT NULL\n"
                ");\n"
                "CREATE INDEX IF NOT EXISTS idx_ticket_notes_tenant ON ticket_svc.ticket_notes (tenant_id, id);\n"
                "-- +goose Down\n"
                "DROP TABLE IF EXISTS ticket_svc.ticket_notes;\n",
                encoding="utf-8",
            )
            self.assertEqual(MOD.check_migrations_dir(d), [])

    def test_rejects_audit_blank_reason_default_and_missing_tenant_index(self):
        with tempfile.TemporaryDirectory() as tmp:
            d = Path(tmp)
            (d / "000005_bad_audit.sql").write_text(
                "-- +goose Up\n"
                "CREATE TABLE ai_svc.ai_kb_delete_audit (\n"
                "  id BIGSERIAL PRIMARY KEY,\n"
                "  tenant_id BIGINT NOT NULL,\n"
                "  reason TEXT NOT NULL DEFAULT ''\n"
                ");\n",
                encoding="utf-8",
            )
            errs = MOD.check_migrations_dir(d)
            self.assertTrue(any("DEFAULT ''" in e for e in errs), errs)
            self.assertTrue(any("tenant_id" in e and "索引" in e for e in errs), errs)

    def test_rejects_unqualified_and_public_business_tables(self):
        with tempfile.TemporaryDirectory() as tmp:
            d = Path(tmp)
            (d / "000005_bad_bare.sql").write_text(
                "-- +goose Up\nCREATE TABLE ticket_bad (id BIGSERIAL PRIMARY KEY);\n",
                encoding="utf-8",
            )
            (d / "000006_bad_public.sql").write_text(
                "-- +goose Up\nCREATE TABLE public.ai_bad (id BIGSERIAL PRIMARY KEY);\n",
                encoding="utf-8",
            )
            errs = MOD.check_migrations_dir(d)
            self.assertEqual(len(errs), 2, errs)
            self.assertTrue(any("ticket_svc.ticket_bad" in e for e in errs))
            self.assertTrue(any("ai_svc" in e and "public.ai_bad" in e for e in errs))

    def test_rejects_duplicate_version_and_missing_goose(self):
        with tempfile.TemporaryDirectory() as tmp:
            d = Path(tmp)
            (d / "000005_first.sql").write_text("-- +goose Up\nSELECT 1;\n", encoding="utf-8")
            (d / "000005_second.sql").write_text("SELECT 1;\n", encoding="utf-8")
            errs = MOD.check_migrations_dir(d)
            self.assertTrue(any("重复 000005" in e for e in errs), errs)
            self.assertTrue(any("+goose Up" in e for e in errs), errs)


if __name__ == "__main__":
    unittest.main()
