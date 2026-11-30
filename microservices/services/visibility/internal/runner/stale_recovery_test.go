package runner

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-admin-kit/services/visibility/internal/model"
)

type zombieStore struct {
	*fakeStore
	zmu            sync.Mutex
	runningGeo     *model.GeoRun
	runningSerp    *model.SerpTask
	failGeoUpdate  error
	failSerpUpdate error
	geoFailUpdates []map[string]any
	serpFailUpdates []map[string]any
}

func newZombieStore() *zombieStore {
	return &zombieStore{fakeStore: newFakeStore()}
}

func (s *zombieStore) FindRunningGeoRun(uint64) (*model.GeoRun, error) {
	s.zmu.Lock()
	defer s.zmu.Unlock()
	if s.runningGeo != nil && s.runningGeo.Status == "running" {
		cp := *s.runningGeo
		return &cp, nil
	}
	return nil, nil
}

func (s *zombieStore) UpdateGeoRun(t, id uint64, u map[string]any) error {
	s.zmu.Lock()
	if u["status"] == "failed" {
		if s.failGeoUpdate != nil {
			err := s.failGeoUpdate
			s.zmu.Unlock()
			return err
		}
		s.geoFailUpdates = append(s.geoFailUpdates, u)
		if s.runningGeo != nil && s.runningGeo.ID == id {
			s.runningGeo.Status = "failed"
			if msg, ok := u["error"].(string); ok {
				s.runningGeo.Error = msg
			}
		}
	}
	s.zmu.Unlock()
	return s.fakeStore.UpdateGeoRun(t, id, u)
}

func (s *zombieStore) FindRunningSerpTask(uint64) (*model.SerpTask, error) {
	s.zmu.Lock()
	defer s.zmu.Unlock()
	if s.runningSerp != nil && s.runningSerp.Status == "running" {
		cp := *s.runningSerp
		return &cp, nil
	}
	return nil, nil
}

func (s *zombieStore) UpdateSerpTask(t, id uint64, u map[string]any) error {
	s.zmu.Lock()
	if u["status"] == "failed" {
		if s.failSerpUpdate != nil {
			err := s.failSerpUpdate
			s.zmu.Unlock()
			return err
		}
		s.serpFailUpdates = append(s.serpFailUpdates, u)
		if s.runningSerp != nil && s.runningSerp.ID == id {
			s.runningSerp.Status = "failed"
			if msg, ok := u["error"].(string); ok {
				s.runningSerp.Error = msg
			}
		}
	}
	s.zmu.Unlock()
	return s.fakeStore.UpdateSerpTask(t, id, u)
}

func TestGeoDoubleFailureSelfHealsOnNextSubmit(t *testing.T) {
	st := newZombieStore()
	run := &model.GeoRun{TenantID: 1, Status: "running", CreatedAt: time.Now()}
	if err := st.CreateGeoRun(run); err != nil {
		t.Fatal(err)
	}
	st.runningGeo = run
	st.failGeoUpdate = errors.New("db hiccup")

	r := New(st, AIConfig{}, nil, 1, nil)
	defer r.Shutdown()

	// Terminal failure write fails -> DB still shows running, but runner remembers run.ID.
	r.failGeoRun(1, run.ID, "create result: timeout")
	if run.Status != "running" {
		t.Fatalf("expected DB row to remain running during blip, got %q", run.Status)
	}

	// While DB is still failing recovery, submit must fail rather than create a duplicate running row.
	if _, _, err := r.SubmitGeoRun(1, 1, "stub", "", ""); err == nil {
		t.Fatal("expected error while stale recovery write still fails")
	}

	// Once DB recovers, next submit immediately transitions zombie run to failed and starts a new run.
	st.zmu.Lock()
	st.failGeoUpdate = nil
	st.zmu.Unlock()

	newRun, reused, err := r.SubmitGeoRun(1, 1, "stub", "", "")
	if err != nil || reused {
		t.Fatalf("expected fresh run after self-heal, got run=%+v reused=%v err=%v", newRun, reused, err)
	}
	if newRun.ID == run.ID {
		t.Fatalf("expected new run ID != %d", run.ID)
	}
	waitFor(t, 3*time.Second, func() bool { return st.runStatus(newRun.ID) == "done" })

	if st.runStatus(run.ID) != "failed" {
		t.Fatalf("zombie run status = %q, want failed", st.runStatus(run.ID))
	}
	if !strings.Contains(st.runningGeo.Error, "create result: timeout") {
		t.Fatalf("recovered error = %q, want original reason", st.runningGeo.Error)
	}
}

func TestGeoStaleThresholdRecoveryAndFreshReuse(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	st := newZombieStore()
	r := New(st, AIConfig{}, nil, 1, nil)
	r.now = func() time.Time { return now }
	r.SetStaleAfter(30 * time.Minute)
	defer r.Shutdown()

	// Fresh orphaned DB running row (e.g. rolling restart peer) must still be reused.
	fresh := &model.GeoRun{TenantID: 1, Status: "running", CreatedAt: now.Add(-5 * time.Minute)}
	if err := st.CreateGeoRun(fresh); err != nil {
		t.Fatal(err)
	}
	st.runningGeo = fresh

	got, reused, err := r.SubmitGeoRun(1, 1, "stub", "", "")
	if err != nil || !reused || got.ID != fresh.ID {
		t.Fatalf("expected fresh DB running row to be reused, got run=%+v reused=%v err=%v", got, reused, err)
	}

	// Once aged past staleAfter with no local active runner, submit auto-recovers it.
	now = now.Add(35 * time.Minute)
	newRun, reused, err := r.SubmitGeoRun(1, 1, "stub", "", "")
	if err != nil || reused || newRun.ID == fresh.ID {
		t.Fatalf("expected stale DB running row to auto-recover, got run=%+v reused=%v err=%v", newRun, reused, err)
	}
	waitFor(t, 3*time.Second, func() bool { return st.runStatus(newRun.ID) == "done" })
	if st.runStatus(fresh.ID) != "failed" {
		t.Fatalf("stale run status = %q, want failed", st.runStatus(fresh.ID))
	}
}

func TestSerpZombieRecoveryManualAndScheduled(t *testing.T) {
	for _, mode := range []string{"manual", "scheduled"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
			st := newZombieStore()
			st.trackingKeywords = true
			zombie := &model.SerpTask{ID: 99, TenantID: 1, Status: "running", CreatedAt: now.Add(-3 * time.Hour)}
			st.runningSerp = zombie

			r := New(st, AIConfig{}, nil, 1, nil)
			r.now = func() time.Time { return now }
			r.SetStaleAfter(2 * time.Hour)
			defer r.Shutdown()

			var (
				task   *model.SerpTask
				reused bool
				err    error
			)
			if mode == "manual" {
				task, reused, err = r.SubmitSerpTask(1, 1, 0, "manual")
			} else {
				task, reused, err = r.submitSerpSync(1)
			}
			if err != nil || reused || task == nil || task.ID == zombie.ID {
				t.Fatalf("mode=%s expected recovery and new task, got task=%+v reused=%v err=%v", mode, task, reused, err)
			}
			if zombie.Status != "failed" {
				t.Fatalf("mode=%s zombie status = %q, want failed", mode, zombie.Status)
			}
		})
	}
}
