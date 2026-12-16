package dbschema

import (
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestStartupModes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	for _, mode := range []string{"", "auto"} {
		t.Setenv("GAK_SCHEMA_MODE", mode)
		if ddl, err := StartupDDL(db); !ddl || err != nil {
			t.Fatal(mode, ddl, err)
		}
	}
	t.Setenv("GAK_SCHEMA_MODE", "verfy")
	if ddl, err := StartupDDL(db); ddl || err == nil {
		t.Fatal("invalid mode", ddl, err)
	}
	t.Setenv("GAK_SCHEMA_MODE", "verify")
	if ddl, err := StartupDDL(db); ddl || err == nil {
		t.Fatal("missing version table", ddl, err)
	}
	for _, stmt := range []string{"ATTACH DATABASE ':memory:' AS public", "CREATE TABLE public.goose_db_version(id INTEGER PRIMARY KEY,version_id INTEGER,is_applied BOOLEAN)", "INSERT INTO public.goose_db_version VALUES(1,92,true),(2,150,true)"} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	if ddl, err := StartupDDL(db); ddl || err == nil || !strings.Contains(err.Error(), "96") {
		t.Fatal("legacy version", ddl, err)
	}
	if err := db.Exec("INSERT INTO public.goose_db_version VALUES(3,?,true)", RequiredVersion).Error; err != nil {
		t.Fatal(err)
	}
	if ddl, err := StartupDDL(db); ddl || err != nil {
		t.Fatal("applied", ddl, err)
	}
	if err := db.Exec("INSERT INTO public.goose_db_version VALUES(4,?,false)", RequiredVersion).Error; err != nil {
		t.Fatal(err)
	}
	if ddl, err := StartupDDL(db); ddl || err == nil {
		t.Fatal("rolled back", ddl, err)
	}
}
