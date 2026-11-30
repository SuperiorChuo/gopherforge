package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	localmodel "github.com/go-admin-kit/services/monitor/internal/model"
	"gorm.io/gorm"
)

func TestReplayPairsOnlyAdjacentTransitions(t *testing.T) {
	db := testDB(t)
	if err := db.AutoMigrate(&localmodel.MonitorAlertEvent{}); err != nil {
		t.Fatal(err)
	}
	const metric = "gateway.service.error_percent"
	const target = "orders@swarm"
	now := time.Now().UTC().Add(-3 * time.Hour)
	insert := func(ruleID *uint, status, metric, target string, threshold float64, at time.Time) uint64 {
		t.Helper()
		event := localmodel.MonitorAlertEvent{RuleID: ruleID, RuleName: "same name", Metric: metric, Target: target,
			Status: status, Value: 4, Threshold: threshold, CreatedAt: at}
		if err := db.Create(&event).Error; err != nil {
			t.Fatal(err)
		}
		return event.ID
	}
	svc := NewService(db, nil, Config{}) // Prometheus unavailable; snapshots must survive.
	check := func(selected, firing, resolved uint64) {
		t.Helper()
		got, err := svc.AlertReplay(context.Background(), selected)
		if err != nil || got.Metric != metric || got.Trends != nil {
			t.Fatalf("event %d: %+v err=%v", selected, got, err)
		}
		idOf := func(marker *ReplayMarker) uint64 {
			if marker == nil {
				return 0
			}
			return marker.ID
		}
		if idOf(got.Firing) != firing || idOf(got.Resolved) != resolved {
			t.Fatalf("event %d: firing=%d resolved=%d", selected, idOf(got.Firing), idOf(got.Resolved))
		}
	}
	ruleID := uint(1)
	first := insert(&ruleID, "firing", metric, target, 3, now)
	second := insert(&ruleID, "firing", metric, target, 3, now.Add(time.Minute))
	restored := insert(&ruleID, "resolved", metric, target, 3, now.Add(2*time.Hour))
	check(first, first, 0)
	check(second, second, restored)
	check(restored, second, restored)
	got, err := svc.AlertReplay(context.Background(), second)
	if err != nil || got.Firing.Value != 4 || got.Firing.Threshold != 3 || got.Resolved.CreatedAt.Sub(got.Firing.CreatedAt) <= 30*time.Minute {
		t.Fatalf("snapshot or late recovery lost: %+v err=%v", got, err)
	}
	// The PostgreSQL migration atomically preserves the old ID on FK detachment.
	if err := db.Exec("UPDATE monitor_alert_events SET detached_rule_id=rule_id, rule_id=NULL WHERE rule_id=?", ruleID).Error; err != nil {
		t.Fatal(err)
	}
	check(first, first, 0)
	check(restored, second, restored)
	unknownFire := insert(nil, "firing", metric, target, 3, now)
	unknownResolved := insert(nil, "resolved", metric, target, 3, now.Add(time.Minute))
	check(unknownFire, unknownFire, 0)
	check(unknownResolved, 0, unknownResolved)
	for _, tc := range []struct {
		target    string
		threshold float64
	}{{"other@swarm", 3}, {target, 5}} {
		ruleID++
		f := insert(&ruleID, "firing", metric, target, 3, now)
		r := insert(&ruleID, "resolved", metric, tc.target, tc.threshold, now.Add(time.Minute))
		check(f, f, 0)
		check(r, 0, r)
	}
	ruleID++
	f := insert(&ruleID, "firing", metric, target, 3, now)
	insert(&ruleID, "firing", "gateway.service.p99_ms", target, 3, now.Add(time.Second))
	r := insert(&ruleID, "resolved", metric, target, 3, now.Add(time.Minute))
	check(f, f, 0)
	check(r, 0, r)
	unsupported := insert(&ruleID, "firing", "gateway.service.unavailable", target, 1, now)
	if _, err := svc.AlertReplay(context.Background(), unsupported); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unsupported gateway metric: %v", err)
	}
	legacy := insert(&ruleID, "firing", "system.cpu.used_percent", "", 3, now)
	if _, err := svc.AlertReplay(context.Background(), legacy); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("legacy event should be invisible: %v", err)
	}
}

func TestReplayDistinguishesUnavailableFromEmptyHistory(t *testing.T) {
	var unavailable atomic.Bool
	unavailable.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if unavailable.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
	}))
	defer server.Close()
	db := testDB(t)
	if err := db.AutoMigrate(&localmodel.MonitorAlertEvent{}); err != nil {
		t.Fatal(err)
	}
	event := localmodel.MonitorAlertEvent{RuleName: "historic", Metric: "gateway.service.p99_ms", Target: "orders@swarm", Status: "firing", Value: 1002, Threshold: 900, CreatedAt: time.Now().UTC().AddDate(0, -6, 0)}
	if err := db.Create(&event).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewService(db, nil, Config{PrometheusURL: server.URL})
	got, err := svc.AlertReplay(context.Background(), event.ID)
	if err != nil || got.Trends != nil || got.Firing == nil || got.Firing.Value != event.Value || got.Firing.Threshold != event.Threshold {
		t.Fatalf("unavailable: %+v err=%v", got, err)
	}
	unavailable.Store(false)
	got, err = svc.AlertReplay(context.Background(), event.ID)
	if err != nil || got.Trends == nil || len(got.Trends.Points) != 121 {
		t.Fatalf("retry: %+v err=%v", got, err)
	}
	for _, point := range got.Trends.Points {
		if point.P99MS != nil || point.ErrorPercent != nil || point.QPS != nil {
			t.Fatalf("empty history produced a sample: %+v", point)
		}
	}
}

func TestReplayHistoricalWindowsAndCache(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		params := r.URL.Query()
		start, _ := strconv.ParseInt(params.Get("start"), 10, 64)
		end, _ := strconv.ParseInt(params.Get("end"), 10, 64)
		if end > time.Now().Unix() || params.Get("step") != "30" || !strings.Contains(params.Get("query"), `service="orders@swarm"`) {
			t.Errorf("incorrect query: %v", params)
		}
		// Missing first, middle, and last samples remain null.
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[{"values":[[%d,"0"],[%d,"2"]]}]}}`, start+30, start+90)
	}))
	defer server.Close()
	db := testDB(t)
	if err := db.AutoMigrate(&localmodel.MonitorAlertEvent{}); err != nil {
		t.Fatal(err)
	}
	svc := NewService(db, nil, Config{PrometheusURL: server.URL})
	ctx := context.Background()
	old := time.Unix(time.Now().Unix()-90000, 780000000).UTC()
	for i, at := range []time.Time{old, old, old.Add(time.Minute), time.Now().UTC()} {
		event := localmodel.MonitorAlertEvent{RuleName: "historic", Metric: "gateway.service.p99_ms", Target: "orders@swarm", Status: "firing", Value: 1024, Threshold: 900, CreatedAt: at}
		if err := db.Create(&event).Error; err != nil {
			t.Fatal(err)
		}
		got, err := svc.AlertReplay(ctx, event.ID)
		if err != nil || got.Trends == nil || got.Firing == nil || !got.Firing.CreatedAt.Equal(at) {
			t.Fatalf("snapshot: %+v, %v", got, err)
		}
		trend := got.Trends
		if len(trend.Points) != 121 || trend.Start != (at.Unix()-1800)*1000 || trend.End != (at.Unix()+1800)*1000 || trend.Points[60].Timestamp != at.Unix()*1000 {
			t.Fatalf("window: start=%d end=%d points=%d", trend.Start, trend.End, len(trend.Points))
		}
		if trend.Points[0].P99MS != nil || trend.Points[1].P99MS == nil || *trend.Points[1].P99MS != 0 || trend.Points[2].P99MS != nil || trend.Points[3].P99MS == nil || *trend.Points[3].P99MS != 2 || trend.Points[120].P99MS != nil {
			t.Fatalf("gap or value lost: %+v", trend.Points[:4])
		}
		if got := calls.Load(); got != []int32{3, 3, 6, 9}[i] {
			t.Fatalf("historical upstream calls: %d", got)
		}
	}
	if _, err := svc.Trends(ctx, "orders@swarm", "1h"); err != nil || calls.Load() != 12 {
		t.Fatalf("live request reused a historical cache entry: calls=%d err=%v", calls.Load(), err)
	}
}
