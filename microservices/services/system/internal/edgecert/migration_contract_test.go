package edgecert

import (
	"os"
	"strings"
	"testing"
)

func TestEdgeCertLifecycleMigrationPersistsAndGuardsProviderRecoveryState(t *testing.T) {
	content, err := os.ReadFile("../../../monitor/migrations/000001_init_core_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := strings.ToLower(string(content))
	for _, contract := range []string{
		"create table if not exists public.edge_cert_tasks",
		"provider_order_uri text",
		"provider_cert_key_enc text",
		"coalesce(provider_order_uri, '') <> ''",
		"coalesce(provider_cert_key_enc, '') <> ''",
	} {
		if !strings.Contains(sql, contract) {
			t.Fatalf("edge certificate baseline migration is missing %q", contract)
		}
	}
}
