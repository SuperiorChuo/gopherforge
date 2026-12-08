package system

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestAuditListMetadataQueries(t *testing.T) {
	for _, tc := range []struct {
		name, metadata  string
		summary, facets bool
	}{{"legacy", "", true, true}, {"full", "all", true, true}, {"filters", "facets", false, true}, {"pagination", "none", false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := newInjectedLogFileDAOTestDB(t)
			mock.ExpectQuery(`SELECT count\(\*\) FROM "audit_logs"`).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
			mock.ExpectQuery(`SELECT \* FROM "audit_logs".*LIMIT`).WillReturnRows(sqlmock.NewRows([]string{"id", "action"}).AddRow(7, "update"))
			if tc.summary {
				for _, col := range []string{"action", "target_type", "actor_id"} {
					mock.ExpectQuery(`SELECT COUNT\(DISTINCT\("` + col + `"\)\)`).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
				}
				mock.ExpectQuery(`SELECT action, COUNT\(\*\) as count`).WillReturnRows(sqlmock.NewRows([]string{"action", "count"}).AddRow("update", 1))
			}
			if tc.facets {
				for _, col := range []string{"action", "target_type", "actor_type"} {
					mock.ExpectQuery(`SELECT DISTINCT "` + col + `"`).WillReturnRows(sqlmock.NewRows([]string{col}).AddRow("value"))
				}
			}
			got, err := NewAuditLogDAO(db).ListLogsContext(context.Background(), AuditLogListQuery{Page: 1, PageSize: 10, Metadata: tc.metadata})
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Items) != 1 || got.Pagination.Total != 1 || (got.Summary != nil) != tc.summary || (got.Facets != nil) != tc.facets {
				t.Fatalf("unexpected audit page: %+v", got)
			}
		})
	}
}
