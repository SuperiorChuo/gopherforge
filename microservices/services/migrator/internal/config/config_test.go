package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	envsecret "github.com/go-admin-kit/services/shared/pkg/envsecret"
)

func TestLoadConfigAndEnvSecretOverrides(t *testing.T) {
	tmp := t.TempDir()
	origDir := envsecret.SecretsDir
	envsecret.SecretsDir = tmp
	t.Cleanup(func() { envsecret.SecretsDir = origDir })

	if err := os.WriteFile(filepath.Join(tmp, "db_password"), []byte("V9!kP2mX8qZ4#wL7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(tmp, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(`
app:
  env: development
database:
  driver: postgres
  host: 127.0.0.1
  port: 5432
  user: postgres
  password: change-me
  dbname: go_admin_kit
  sslmode: disable
`), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("APP_ENV", "production")
	t.Setenv("DB_HOST", "go-admin-kit-postgres")
	t.Setenv("DB_PORT", "15432")
	t.Setenv("DB_SEARCH_PATH", "public")

	if err := LoadConfig(cfgPath); err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if err := Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	dsn := Cfg.Database.GetDSN()
	for _, want := range []string{"host=go-admin-kit-postgres", "port=15432", "password=V9!kP2mX8qZ4#wL7", "search_path=public"} {
		if !strings.Contains(dsn, want) {
			t.Fatalf("GetDSN() = %q, missing %q", dsn, want)
		}
	}
}

func TestValidateRejectsWeakProductionDatabasePassword(t *testing.T) {
	Cfg = Config{
		App: AppCfg{Env: "production"},
		Database: DatabaseConfig{
			Driver:   "postgres",
			Host:     "db",
			Port:     5432,
			User:     "postgres",
			Password: "change-me",
			DBName:   "go_admin_kit",
		},
	}
	if err := Validate(); err == nil {
		t.Fatal("Validate() error = nil for weak production DB password")
	}
}
