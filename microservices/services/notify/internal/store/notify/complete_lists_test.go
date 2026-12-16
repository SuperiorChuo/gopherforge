package store

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-admin-kit/services/internal/testdb"
	"github.com/go-admin-kit/services/notify/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
)

func TestCompleteSetTenantAndSystemTemplates(t *testing.T) {
	db := testdb.Open(t, &model.Template{})
	s := &Store{db: db}
	const count = fullread.BatchSize*2 + 1
	templates := make([]model.Template, 0, count*2)
	for i := 1; i <= count; i++ {
		templates = append(templates,
			model.Template{TenantID: 7, Code: fmt.Sprintf("t7_%d", i), TitleTpl: "title", BodyTpl: "body"},
			model.Template{TenantID: 1, Code: fmt.Sprintf("t1_%d", i), TitleTpl: "title", BodyTpl: "body"},
		)
	}
	if err := db.CreateInBatches(&templates, fullread.BatchSize).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Template{TenantID: 8, Code: "other", TitleTpl: "title", BodyTpl: "body"}).Error; err != nil {
		t.Fatal(err)
	}
	testdb.Batches(t, db, func() {
		got, err := s.ListTemplates(7)
		if err != nil || len(got) != count {
			t.Fatalf("templates=%d %v", len(got), err)
		}
		var prevID uint64
		for i, row := range got {
			if row.TenantID != 7 || row.ID <= prevID {
				t.Fatalf("template %d: %+v", i, row)
			}
			prevID = row.ID
		}
	})
	testdb.Batches(t, db, func() {
		got, err := s.ListTemplates(1)
		if err != nil || len(got) != count {
			t.Fatalf("system templates=%d %v", len(got), err)
		}
		for _, row := range got {
			if row.TenantID != 1 {
				t.Fatalf("system template leaked: %+v", row)
			}
		}
	})
	if got, err := s.ListTemplates(0); !errors.Is(err, dbscope.ErrTenantRequired) || len(got) != 0 {
		t.Fatalf("zero-tenant templates=%d err=%v, want ErrTenantRequired", len(got), err)
	}
	testdb.FailLater(t, db, func() {
		got, err := s.ListTemplates(7)
		if err == nil || got != nil {
			t.Fatalf("partial templates=%d err=%v", len(got), err)
		}
	})
}
