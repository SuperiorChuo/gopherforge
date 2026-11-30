package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/pay/internal/authjwt"
	"github.com/go-admin-kit/services/pay/internal/channel"
	"github.com/go-admin-kit/services/pay/internal/model"
	"github.com/go-admin-kit/services/pay/internal/store/pay"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
)

type stubChannel struct {
	code           string
	createTradeErr error
	refundErr      error
	refundCalls    int
}

func (s *stubChannel) Code() string { return s.code }
func (s *stubChannel) CreateTrade(_ context.Context, o *model.Order, _ string) (*channel.TradeParams, error) {
	if s.createTradeErr != nil {
		return nil, s.createTradeErr
	}
	return &channel.TradeParams{QRContent: "qr://" + o.OrderNo}, nil
}
func (s *stubChannel) QueryTrade(_ context.Context, _ *model.Order, _ string) (*channel.TradeStatus, error) {
	return &channel.TradeStatus{}, nil
}
func (s *stubChannel) Refund(_ context.Context, _ *model.Order, _ *model.Refund, _ string) error {
	s.refundCalls++
	return s.refundErr
}

type apiEnvelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func newTestServer(t *testing.T, internalToken string, chs ...channel.Channel) (*Server, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	st, err := store.NewWithDB(db)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	srv := &Server{
		Store:         st,
		Secret:        "test-pay-jwt-secret-32-bytes-long",
		Registry:      channel.NewRegistry(chs...),
		InternalToken: internalToken,
		OrderTTL:      30 * time.Minute,
	}
	r := gin.New()
	srv.RegisterRoutes(r)
	return srv, r
}

func doReq(t *testing.T, r http.Handler, method, path string, body any, headers map[string]string) (*httptest.ResponseRecorder, apiEnvelope) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("marshal body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env apiEnvelope
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	return w, env
}

func adminHeaders(tenantID, userID uint64, perms string) map[string]string {
	return map[string]string{
		"X-Auth-User-ID":     strconv.FormatUint(userID, 10),
		"X-Auth-Tenant-ID":   strconv.FormatUint(tenantID, 10),
		"X-Auth-Username":    "admin",
		"X-Auth-Permissions": perms,
	}
}

func TestHealthAndAuthAndPermissions(t *testing.T) {
	srv, r := newTestServer(t, "secret-internal", channel.Mock{})

	w, _ := doReq(t, r, http.MethodGet, "/api/v1/health/live", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("health live = %d", w.Code)
	}
	w, _ = doReq(t, r, http.MethodGet, "/api/v1/pay/health/ready", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("health ready = %d", w.Code)
	}

	// Missing auth → 401
	w, _ = doReq(t, r, http.MethodGet, "/api/v1/pay/stats", nil, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", w.Code)
	}

	// Invalid Bearer JWT → 401
	w, _ = doReq(t, r, http.MethodGet, "/api/v1/pay/stats", nil, map[string]string{
		"Authorization": "Bearer not-a-jwt",
	})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad jwt, got %d", w.Code)
	}

	// Bare JWT without gateway X-Auth-* headers is blocked by gatewayauth middleware → 401
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, &authjwt.AgentClaims{
		UserID:   7,
		Username: "jwt-user",
		TenantID: 2,
	}).SignedString([]byte(srv.Secret))
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	w, _ = doReq(t, r, http.MethodGet, "/api/v1/pay/stats", nil, map[string]string{
		"Authorization": "Bearer " + tok,
	})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 from gatewayauth without X-Auth headers, got %d", w.Code)
	}

	// Direct bare route exercises requireUser Bearer JWT fallback
	bare := gin.New()
	bare.GET("/bare/stats", srv.StatsHandler)
	w, _ = doReq(t, bare, http.MethodGet, "/bare/stats", nil, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on bare route without token, got %d", w.Code)
	}
	w, _ = doReq(t, bare, http.MethodGet, "/bare/stats", nil, map[string]string{
		"Authorization": "Bearer bad-jwt",
	})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on bare route with bad jwt, got %d", w.Code)
	}
	w, _ = doReq(t, bare, http.MethodGet, "/bare/stats", nil, map[string]string{
		"Authorization": "Bearer " + tok,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 on bare route with valid bearer jwt, got %d: %s", w.Code, w.Body.String())
	}

	// Gateway read-only permission cannot write → 403
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/channels",
		map[string]any{"code": "mock", "name": "Mock"},
		adminHeaders(1, 1, "pay:read"))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for read-only on write endpoint, got %d", w.Code)
	}
}

func TestChannelCRUDValidationAndTenantIsolation(t *testing.T) {
	_, r := newTestServer(t, "tok", channel.Mock{})
	h1 := adminHeaders(1, 10, "pay:read,pay:write")
	h2 := adminHeaders(2, 20, "pay:read,pay:write")

	// ChannelCodes returns sorted registered codes
	w, env := doReq(t, r, http.MethodGet, "/api/v1/pay/channel-codes", nil, h1)
	if w.Code != http.StatusOK {
		t.Fatalf("channel-codes = %d", w.Code)
	}
	var codes []string
	_ = json.Unmarshal(env.Data, &codes)
	if len(codes) != 1 || codes[0] != "mock" {
		t.Fatalf("codes = %v, want [mock]", codes)
	}

	// Unknown channel code rejected
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/channels",
		map[string]any{"code": "wechat_native", "name": "微信"}, h1)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unknown channel code = %d, want 400", w.Code)
	}

	// Out-of-range fee_rate_bps rejected
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/channels",
		map[string]any{"code": "mock", "name": "Mock", "fee_rate_bps": 10001}, h1)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad fee_rate_bps = %d, want 400", w.Code)
	}

	// Invalid status rejected
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/channels",
		map[string]any{"code": "mock", "name": "Mock", "status": 9}, h1)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad status = %d, want 400", w.Code)
	}

	// Create valid channel
	w, env = doReq(t, r, http.MethodPost, "/api/v1/pay/channels",
		map[string]any{"code": "mock", "name": "演示通道", "fee_rate_bps": 60, "remark": "r1"}, h1)
	if w.Code != http.StatusOK {
		t.Fatalf("create channel = %d: %s", w.Code, w.Body.String())
	}
	var ch model.Channel
	_ = json.Unmarshal(env.Data, &ch)
	if ch.ID == 0 || ch.Status != 1 || ch.TenantID != 1 {
		t.Fatalf("unexpected channel: %+v", ch)
	}

	// Duplicate channel in same tenant → 400
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/channels",
		map[string]any{"code": "mock", "name": "重复"}, h1)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("duplicate channel = %d, want 400", w.Code)
	}

	// Update without code field succeeds for owning tenant, fails 404 for other tenant
	idStr := strconv.FormatUint(ch.ID, 10)
	w, _ = doReq(t, r, http.MethodPut, "/api/v1/pay/channels/"+idStr,
		map[string]any{"name": "新名", "status": 2, "fee_rate_bps": 30}, h2)
	if w.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant update = %d, want 404", w.Code)
	}
	w, _ = doReq(t, r, http.MethodPut, "/api/v1/pay/channels/not-an-id",
		map[string]any{"name": "新名"}, h1)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid id update = %d, want 400", w.Code)
	}
	w, _ = doReq(t, r, http.MethodPut, "/api/v1/pay/channels/"+idStr,
		map[string]any{"name": "新名", "status": 1, "fee_rate_bps": 30, "remark": "updated"}, h1)
	if w.Code != http.StatusOK {
		t.Fatalf("update channel = %d: %s", w.Code, w.Body.String())
	}

	// Cross-tenant delete → 404, owning tenant delete → 200
	w, _ = doReq(t, r, http.MethodDelete, "/api/v1/pay/channels/"+idStr, nil, h2)
	if w.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant delete = %d, want 404", w.Code)
	}
	w, _ = doReq(t, r, http.MethodDelete, "/api/v1/pay/channels/"+idStr, nil, h1)
	if w.Code != http.StatusOK {
		t.Fatalf("delete channel = %d", w.Code)
	}
}

func TestInternalEndpointsAuthAndIdempotency(t *testing.T) {
	// Empty InternalToken disables /internal endpoints with 403
	_, rDisabled := newTestServer(t, "", channel.Mock{})
	w, _ := doReq(t, rDisabled, http.MethodPost, "/api/v1/pay/internal/orders",
		map[string]any{"biz_type": "crm", "biz_id": "1", "subject": "s", "amount_cents": 100},
		map[string]string{"X-Internal-Token": ""})
	if w.Code != http.StatusForbidden {
		t.Fatalf("disabled internal = %d, want 403", w.Code)
	}

	_, r := newTestServer(t, "good-token", channel.Mock{})
	// Wrong token → 401
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/internal/orders",
		map[string]any{"biz_type": "crm", "biz_id": "1", "subject": "s", "amount_cents": 100},
		map[string]string{"X-Internal-Token": "wrong-token"})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("bad internal token = %d, want 401", w.Code)
	}

	ih := map[string]string{"X-Internal-Token": "good-token"}

	// Invalid amount → 400
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/internal/orders",
		map[string]any{"tenant_id": 1, "biz_type": "crm", "biz_id": "bad", "subject": "s", "amount_cents": -10}, ih)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("negative amount = %d, want 400", w.Code)
	}

	// Create order + idempotent repeat
	w, env := doReq(t, r, http.MethodPost, "/api/v1/pay/internal/orders",
		map[string]any{"tenant_id": 1, "biz_type": "crm", "biz_id": "b-1", "subject": "合同首款", "amount_cents": 2500, "expire_minutes": 15}, ih)
	if w.Code != http.StatusOK {
		t.Fatalf("internal create = %d: %s", w.Code, w.Body.String())
	}
	var first map[string]any
	_ = json.Unmarshal(env.Data, &first)
	orderNo := first["order_no"].(string)

	w, env = doReq(t, r, http.MethodPost, "/api/v1/pay/internal/orders",
		map[string]any{"tenant_id": 1, "biz_type": "crm", "biz_id": "b-1", "subject": "合同首款", "amount_cents": 2500}, ih)
	if w.Code != http.StatusOK {
		t.Fatalf("idempotent create = %d", w.Code)
	}
	var second map[string]any
	_ = json.Unmarshal(env.Data, &second)
	if second["order_no"] != orderNo {
		t.Fatalf("idempotent mismatch: %v vs %v", second["order_no"], orderNo)
	}

	// InternalOrderByBiz: missing params → 400, wrong tenant → 404, right tenant → 200
	w, _ = doReq(t, r, http.MethodGet, "/api/v1/pay/internal/orders/by-biz?biz_type=crm", nil, ih)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("missing biz_id = %d, want 400", w.Code)
	}
	w, _ = doReq(t, r, http.MethodGet, "/api/v1/pay/internal/orders/by-biz?tenant_id=2&biz_type=crm&biz_id=b-1", nil, ih)
	if w.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant by-biz = %d, want 404", w.Code)
	}
	w, env = doReq(t, r, http.MethodGet, "/api/v1/pay/internal/orders/by-biz?tenant_id=1&biz_type=crm&biz_id=b-1", nil, ih)
	if w.Code != http.StatusOK {
		t.Fatalf("by-biz = %d", w.Code)
	}
	var got model.Order
	_ = json.Unmarshal(env.Data, &got)
	if got.OrderNo != orderNo || got.AmountCents != 2500 {
		t.Fatalf("unexpected order: %+v", got)
	}
}

func TestCashierPayMockAndRefundEndToEnd(t *testing.T) {
	failTradeCh := &stubChannel{code: "bad_trade", createTradeErr: errors.New("upstream 502")}
	asyncCh := &stubChannel{code: "wechat_native"}
	failRefundCh := &stubChannel{code: "fail_refund", refundErr: errors.New("channel refund timeout")}

	srv, r := newTestServer(t, "itok", channel.Mock{}, failTradeCh, asyncCh, failRefundCh)
	h1 := adminHeaders(1, 100, "pay:read,pay:write")
	h2 := adminHeaders(2, 200, "pay:read,pay:write")
	ih := map[string]string{"X-Internal-Token": "itok"}

	// Seed channels for tenant 1
	for _, c := range []struct {
		code   string
		status int8
	}{
		{"mock", 1},
		{"bad_trade", 1},
		{"wechat_native", 1},
		{"fail_refund", 1},
	} {
		w, _ := doReq(t, r, http.MethodPost, "/api/v1/pay/channels",
			map[string]any{"code": c.code, "name": c.code, "status": c.status}, h1)
		if w.Code != http.StatusOK {
			t.Fatalf("seed channel %s = %d: %s", c.code, w.Code, w.Body.String())
		}
	}

	// Create order via internal endpoint
	w, env := doReq(t, r, http.MethodPost, "/api/v1/pay/internal/orders",
		map[string]any{"tenant_id": 1, "biz_type": "crm", "biz_id": "ord-1", "subject": "VIP", "amount_cents": 1000}, ih)
	if w.Code != http.StatusOK {
		t.Fatalf("create order = %d", w.Code)
	}
	var created map[string]any
	_ = json.Unmarshal(env.Data, &created)
	orderNo := created["order_no"].(string)
	token := strings.TrimPrefix(created["cashier_path"].(string), "/cashier/")

	// CashierGet: unknown token → 404, valid token → 200 with channels & mock_enabled=true
	w, _ = doReq(t, r, http.MethodGet, "/api/v1/pay/cashier/nonexistent", nil, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("cashier 404 = %d", w.Code)
	}
	w, env = doReq(t, r, http.MethodGet, "/api/v1/pay/cashier/"+token, nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("cashier get = %d", w.Code)
	}
	var info map[string]any
	_ = json.Unmarshal(env.Data, &info)
	if info["mock_enabled"] != true || int(info["amount_cents"].(float64)) != 1000 {
		t.Fatalf("bad cashier info: %+v", info)
	}

	// CashierPay with channel whose CreateTrade fails → 502
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/cashier/"+token+"/pay",
		map[string]any{"channel_code": "bad_trade"}, nil)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("create trade failure = %d, want 502", w.Code)
	}

	// CashierMock rejected when order is currently bound to non-mock channel
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/cashier/"+token+"/mock",
		map[string]any{"succeed": true}, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("mock on non-mock order = %d, want 400", w.Code)
	}

	// Switch channel to mock & start paying
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/cashier/"+token+"/pay",
		map[string]any{"channel_code": "mock"}, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("cashier pay mock = %d: %s", w.Code, w.Body.String())
	}

	// Mock failed payment keeps order paying and logs rejected
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/cashier/"+token+"/mock",
		map[string]any{"succeed": false}, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("mock fail = %d", w.Code)
	}

	// Mock succeed → paid + duplicate mock succeed → idempotent 200
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/cashier/"+token+"/mock",
		map[string]any{"succeed": true}, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("mock succeed = %d", w.Code)
	}
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/cashier/"+token+"/mock",
		map[string]any{"succeed": true}, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("mock duplicate = %d", w.Code)
	}

	// Verify notify logs recorded rejected, applied, duplicate
	w, env = doReq(t, r, http.MethodGet, "/api/v1/pay/notify-logs", nil, h1)
	if w.Code != http.StatusOK {
		t.Fatalf("notify-logs = %d", w.Code)
	}
	var logs []model.NotifyLog
	_ = json.Unmarshal(env.Data, &logs)
	if len(logs) != 3 {
		t.Fatalf("notify logs count = %d, want 3", len(logs))
	}

	// Admin partial refund via mock → immediately refunded; internal refund for remainder → refunded
	w, env = doReq(t, r, http.MethodPost, "/api/v1/pay/refunds",
		map[string]any{"order_no": orderNo, "amount_cents": 400, "reason": "部分退"}, h1)
	if w.Code != http.StatusOK {
		t.Fatalf("admin refund = %d: %s", w.Code, w.Body.String())
	}
	var rf1 model.Refund
	_ = json.Unmarshal(env.Data, &rf1)
	if rf1.Status != model.RefundRefunded || rf1.OperatorUserID != 100 {
		t.Fatalf("unexpected rf1: %+v", rf1)
	}

	// Cross-tenant refund rejected with 404
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/refunds",
		map[string]any{"order_no": orderNo, "amount_cents": 100}, h2)
	if w.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant refund = %d, want 404", w.Code)
	}

	// Internal refund for remaining 600 → refunded; then 1 more cent → 400
	w, env = doReq(t, r, http.MethodPost, "/api/v1/pay/internal/refunds",
		map[string]any{"tenant_id": 1, "order_no": orderNo, "amount_cents": 600, "reason": "退尾款"}, ih)
	if w.Code != http.StatusOK {
		t.Fatalf("internal refund = %d: %s", w.Code, w.Body.String())
	}
	var rf2 model.Refund
	_ = json.Unmarshal(env.Data, &rf2)
	if rf2.Status != model.RefundRefunded || rf2.OperatorUserID != 0 {
		t.Fatalf("unexpected rf2: %+v", rf2)
	}
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/refunds",
		map[string]any{"order_no": orderNo, "amount_cents": 1}, h1)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("over-refund = %d, want 400", w.Code)
	}

	// Non-mock channel refund stays processing (waits for async callback); channel refund error also stays processing
	for _, tc := range []struct {
		bizID   string
		chCode  string
		wantCh  *stubChannel
	}{
		{"ord-async", "wechat_native", asyncCh},
		{"ord-rferr", "fail_refund", failRefundCh},
	} {
		o, err := srv.Store.CreateOrder(context.Background(), 1, "crm", tc.bizID, "t", 500, time.Hour)
		if err != nil {
			t.Fatalf("create %s: %v", tc.bizID, err)
		}
		if _, err := srv.Store.MarkPaying(context.Background(), 1, o.OrderNo, 1, tc.chCode); err != nil {
			t.Fatalf("mark paying %s: %v", tc.bizID, err)
		}
		if _, err := srv.Store.ApplyPaid(context.Background(), 1, o.OrderNo, "TX-"+tc.bizID, 500); err != nil {
			t.Fatalf("apply paid %s: %v", tc.bizID, err)
		}
		w, env = doReq(t, r, http.MethodPost, "/api/v1/pay/refunds",
			map[string]any{"order_no": o.OrderNo, "amount_cents": 200, "reason": "async"}, h1)
		if w.Code != http.StatusOK {
			t.Fatalf("refund %s = %d: %s", tc.bizID, w.Code, w.Body.String())
		}
		var rf model.Refund
		_ = json.Unmarshal(env.Data, &rf)
		if rf.Status != model.RefundProcessing {
			t.Fatalf("%s refund status = %s, want processing", tc.bizID, rf.Status)
		}
		if tc.wantCh.refundCalls != 1 {
			t.Fatalf("%s channel Refund calls = %d, want 1", tc.bizID, tc.wantCh.refundCalls)
		}
	}

	// Verify ListOrders, GetOrder, ListRefunds, CloseOrder, Stats, ListCallbackJobs, ReplayCallbackJob
	w, env = doReq(t, r, http.MethodGet, "/api/v1/pay/orders?status=paid&biz_type=crm&page=1&page_size=10", nil, h1)
	if w.Code != http.StatusOK {
		t.Fatalf("list orders = %d", w.Code)
	}
	var ordersPage struct {
		List  []model.Order `json:"list"`
		Total int64         `json:"total"`
	}
	_ = json.Unmarshal(env.Data, &ordersPage)
	if ordersPage.Total != 3 || len(ordersPage.List) != 3 {
		t.Fatalf("ordersPage = %+v, want 3", ordersPage)
	}

	w, _ = doReq(t, r, http.MethodGet, "/api/v1/pay/orders/"+orderNo, nil, h1)
	if w.Code != http.StatusOK {
		t.Fatalf("get order = %d", w.Code)
	}
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/orders/"+orderNo+"/close", nil, h1)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("close paid order = %d, want 400", w.Code)
	}

	// Create an unpaid order and close it cleanly
	oOpen, _ := srv.Store.CreateOrder(context.Background(), 1, "crm", "ord-open", "open", 300, time.Hour)
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/orders/"+oOpen.OrderNo+"/close", nil, h1)
	if w.Code != http.StatusOK {
		t.Fatalf("close open order = %d", w.Code)
	}

	w, env = doReq(t, r, http.MethodGet, "/api/v1/pay/refunds?status=refunded", nil, h1)
	if w.Code != http.StatusOK {
		t.Fatalf("list refunds = %d", w.Code)
	}
	var refundsPage struct {
		Total int64 `json:"total"`
	}
	_ = json.Unmarshal(env.Data, &refundsPage)
	if refundsPage.Total != 2 {
		t.Fatalf("refunded total = %d, want 2", refundsPage.Total)
	}

	w, env = doReq(t, r, http.MethodGet, "/api/v1/pay/stats", nil, h1)
	if w.Code != http.StatusOK {
		t.Fatalf("stats = %d", w.Code)
	}
	var stats map[string]float64
	_ = json.Unmarshal(env.Data, &stats)
	if stats["paid"] != 3 || stats["closed"] != 1 || stats["paid_amount_cents"] != 2000 || stats["refunded_amount_cents"] != 1000 {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	// Callback jobs list + dead job replay + cross-tenant replay rejected
	w, env = doReq(t, r, http.MethodGet, "/api/v1/pay/callback-jobs?status=pending", nil, h1)
	if w.Code != http.StatusOK {
		t.Fatalf("list callback jobs = %d", w.Code)
	}
	var jobs []model.CallbackJob
	_ = json.Unmarshal(env.Data, &jobs)
	if len(jobs) == 0 {
		t.Fatal("expected callback jobs after paid+refunds")
	}
	jobIDStr := strconv.FormatUint(jobs[0].ID, 10)
	// Pending job cannot be revived → 404
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/callback-jobs/"+jobIDStr+"/replay", nil, h1)
	if w.Code != http.StatusNotFound {
		t.Fatalf("replay pending job = %d, want 404", w.Code)
	}
	// Transition to dead, then cross-tenant replay fails 404, owning tenant succeeds 200
	if err := srv.Store.RetryCallbackJob(jobs[0].ID, 5, 5, "boom"); err != nil {
		t.Fatalf("mark dead: %v", err)
	}
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/callback-jobs/"+jobIDStr+"/replay", nil, h2)
	if w.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant replay = %d, want 404", w.Code)
	}
	w, _ = doReq(t, r, http.MethodPost, "/api/v1/pay/callback-jobs/"+jobIDStr+"/replay", nil, h1)
	if w.Code != http.StatusOK {
		t.Fatalf("replay dead job = %d: %s", w.Code, w.Body.String())
	}
}
