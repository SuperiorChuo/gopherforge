package migrate

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/go-admin-kit/services/migrator/internal/config"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

const (
	DefaultConfigPath     = "./configs/config.yaml"
	DefaultDir            = "./migrations"
	DefaultLockTimeout    = "5s"
	advisoryUnlockTimeout = 5 * time.Second

	clearLockTimeoutSQL = "SET lock_timeout = '0'"
	setLockTimeoutSQL   = "SET lock_timeout = '5s'"
	advisoryLockSQL     = "SELECT pg_advisory_lock(hashtext('gopherforge_schema_migrations'))"
	advisoryUnlockSQL   = "SELECT pg_advisory_unlock(hashtext('gopherforge_schema_migrations'))"
)

type Options struct {
	ConfigPath string
	Dir        string
	Command    string
	Args       []string
}

func ParseOptions(args []string) (Options, error) {
	opts := Options{
		ConfigPath: DefaultConfigPath,
		Dir:        DefaultDir,
		Command:    "up",
	}

	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.ConfigPath, "config", opts.ConfigPath, "path to backend config yaml")
	fs.StringVar(&opts.Dir, "dir", opts.Dir, "path to goose migrations directory")
	if err := fs.Parse(args); err != nil {
		return opts, err
	}

	remaining := fs.Args()
	if len(remaining) > 0 {
		opts.Command = strings.ToLower(strings.TrimSpace(remaining[0]))
		opts.Args = remaining[1:]
	}
	if !isSupportedCommand(opts.Command) {
		return opts, fmt.Errorf("unsupported migration command %q; supported: %s", opts.Command, strings.Join(supportedCommands(), ", "))
	}
	return opts, nil
}

func Run(ctx context.Context, opts Options) error {
	if opts.Command == "create" {
		return runCreate(opts)
	}

	if err := config.LoadConfig(opts.ConfigPath); err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if err := config.Validate(); err != nil {
		return fmt.Errorf("validate config: %w", err)
	}

	return RunWithConfig(ctx, config.Cfg.Database, opts)
}

func runCreate(opts Options) error {
	if len(opts.Args) == 0 {
		return fmt.Errorf("create migration requires a name argument")
	}

	migrationType := "sql"
	if len(opts.Args) > 1 {
		migrationType = opts.Args[1]
	}
	if err := goose.Create(nil, opts.Dir, opts.Args[0], migrationType); err != nil {
		return fmt.Errorf("create migration: %w", err)
	}
	return nil
}

func RunWithConfig(ctx context.Context, dbCfg config.DatabaseConfig, opts Options) error {
	dialect, err := DialectForDriver(dbCfg.Driver)
	if err != nil {
		return err
	}
	if err := goose.SetDialect(dialect); err != nil {
		return fmt.Errorf("set goose dialect: %w", err)
	}

	db, err := sql.Open(SQLDriverName(dbCfg.Driver), MigrationDSN(dbCfg))
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()

	return runWithDB(ctx, db, opts, goose.RunContext)
}

type gooseRunnerFunc func(ctx context.Context, command string, db *sql.DB, dir string, args ...string) error

func runWithDB(ctx context.Context, db *sql.DB, opts Options, runGoose gooseRunnerFunc) (retErr error) {
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}

	releaseLock, err := acquireAdvisoryLock(ctx, db)
	if err != nil {
		return err
	}
	defer func() {
		if unlockErr := releaseLock(); unlockErr != nil && retErr == nil {
			retErr = unlockErr
		}
	}()

	if _, err := db.ExecContext(ctx, setLockTimeoutSQL); err != nil {
		return fmt.Errorf("set migration lock_timeout: %w", err)
	}
	if err := runGoose(ctx, opts.Command, db, opts.Dir, opts.Args...); err != nil {
		return fmt.Errorf("run migration %q: %w", opts.Command, err)
	}
	return nil
}

// acquireAdvisoryLock pins a dedicated session connection and holds a
// PostgreSQL advisory lock so concurrent migrator replicas serialize DDL runs.
func acquireAdvisoryLock(ctx context.Context, db *sql.DB) (func() error, error) {
	lockConn, err := db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("open advisory lock connection: %w", err)
	}

	// Clear lock_timeout on the dedicated lock-holder connection so waiting for
	// a peer migrator is governed by ctx rather than the 5s DDL lock_timeout.
	if _, err := lockConn.ExecContext(ctx, clearLockTimeoutSQL); err != nil {
		_ = lockConn.Close()
		return nil, fmt.Errorf("clear lock_timeout on advisory lock connection: %w", err)
	}
	if _, err := lockConn.ExecContext(ctx, advisoryLockSQL); err != nil {
		_ = lockConn.Close()
		return nil, fmt.Errorf("acquire migration advisory lock: %w", err)
	}

	return func() error {
		unlockCtx, cancel := context.WithTimeout(context.Background(), advisoryUnlockTimeout)
		defer cancel()
		_, unlockErr := lockConn.ExecContext(unlockCtx, advisoryUnlockSQL)
		closeErr := lockConn.Close()
		if unlockErr != nil {
			return fmt.Errorf("release migration advisory lock: %w", unlockErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close advisory lock connection: %w", closeErr)
		}
		return nil
	}, nil
}

func DialectForDriver(driver string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(driver)) {
	case "postgres", "pgx":
		return "postgres", nil
	default:
		return "", fmt.Errorf("unsupported database driver %q for migrations", driver)
	}
}

// SQLDriverName maps the configured driver to the registered database/sql driver.
func SQLDriverName(driver string) string {
	switch strings.ToLower(strings.TrimSpace(driver)) {
	case "postgres", "pgx":
		return "pgx"
	default:
		return driver
	}
}

func MigrationDSN(cfg config.DatabaseConfig) string {
	dsn := ensureDSNParam(cfg.GetDSN(), "connect_timeout", "10")
	return ensureDSNParam(dsn, "lock_timeout", DefaultLockTimeout)
}

// ensureDSNParam appends a keyword/value pair to a libpq-style DSN if absent.
func ensureDSNParam(dsn, key, value string) string {
	if strings.Contains(dsn, key+"=") {
		return dsn
	}
	return dsn + " " + key + "=" + value
}

func isSupportedCommand(command string) bool {
	for _, supported := range supportedCommands() {
		if command == supported {
			return true
		}
	}
	return false
}

func supportedCommands() []string {
	return []string{
		"up",
		"up-by-one",
		"up-to",
		"down",
		"down-to",
		"redo",
		"reset",
		"status",
		"version",
		"create",
	}
}
