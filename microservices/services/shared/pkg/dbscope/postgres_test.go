package dbscope

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestInvalidModeDoesNotFallBack(t *testing.T) {
	t.Setenv("GAK_DB_SCOPE", "strcit")
	if _, err := Open(""); err == nil || err.Error() != "unknown GAK_DB_SCOPE \"strcit\"" {
		t.Fatalf("mode error: %v", err)
	}
}

func TestDefaultGORMConfigBoundedDefaults(t *testing.T) {
	t.Setenv("DB_PREPARE_STMT_MAX_SIZE", "")
	t.Setenv("DB_PREPARE_STMT_TTL", "")

	cfg := DefaultGORMConfig()
	if !cfg.PrepareStmt {
		t.Fatal("PrepareStmt = false, want true")
	}
	if cfg.PrepareStmtMaxSize != DefaultPrepareStmtMaxSize {
		t.Fatalf("PrepareStmtMaxSize = %d, want %d", cfg.PrepareStmtMaxSize, DefaultPrepareStmtMaxSize)
	}
	if cfg.PrepareStmtMaxSize != 256 {
		t.Fatalf("DefaultPrepareStmtMaxSize = %d, want 256", cfg.PrepareStmtMaxSize)
	}
	if cfg.PrepareStmtTTL != DefaultPrepareStmtTTL {
		t.Fatalf("PrepareStmtTTL = %v, want %v", cfg.PrepareStmtTTL, DefaultPrepareStmtTTL)
	}
	if cfg.PrepareStmtTTL != 15*time.Minute {
		t.Fatalf("DefaultPrepareStmtTTL = %v, want 15m", cfg.PrepareStmtTTL)
	}
}

func TestDefaultGORMConfigEnvOverrides(t *testing.T) {
	t.Setenv("DB_PREPARE_STMT_MAX_SIZE", "512")
	t.Setenv("DB_PREPARE_STMT_TTL", "5m")

	cfg := DefaultGORMConfig()
	if cfg.PrepareStmtMaxSize != 512 {
		t.Fatalf("PrepareStmtMaxSize = %d, want 512", cfg.PrepareStmtMaxSize)
	}
	if cfg.PrepareStmtTTL != 5*time.Minute {
		t.Fatalf("PrepareStmtTTL = %v, want 5m", cfg.PrepareStmtTTL)
	}
}

func TestDefaultGORMConfigInvalidEnvFallsBackToDefaults(t *testing.T) {
	cases := []struct {
		name    string
		maxSize string
		ttl     string
	}{
		{name: "zero", maxSize: "0", ttl: "0s"},
		{name: "negative", maxSize: "-10", ttl: "-5m"},
		{name: "non-numeric", maxSize: "abc", ttl: "not-a-duration"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DB_PREPARE_STMT_MAX_SIZE", tc.maxSize)
			t.Setenv("DB_PREPARE_STMT_TTL", tc.ttl)

			cfg := DefaultGORMConfig()
			if cfg.PrepareStmtMaxSize != DefaultPrepareStmtMaxSize {
				t.Fatalf("PrepareStmtMaxSize = %d, want %d", cfg.PrepareStmtMaxSize, DefaultPrepareStmtMaxSize)
			}
			if cfg.PrepareStmtTTL != DefaultPrepareStmtTTL {
				t.Fatalf("PrepareStmtTTL = %v, want %v", cfg.PrepareStmtTTL, DefaultPrepareStmtTTL)
			}
		})
	}
}

func TestDefaultGORMConfigEnforcesPreparedStmtLRUCap(t *testing.T) {
	t.Setenv("DB_PREPARE_STMT_MAX_SIZE", "2")
	t.Setenv("DB_PREPARE_STMT_TTL", "15m")

	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	cfg := DefaultGORMConfig()
	cfg.Logger = logger.Default.LogMode(logger.Silent)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), cfg)
	if err != nil {
		t.Fatalf("gorm.Open: %v", err)
	}
	cache, ok := db.Statement.ConnPool.(*gorm.PreparedStmtDB)
	if !ok {
		t.Fatal("expected PreparedStmtDB conn pool")
	}
	defer cache.Close()

	// Execute 3 distinct statements with max size 2 so statement 1 is evicted.
	for _, query := range []string{"SELECT 1", "SELECT 2", "SELECT 3"} {
		prep := mock.ExpectPrepare("^" + query + "$")
		prep.ExpectQuery().WillReturnRows(sqlmock.NewRows([]string{"v"}).AddRow(1))
	}
	// Re-executing statement 1 must prepare again after LRU eviction.
	mock.ExpectPrepare("^SELECT 1$").ExpectQuery().WillReturnRows(sqlmock.NewRows([]string{"v"}).AddRow(1))

	for _, query := range []string{"SELECT 1", "SELECT 2", "SELECT 3", "SELECT 1"} {
		var v int
		if err := db.Raw(query).Scan(&v).Error; err != nil {
			t.Fatalf("query %q: %v", query, err)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sqlmock expectations: %v", err)
	}
}

// Run only against a disposable database after migrations and runtime-roles.sql.
// Writes are rolled back. Pre-existing data is neither selected nor modified.
func TestPostgresReuseAndRawStatements(t *testing.T) {
	dsn := os.Getenv("GAK_TEST_TICKET_RUNTIME_DSN")
	if dsn == "" {
		t.Skip("requires a migrated scratch database and the ticket runtime login")
	}
	t.Setenv("GAK_DB_SCOPE", "strict")
	db, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	pool.SetMaxIdleConns(1)
	for _, id := range []uint64{501, 502, 0, 502, 501} {
		q := db
		if id != 0 {
			q = Tenant(db, id)
		}
		var actual string
		if err := q.Raw("SELECT current_setting('gak.scope',true)").Scan(&actual).Error; err != nil {
			t.Fatal(err)
		}
		expected := map[uint64]string{501: "501", 502: "502", 0: "deny"}[id]
		if actual != expected {
			t.Fatalf("scope %s, expected %s", actual, expected)
		}
	}
	if Tenant(Tenant(db, 501), 502).Error == nil {
		t.Fatal("conflicting tenant argument accepted")
	}
	tx := Tenant(db, 501).Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	const insert = "INSERT INTO ticket_svc.ticket_templates(tenant_id,name) VALUES (?,?)"
	if err := tx.Exec(insert, 501, "probe").Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.WithContext(tenant.WithContext(context.Background(), 502)).Exec("SELECT 1").Error; err == nil {
		t.Fatal("changed tenant inside transaction")
	}
	if err := Worker(tx).Exec("SELECT 1").Error; err == nil {
		t.Fatal("widened scope inside transaction")
	}
	var wrong int
	if err := tx.Raw("SELECT count(*) FROM ticket_svc.ticket_templates WHERE tenant_id <> 501").Scan(&wrong).Error; err != nil || wrong != 0 {
		t.Fatalf("raw read: %d %v", wrong, err)
	}
	if err := tx.Exec(insert, 502, "probe").Error; err == nil {
		t.Fatal("cross-tenant write accepted")
	}
	if err := tx.Rollback().Error; err != nil {
		t.Fatal(err)
	}
	var after string
	if err := Worker(db).Raw("SELECT current_setting('gak.scope',true)").Scan(&after).Error; err != nil || after != "worker" {
		t.Fatalf("worker reset: %q %v", after, err)
	}
	if err := Tenant(db, 501).Transaction(func(tx *gorm.DB) error {
		return tx.Raw("SELECT current_setting('gak.scope',true)").Scan(&after).Error
	}); err != nil || after != "501" {
		t.Fatalf("worker scope leaked: %q %v", after, err)
	}
}
