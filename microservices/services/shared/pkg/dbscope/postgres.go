// Package dbscope binds signed-in tenant context to PostgreSQL row policies.
package dbscope

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// Tenant preserves cancellation, and fails on disagreement with the authenticated tenant.
// Legacy stores carry tenant IDs as separate method arguments.
func Tenant(db *gorm.DB, id uint64) *gorm.DB {
	ctx := db.Statement.Context
	if active := tenant.FromContext(ctx); active != 0 && uint64(active) != id {
		failed := db.Session(&gorm.Session{Context: ctx})
		failed.AddError(errors.New("tenant argument conflicts with request"))
		return failed
	}
	return db.WithContext(tenant.WithContext(ctx, uint(id)))
}

// Worker explicitly opts in to cross-tenant work within this service's grants.
func Worker(db *gorm.DB) *gorm.DB {
	return db.WithContext(tenant.DisableScope(db.Statement.Context))
}

// DefaultPrepareStmtMaxSize and DefaultPrepareStmtTTL bound GORM's per-DB
// prepared statement LRU cache so dynamic SQL shapes cannot grow memory
// without limit. Both can be overridden via DB_PREPARE_STMT_MAX_SIZE and
// DB_PREPARE_STMT_TTL.
const (
	DefaultPrepareStmtMaxSize = 256
	DefaultPrepareStmtTTL     = 15 * time.Minute
)

// DefaultGORMConfig returns the standard GORM configuration with PrepareStmt
// enabled and bounded by PrepareStmtMaxSize and PrepareStmtTTL.
func DefaultGORMConfig() *gorm.Config {
	return &gorm.Config{
		PrepareStmt:        true,
		PrepareStmtMaxSize: envPrepareStmtMaxSize(),
		PrepareStmtTTL:     envPrepareStmtTTL(),
	}
}

func envPrepareStmtMaxSize() int {
	raw := strings.TrimSpace(os.Getenv("DB_PREPARE_STMT_MAX_SIZE"))
	if raw == "" {
		return DefaultPrepareStmtMaxSize
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return DefaultPrepareStmtMaxSize
	}
	return v
}

func envPrepareStmtTTL() time.Duration {
	raw := strings.TrimSpace(os.Getenv("DB_PREPARE_STMT_TTL"))
	if raw == "" {
		return DefaultPrepareStmtTTL
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return DefaultPrepareStmtTTL
	}
	return d
}

// Open preserves the original driver for development and migration. Strict mode
// gives unmarked calls no tenant rows. Mixed mode supports older worker/login
// paths in domains still being converted to explicit Worker calls.
func Open(dsn string) (*gorm.DB, error) {
	mode := os.Getenv("GAK_DB_SCOPE")
	opts := DefaultGORMConfig()
	switch mode {
	case "", "off":
		return gorm.Open(postgres.Open(dsn), opts)
	case "strict", "mixed":
	default:
		return nil, fmt.Errorf("unknown GAK_DB_SCOPE %q", mode)
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	pool := sql.OpenDB(connector{stdlib.GetConnector(*cfg), mode == "strict"})
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), opts)
	if err != nil {
		pool.Close()
		return nil, err
	}
	var privileged bool
	err = db.Raw(`SELECT r.rolsuper OR r.rolbypassrls OR current_user = pg_get_userbyid(d.datdba)
   OR left(current_user,7) <> 'gak_rt_' FROM pg_roles r, pg_database d
   WHERE r.rolname=current_user AND d.datname=current_database()`).Scan(&privileged).Error
	if err != nil || privileged {
		pool.Close()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("RLS requires a dedicated non-owner runtime role")
	}
	return db, nil
}

type connector struct {
	driver.Connector
	strict bool
}

func (c connector) Connect(ctx context.Context) (driver.Conn, error) {
	dc, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &conn{Conn: dc.(*stdlib.Conn), strict: c.strict}, nil
}

// database/sql serializes access to each physical connection. Bind before every
// execution entry point, including prepared statements on an already pinned
// sql.Conn. Do not rely on ResetSession: a new connection can be opened by the
// pool with a background context, and a transaction is only checked out once.
type conn struct {
	*stdlib.Conn
	strict bool
	scope  string
}

func (c *conn) bind(ctx context.Context) error {
	wanted := "deny"
	explicit := tenant.ScopeDisabled(ctx)
	id := tenant.FromContext(ctx)
	switch {
	case explicit:
		wanted = "worker"
	case id > 0:
		wanted = strconv.FormatUint(uint64(id), 10)
	case !c.strict:
		wanted = "worker"
	}
	pg := c.Conn.Conn()
	if pg.PgConn().TxStatus() != 'I' {
		// A transaction inherits the scope fixed by BeginTx. A context-less
		// callback can never widen it, nor may a different tenant enter it.
		if (explicit || id > 0) && wanted != c.scope {
			return errors.New("cannot change tenant inside a transaction")
		}
		return nil
	}
	if c.scope == wanted {
		return nil
	}
	c.scope = ""
	if _, err := pg.Exec(ctx, "SELECT set_config('gak.scope',$1,false)", wanted); err != nil {
		return err
	}
	c.scope = wanted
	return nil
}
func (c *conn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if err := c.bind(ctx); err != nil {
		return nil, err
	}
	return c.Conn.BeginTx(ctx, opts)
}
func (c *conn) Begin() (driver.Tx, error) { return c.BeginTx(context.Background(), driver.TxOptions{}) }
func (c *conn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if err := c.bind(ctx); err != nil {
		return nil, err
	}
	return c.Conn.ExecContext(ctx, q, args)
}
func (c *conn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if err := c.bind(ctx); err != nil {
		return nil, err
	}
	return c.Conn.QueryContext(ctx, q, args)
}
func (c *conn) PrepareContext(ctx context.Context, q string) (driver.Stmt, error) {
	s, err := c.Conn.PrepareContext(ctx, q)
	if err != nil {
		return nil, err
	}
	return &stmt{s.(*stdlib.Stmt), c}, nil
}
func (c *conn) Prepare(q string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), q)
}

type stmt struct {
	*stdlib.Stmt
	c *conn
}

func (s *stmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	if err := s.c.bind(ctx); err != nil {
		return nil, err
	}
	return s.Stmt.ExecContext(ctx, args)
}
func (s *stmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	if err := s.c.bind(ctx); err != nil {
		return nil, err
	}
	return s.Stmt.QueryContext(ctx, args)
}
func (s *stmt) Exec(args []driver.Value) (driver.Result, error) {
	if err := s.c.bind(context.Background()); err != nil {
		return nil, err
	}
	return s.Stmt.Exec(args)
}
func (s *stmt) Query(args []driver.Value) (driver.Rows, error) {
	if err := s.c.bind(context.Background()); err != nil {
		return nil, err
	}
	return s.Stmt.Query(args)
}
