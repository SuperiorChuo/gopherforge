package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-admin-kit/services/bpm/internal/model"
	"gorm.io/gorm"
)

func TestMyInstancesCanceledAfterCount(t *testing.T) {
	router, server := newTestServer(t)
	const path = "/api/v1/bpm/instances/my"
	if w, _ := call(t, router, http.MethodGet, path, nil, asUser("1")); w.Code != http.StatusOK {
		t.Fatalf("list before cancellation returned HTTP %d", w.Code)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var counted, pageRead bool
	err := server.Store.DB().Callback().Query().After("gorm:query").Register("test:cancel_after_instance_count", func(tx *gorm.DB) {
		if tx.Statement.Table != (model.ProcessInstance{}).TableName() || tx.Error != nil {
			return
		}
		switch tx.Statement.Dest.(type) {
		case *int64:
			counted = true
			cancel()
		case *[]model.ProcessInstance:
			pageRead = true
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
	for name, value := range asUser("1") {
		req.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if !counted || pageRead || w.Code == http.StatusOK {
		t.Fatalf("cancel after count: counted=%t, page read=%t, HTTP %d", counted, pageRead, w.Code)
	}
}
