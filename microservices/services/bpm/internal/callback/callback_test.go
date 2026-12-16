package callback

// 终态回调单次投递用例：成功 / 失败 / 未注册 biz_type / 鉴权与租户头。

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func fastDispatcher(target, token string) *Dispatcher {
	return New(map[string]string{"crm_contract": target}, token)
}

func payload() Payload {
	return Payload{
		InstanceID: 1, DefinitionKey: "crm_contract_approval",
		BizType: "crm_contract", BizID: "42", Result: "approved",
		FormSnapshot: json.RawMessage(`{"amount_cents":100}`),
		FinishedAt:   time.Now().Format(time.RFC3339),
	}
}

func TestDeliverSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	d := fastDispatcher(srv.URL, "tok")
	if err := d.Deliver(context.Background(), 1, payload()); err != nil {
		t.Fatalf("deliver: %v", err)
	}
}

func TestDeliverFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	d := fastDispatcher(srv.URL, "tok")
	if err := d.Deliver(context.Background(), 1, payload()); err == nil {
		t.Fatal("HTTP 失败应返回错误")
	}
}

func TestUnregisteredBizReturnsSentinel(t *testing.T) {
	d := fastDispatcher("http://127.0.0.1", "tok")
	p := payload()
	p.BizType = "unknown_biz"
	if err := d.Deliver(context.Background(), 1, p); !errors.Is(err, ErrTargetNotRegistered) {
		t.Fatalf("未注册应返回 sentinel: %v", err)
	}
}

// 请求头与体：X-Internal-Token / X-Tenant-ID / 回调体契约字段。
func TestHeadersAndBody(t *testing.T) {
	var gotToken, gotTenant string
	var gotBody Payload
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("X-Internal-Token")
		gotTenant = r.Header.Get("X-Tenant-ID")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	d := fastDispatcher(srv.URL, "sec-token")
	if err := d.Deliver(context.Background(), 7, payload()); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if gotToken != "sec-token" || gotTenant != "7" {
		t.Fatalf("headers: token=%q tenant=%q", gotToken, gotTenant)
	}
	if gotBody.BizType != "crm_contract" || gotBody.BizID != "42" ||
		gotBody.Result != "approved" || gotBody.InstanceID != 1 {
		t.Fatalf("body: %+v", gotBody)
	}
}

func TestDeliverPropagatesTraceparent(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(exporter),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	)
	prevProvider := otel.GetTracerProvider()
	prevPropagator := otel.GetTextMapPropagator()
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
	t.Cleanup(func() {
		_ = provider.Shutdown(context.Background())
		otel.SetTracerProvider(prevProvider)
		otel.SetTextMapPropagator(prevPropagator)
	})

	var gotTraceparent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTraceparent = r.Header.Get("traceparent")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctx, span := otel.Tracer("bpm").Start(context.Background(), "deliver-callback")
	d := fastDispatcher(srv.URL, "sec-token")
	if err := d.Deliver(ctx, 7, payload()); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	span.End()

	wantPrefix := "00-" + span.SpanContext().TraceID().String() + "-"
	if !strings.HasPrefix(gotTraceparent, wantPrefix) {
		t.Fatalf("outbound traceparent = %q, want prefix %q", gotTraceparent, wantPrefix)
	}
}
