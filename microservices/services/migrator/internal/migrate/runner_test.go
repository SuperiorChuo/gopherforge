package migrate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/go-admin-kit/services/migrator/internal/config"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestParseOptionsDefaultsToUp(t *testing.T) {
	opts, err := ParseOptions(nil)
	if err != nil {
		t.Fatalf("ParseOptions returned error: %v", err)
	}

	if opts.ConfigPath != "./configs/config.yaml" {
		t.Fatalf("ConfigPath = %q, want default config", opts.ConfigPath)
	}
	if opts.Dir != "./migrations" {
		t.Fatalf("Dir = %q, want default migrations dir", opts.Dir)
	}
	if opts.Command != "up" {
		t.Fatalf("Command = %q, want up", opts.Command)
	}
	if len(opts.Args) != 0 {
		t.Fatalf("Args = %v, want empty", opts.Args)
	}
}

func TestParseOptionsAcceptsFlagsAndCommandArgs(t *testing.T) {
	opts, err := ParseOptions([]string{
		"-config", "configs/test.yaml",
		"-dir", "db/migrations",
		"down-to", "202605200001",
	})
	if err != nil {
		t.Fatalf("ParseOptions returned error: %v", err)
	}

	if opts.ConfigPath != "configs/test.yaml" {
		t.Fatalf("ConfigPath = %q", opts.ConfigPath)
	}
	if opts.Dir != "db/migrations" {
		t.Fatalf("Dir = %q", opts.Dir)
	}
	if opts.Command != "down-to" {
		t.Fatalf("Command = %q", opts.Command)
	}
	if !reflect.DeepEqual(opts.Args, []string{"202605200001"}) {
		t.Fatalf("Args = %v", opts.Args)
	}
}

func TestParseOptionsRejectsUnknownCommand(t *testing.T) {
	_, err := ParseOptions([]string{"drop-everything"})
	if err == nil {
		t.Fatal("ParseOptions returned nil error for unknown command")
	}
	if !strings.Contains(err.Error(), "unsupported migration command") {
		t.Fatalf("error = %q, want unsupported command", err.Error())
	}
}

func TestParseOptionsAcceptsCreateCommand(t *testing.T) {
	opts, err := ParseOptions([]string{"create", "add_widgets", "sql"})
	if err != nil {
		t.Fatalf("ParseOptions returned error: %v", err)
	}

	if opts.Command != "create" {
		t.Fatalf("Command = %q, want create", opts.Command)
	}
	if !reflect.DeepEqual(opts.Args, []string{"add_widgets", "sql"}) {
		t.Fatalf("Args = %v", opts.Args)
	}
}

func TestDialectForDriver(t *testing.T) {
	for _, driver := range []string{"postgres", "pgx"} {
		dialect, err := DialectForDriver(driver)
		if err != nil {
			t.Fatalf("DialectForDriver(%q) returned error: %v", driver, err)
		}
		if dialect != "postgres" {
			t.Fatalf("dialect = %q, want postgres", dialect)
		}
	}

	if _, err := DialectForDriver("mysql"); err == nil {
		t.Fatal("DialectForDriver accepted unsupported driver")
	}
}

func TestSQLDriverName(t *testing.T) {
	for _, driver := range []string{"postgres", "pgx"} {
		if got := SQLDriverName(driver); got != "pgx" {
			t.Fatalf("SQLDriverName(%q) = %q, want pgx", driver, got)
		}
	}
}

func TestMigrationDSNAppendsConnectTimeout(t *testing.T) {
	cfg := config.DatabaseConfig{
		User:     "postgres",
		Password: "secret",
		Host:     "127.0.0.1",
		Port:     5432,
		DBName:   "go_admin_kit",
		SSLMode:  "disable",
	}

	dsn := MigrationDSN(cfg)
	if !strings.Contains(dsn, "connect_timeout=10") {
		t.Fatalf("dsn = %q, want connect_timeout=10", dsn)
	}
	for _, want := range []string{"host=127.0.0.1", "port=5432", "user=postgres", "dbname=go_admin_kit", "sslmode=disable", "password=secret"} {
		if !strings.Contains(dsn, want) {
			t.Fatalf("dsn = %q, want %s", dsn, want)
		}
	}
}

func TestMigrationDSNAppendsLockTimeout(t *testing.T) {
	cfg := config.DatabaseConfig{
		User:     "postgres",
		Password: "secret",
		Host:     "127.0.0.1",
		Port:     5432,
		DBName:   "go_admin_kit",
		SSLMode:  "disable",
	}

	dsn := MigrationDSN(cfg)
	if !strings.Contains(dsn, "lock_timeout=5s") {
		t.Fatalf("dsn = %q, want lock_timeout=5s", dsn)
	}
	parsed, err := pgconn.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("pgconn.ParseConfig(%q) returned error: %v", dsn, err)
	}
	if got := parsed.RuntimeParams["lock_timeout"]; got != DefaultLockTimeout {
		t.Fatalf("RuntimeParams[lock_timeout] = %q, want %q", got, DefaultLockTimeout)
	}
}

type recordedExec struct {
	connID int
	query  string
}

type stubLockConnector struct {
	mu      sync.Mutex
	nextID  int
	execs   []recordedExec
	failSQL string
	failErr error
}

func (c *stubLockConnector) Connect(context.Context) (driver.Conn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	return &stubLockConn{id: c.nextID, connector: c}, nil
}

func (c *stubLockConnector) Driver() driver.Driver { return stubLockDriver{} }

func (c *stubLockConnector) record(connID int, query string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.execs = append(c.execs, recordedExec{connID: connID, query: query})
	if c.failSQL != "" && query == c.failSQL {
		return c.failErr
	}
	return nil
}

type stubLockDriver struct{}

func (stubLockDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("unused")
}

type stubLockConn struct {
	id        int
	connector *stubLockConnector
}

func (c *stubLockConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (c *stubLockConn) Close() error                        { return nil }
func (c *stubLockConn) Begin() (driver.Tx, error)           { return nil, errors.New("unused") }
func (c *stubLockConn) Ping(context.Context) error          { return nil }
func (c *stubLockConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	if err := c.connector.record(c.id, query); err != nil {
		return nil, err
	}
	return driver.RowsAffected(0), nil
}

func TestRunWithDBAcquiresAndReleasesAdvisoryLock(t *testing.T) {
	t.Run("success serializes on pinned connection and sets lock_timeout", func(t *testing.T) {
		conn := &stubLockConnector{}
		db := sql.OpenDB(conn)
		defer db.Close()

		gooseCalled := false
		err := runWithDB(context.Background(), db, Options{Dir: "./migrations", Command: "up"}, func(_ context.Context, command string, _ *sql.DB, _ string, _ ...string) error {
			gooseCalled = true
			if command != "up" {
				t.Fatalf("command = %q, want up", command)
			}
			// While goose runs, the advisory lock must already be held and not yet unlocked.
			conn.mu.Lock()
			defer conn.mu.Unlock()
			for _, rec := range conn.execs {
				if rec.query == advisoryUnlockSQL {
					t.Fatal("advisory lock was released before goose finished")
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("runWithDB returned error: %v", err)
		}
		if !gooseCalled {
			t.Fatal("expected goose runner to be called")
		}

		wantQueries := []string{
			clearLockTimeoutSQL,
			advisoryLockSQL,
			setLockTimeoutSQL,
			advisoryUnlockSQL,
		}
		if len(conn.execs) != len(wantQueries) {
			t.Fatalf("executed %d queries (%+v), want %d", len(conn.execs), conn.execs, len(wantQueries))
		}
		for i, want := range wantQueries {
			if conn.execs[i].query != want {
				t.Fatalf("query[%d] = %q, want %q", i, conn.execs[i].query, want)
			}
		}
		if conn.execs[1].connID != conn.execs[3].connID {
			t.Fatalf("advisory lock acquired on conn %d but unlocked on conn %d", conn.execs[1].connID, conn.execs[3].connID)
		}
		if conn.execs[2].connID == conn.execs[1].connID {
			t.Fatalf("setLockTimeout ran on pinned advisory lock conn %d instead of migration pool conn", conn.execs[2].connID)
		}
	})

	t.Run("releases advisory lock when migration fails", func(t *testing.T) {
		conn := &stubLockConnector{}
		db := sql.OpenDB(conn)
		defer db.Close()

		boom := errors.New("ddl syntax error")
		err := runWithDB(context.Background(), db, Options{Dir: "./migrations", Command: "up"}, func(context.Context, string, *sql.DB, string, ...string) error {
			return boom
		})
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v, want %v", err, boom)
		}
		if len(conn.execs) == 0 || conn.execs[len(conn.execs)-1].query != advisoryUnlockSQL {
			t.Fatalf("expected final query to release advisory lock, got %+v", conn.execs)
		}
	})

	t.Run("aborts before goose if advisory lock acquisition fails", func(t *testing.T) {
		lockErr := errors.New("lock failed")
		conn := &stubLockConnector{failSQL: advisoryLockSQL, failErr: lockErr}
		db := sql.OpenDB(conn)
		defer db.Close()

		gooseCalled := false
		err := runWithDB(context.Background(), db, Options{Dir: "./migrations", Command: "up"}, func(context.Context, string, *sql.DB, string, ...string) error {
			gooseCalled = true
			return nil
		})
		if !errors.Is(err, lockErr) {
			t.Fatalf("error = %v, want %v", err, lockErr)
		}
		if gooseCalled {
			t.Fatal("goose runner must not execute when advisory lock fails")
		}
	})
}

func TestEnsureDSNParamDoesNotDuplicateExistingKey(t *testing.T) {
	input := "host=127.0.0.1 port=5432 user=postgres dbname=go_admin_kit sslmode=disable connect_timeout=3"
	dsn := ensureDSNParam(input, "connect_timeout", "10")

	if strings.Count(dsn, "connect_timeout=") != 1 || !strings.Contains(dsn, "connect_timeout=3") {
		t.Fatalf("dsn = %q, want existing connect_timeout preserved", dsn)
	}
}

func TestRunCreateWritesSQLMigrationWithoutDatabaseConfig(t *testing.T) {
	dir := t.TempDir()
	err := Run(context.Background(), Options{
		ConfigPath: filepath.Join(dir, "missing.yaml"),
		Dir:        dir,
		Command:    "create",
		Args:       []string{"add_widgets", "sql"},
	})
	if err != nil {
		t.Fatalf("Run create returned error: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read temp migration dir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("created files = %d, want 1", len(entries))
	}

	name := entries[0].Name()
	if !strings.Contains(name, "add_widgets") || !strings.HasSuffix(name, ".sql") {
		t.Fatalf("created migration name = %q", name)
	}

	content, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("read created migration: %v", err)
	}
	if !strings.Contains(string(content), "-- +goose Up") || !strings.Contains(string(content), "-- +goose Down") {
		t.Fatalf("created migration missing goose sections:\n%s", string(content))
	}
}

func TestBaselineMigrationsUpAreNonDestructive(t *testing.T) {
	schemaFiles := []string{
		"../../../monitor/migrations/000001_init_core_schema.sql",
		"../../../monitor/migrations/000002_init_audit_monitor_schema.sql",
		"../../../monitor/migrations/000003_init_ai_agent_schema.sql",
	}
	for _, path := range schemaFiles {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read baseline migration %s: %v", path, err)
		}
		parts := strings.Split(string(content), "-- +goose Down")
		if len(parts) != 2 {
			t.Fatalf("%s should have one Down section, got %d sections", path, len(parts))
		}
		up := strings.ToUpper(parts[0])
		if strings.Contains(up, "DROP TABLE") {
			t.Fatalf("%s Up section must not drop tables", path)
		}
		if !strings.Contains(up, "CREATE TABLE IF NOT EXISTS") {
			t.Fatalf("%s Up section should create tables idempotently", path)
		}
	}

	seedContent, err := os.ReadFile("../../../monitor/migrations/000004_init_seed_data.sql")
	if err != nil {
		t.Fatalf("read seed migration: %v", err)
	}
	seedParts := strings.Split(string(seedContent), "-- +goose Down")
	if len(seedParts) != 2 {
		t.Fatalf("seed migration should have one Down section, got %d sections", len(seedParts))
	}
	if !strings.Contains(strings.ToUpper(seedParts[0]), "ON CONFLICT DO NOTHING") {
		t.Fatal("seed migration Up section should seed rows idempotently")
	}
}

func TestBaselineMigrationsDownDropEveryCreatedTable(t *testing.T) {
	schemaFiles := []string{
		"../../../monitor/migrations/000001_init_core_schema.sql",
		"../../../monitor/migrations/000002_init_audit_monitor_schema.sql",
		"../../../monitor/migrations/000003_init_ai_agent_schema.sql",
	}
	createRe := regexp.MustCompile(`CREATE TABLE IF NOT EXISTS ([A-Za-z0-9_.]+)`)
	dropRe := regexp.MustCompile(`DROP TABLE IF EXISTS ([A-Za-z0-9_.]+)`)

	for _, path := range schemaFiles {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read baseline migration %s: %v", path, err)
		}
		parts := strings.Split(string(content), "-- +goose Down")
		if len(parts) != 2 {
			t.Fatalf("%s should have one Down section, got %d sections", path, len(parts))
		}

		created := createRe.FindAllStringSubmatch(parts[0], -1)
		if len(created) == 0 {
			t.Fatalf("%s creates no tables", path)
		}
		droppedMatches := dropRe.FindAllStringSubmatch(parts[1], -1)
		dropped := make(map[string]struct{}, len(droppedMatches))
		for _, match := range droppedMatches {
			dropped[match[1]] = struct{}{}
		}

		for _, match := range created {
			table := match[1]
			if _, ok := dropped[table]; !ok {
				t.Fatalf("%s Down section does not drop table %q", path, table)
			}
		}
	}
}

func TestCoreSchemaBaselineIncludesSecurityAndOAuthContracts(t *testing.T) {
	content, err := os.ReadFile("../../../monitor/migrations/000001_init_core_schema.sql")
	if err != nil {
		t.Fatalf("read core schema baseline: %v", err)
	}
	sql := strings.ToLower(string(content))
	for _, want := range []string{
		"create table if not exists public.password_history",
		"create table if not exists public.totp_recovery_codes",
		"create table if not exists public.console_routes",
		"create table if not exists public.console_sessions",
		"create table if not exists public.system_settings",
		"uk_oauth_bindings_user_provider",
		"create schema if not exists audit_svc",
		"create schema if not exists monitor_svc",
		"create schema if not exists notify_svc",
		"create schema if not exists ai_svc",
		"create schema if not exists bpm_svc",
		"create schema if not exists cc_svc",
		"create schema if not exists im_svc",
		"create schema if not exists ticket_svc",
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("core schema baseline missing %q", want)
		}
	}
}

func TestSeedDataBaselineIncludesCoreRoutesAndPermissions(t *testing.T) {
	content, err := os.ReadFile("../../../monitor/migrations/000004_init_seed_data.sql")
	if err != nil {
		t.Fatalf("read seed migration: %v", err)
	}
	sql := strings.ToLower(string(content))
	for _, want := range []string{
		"system:setting:list",
		"system:setting:update",
		"system:setting:delete",
		"system:security:list",
		"/api/v1/system-settings",
		"/system/setting",
		"system/setting/index",
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("seed migration missing %q", want)
		}
	}
	for _, forbidden := range []string{"'crm:", "'mp:", "'pay:", "'visibility:", "'hermes:"} {
		if strings.Contains(sql, forbidden) {
			t.Fatalf("v2.0.0 seed migration must not contain removed domain %q", forbidden)
		}
	}
}
