package api

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/config"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/metrics"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/store"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"gorm.io/gorm"
)

// fakeExtStore 是 extGetter 的内存实现，避免单测依赖 sqlite/真库驱动。
type fakeExtStore map[string]store.Extension

func (f fakeExtStore) GetExtension(ext string) (*store.Extension, error) {
	if e, ok := f[ext]; ok {
		return &e, nil
	}
	return nil, gorm.ErrRecordNotFound
}

type fakeXMLConfigStore struct {
	ivrs        []store.IVRMenu
	queues      []store.CCQueue
	queueAgents []store.CCQueueAgent
	gateways    []store.Gateway
	timeRoutes  []store.CCTimeRoute
	conferences []store.CCConference
	ringGroups  []store.CCRingGroup
}

func (f *fakeXMLConfigStore) ListIVRMenus() ([]store.IVRMenu, error) { return f.ivrs, nil }
func (f *fakeXMLConfigStore) ListCCQueues() ([]store.CCQueue, error) { return f.queues, nil }
func (f *fakeXMLConfigStore) ListQueueAgents(queue string) ([]store.CCQueueAgent, error) {
	if queue == "" {
		return f.queueAgents, nil
	}
	var out []store.CCQueueAgent
	for _, a := range f.queueAgents {
		if a.QueueName == queue {
			out = append(out, a)
		}
	}
	return out, nil
}
func (f *fakeXMLConfigStore) ListGateways() ([]store.Gateway, error)       { return f.gateways, nil }
func (f *fakeXMLConfigStore) ListTimeRoutes() ([]store.CCTimeRoute, error) { return f.timeRoutes, nil }
func (f *fakeXMLConfigStore) ListConferences() ([]store.CCConference, error) {
	return f.conferences, nil
}
func (f *fakeXMLConfigStore) ListRingGroups() ([]store.CCRingGroup, error) { return f.ringGroups, nil }

func assertValidXML(t *testing.T, body string) {
	t.Helper()
	var doc any
	if err := xml.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("invalid XML: %v\n%s", err, body)
	}
}

func newFSXMLServer(token string, exts fakeExtStore) *gin.Engine {
	gin.SetMode(gin.TestMode)
	srv := &Server{Cfg: config.Config{APIToken: token}, ExtLookup: exts}
	return srv.Router()
}

func newFSXMLFullServer(token string, exts fakeExtStore, cfg *fakeXMLConfigStore, m *metrics.Metrics) *gin.Engine {
	gin.SetMode(gin.TestMode)
	srv := &Server{
		Cfg:       config.Config{APIToken: token},
		ExtLookup: exts,
		XMLConfig: cfg,
		Metrics:   m,
	}
	return srv.Router()
}

func fsXMLRequest(form url.Values, user, pass string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v1/fs-xml", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if user != "" || pass != "" {
		req.SetBasicAuth(user, pass)
	}
	return req
}

func TestFSXMLDirectoryHit(t *testing.T) {
	exts := fakeExtStore{
		"2001": {Ext: "2001", Password: "s3cret99", Label: "客服 <A>"},
	}
	r := newFSXMLServer("tok-123", exts)

	form := url.Values{}
	form.Set("section", "directory")
	form.Set("tag_name", "domain")
	form.Set("key_value", "192.168.1.1")
	form.Set("user", "2001")
	form.Set("domain", "192.168.1.1")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, fsXMLRequest(form, "fs", "tok-123"))

	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/xml") {
		t.Errorf("content-type=%q, want text/xml", ct)
	}
	body := w.Body.String()
	for _, frag := range []string{
		`<section name="directory">`,
		`<domain name="192.168.1.1">`,
		`<user id="2001">`,
		`<param name="password" value="s3cret99"/>`,
		`<variable name="effective_caller_id_number" value="2001"/>`,
		`<variable name="RECORD_STEREO" value="true"/>`,
		`value="客服 &lt;A&gt;"`, // label XML 转义兜底
	} {
		if !strings.Contains(body, frag) {
			t.Errorf("missing %q in:\n%s", frag, body)
		}
	}
	assertValidXML(t, body)
}

// 语音信箱开启的分机：directory 应答里带 vm-password param（密码空则跟随分机号）。
func TestFSXMLDirectoryVoicemail(t *testing.T) {
	exts := fakeExtStore{
		"2002": {Ext: "2002", Password: "pw", VMEnabled: true, VMPassword: "1357"},
		"2003": {Ext: "2003", Password: "pw", VMEnabled: true}, // 密码空 → 跟随分机号
		"2004": {Ext: "2004", Password: "pw"},                  // 未开启 → 无 vm-password
	}
	r := newFSXMLServer("tok-123", exts)

	check := func(user, wantVM string, wantAbsent bool) {
		form := url.Values{}
		form.Set("section", "directory")
		form.Set("user", user)
		form.Set("domain", "192.168.1.1")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, fsXMLRequest(form, "fs", "tok-123"))
		body := w.Body.String()
		if wantAbsent {
			if strings.Contains(body, "vm-password") {
				t.Errorf("%s should omit vm-password:\n%s", user, body)
			}
			return
		}
		if !strings.Contains(body, wantVM) {
			t.Errorf("%s missing %q:\n%s", user, wantVM, body)
		}
	}
	check("2002", `<param name="vm-password" value="1357"/>`, false)
	check("2003", `<param name="vm-password" value="2003"/>`, false)
	check("2004", "", true)
}

func TestFSXMLDirectoryMiss(t *testing.T) {
	r := newFSXMLServer("tok-123", fakeExtStore{})

	form := url.Values{}
	form.Set("section", "directory")
	form.Set("user", "9999") // 动态库没有 → 让 FS 回退磁盘文件
	form.Set("domain", "192.168.1.1")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, fsXMLRequest(form, "fs", "tok-123"))

	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, `<result status="not found"/>`) {
		t.Errorf("want not-found result, got:\n%s", body)
	}
	if strings.Contains(body, "<user ") {
		t.Errorf("miss should not emit a user element:\n%s", body)
	}
}

func TestFSXMLBadAuth(t *testing.T) {
	exts := fakeExtStore{"2001": {Ext: "2001", Password: "s3cret99"}}
	r := newFSXMLServer("tok-123", exts)

	form := url.Values{}
	form.Set("section", "directory")
	form.Set("user", "2001")

	cases := []struct {
		name       string
		user, pass string
	}{
		{"wrong password", "fs", "nope"},
		{"wrong user", "admin", "tok-123"},
		{"no credentials", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, fsXMLRequest(form, tc.user, tc.pass))
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("code=%d, want 401 body=%s", w.Code, w.Body.String())
			}
		})
	}
}

// section 非 directory（如 configuration 误投）应答 not found，FS 回退磁盘。
func TestFSXMLNonDirectorySection(t *testing.T) {
	r := newFSXMLServer("tok-123", fakeExtStore{})

	form := url.Values{}
	form.Set("section", "configuration")
	form.Set("key_value", "sofia.conf")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, fsXMLRequest(form, "fs", "tok-123"))

	if w.Code != http.StatusOK {
		t.Fatalf("code=%d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `<result status="not found"/>`) {
		t.Errorf("want not-found for non-directory section:\n%s", w.Body.String())
	}
}

func TestFSXMLConfigurationIVRCallcenterSofia(t *testing.T) {
	cfg := &fakeXMLConfigStore{
		ivrs: []store.IVRMenu{{
			Name:         "main",
			AccessNumber: "6000",
			Greeting:     "ivr/welcome.wav",
			TimeoutMS:    5000,
			Entries:      `[{"digits":"1","action":"transfer","target":"5001"},{"digits":"2","action":"collect","target":"4:6:8000:enter.wav:1001"}]`,
		}},
		queues: []store.CCQueue{{
			Name:         "sales",
			AccessNumber: "5001",
			Strategy:     "ring-all",
			MaxWaitTime:  120,
		}},
		queueAgents: []store.CCQueueAgent{{
			QueueName: "sales",
			Ext:       "1001",
			Level:     1,
			Position:  1,
		}},
		gateways: []store.Gateway{
			{Name: "gw-active", Username: "u1", Password: "p1", Realm: "sip.provider.test", Register: true, DialPrefix: "9"},
			{Name: "gw-disabled", Realm: "sip.disabled.test", Register: false, Disabled: true},
		},
	}
	m := metrics.New()
	r := newFSXMLFullServer("tok-123", fakeExtStore{}, cfg, m)

	// 1) ivr.conf
	w := httptest.NewRecorder()
	form := url.Values{"section": {"configuration"}, "key_value": {"ivr.conf"}}
	r.ServeHTTP(w, fsXMLRequest(form, "fs", "tok-123"))
	if w.Code != http.StatusOK {
		t.Fatalf("ivr.conf code=%d", w.Code)
	}
	body := w.Body.String()
	assertValidXML(t, body)
	for _, want := range []string{`<configuration name="ivr.conf"`, `<menu name="main"`, `transfer 5001 XML default`, `transfer cccollect_main_2 XML default`} {
		if !strings.Contains(body, want) {
			t.Errorf("ivr.conf missing %q:\n%s", want, body)
		}
	}

	// 2) callcenter.conf
	w = httptest.NewRecorder()
	form = url.Values{"section": {"configuration"}, "key_value": {"callcenter.conf"}}
	r.ServeHTTP(w, fsXMLRequest(form, "fs", "tok-123"))
	body = w.Body.String()
	assertValidXML(t, body)
	for _, want := range []string{`<configuration name="callcenter.conf"`, `<queue name="sales@default">`, `<agent name="1001@default"`, `<tier agent="1001@default" queue="sales@default"`} {
		if !strings.Contains(body, want) {
			t.Errorf("callcenter.conf missing %q:\n%s", want, body)
		}
	}

	// 3) sofia.conf external profile -> returns enabled gateways only
	w = httptest.NewRecorder()
	form = url.Values{"section": {"configuration"}, "key_value": {"sofia.conf"}, "profile": {"external"}}
	r.ServeHTTP(w, fsXMLRequest(form, "fs", "tok-123"))
	body = w.Body.String()
	assertValidXML(t, body)
	if !strings.Contains(body, `<gateway name="gw-active">`) || strings.Contains(body, "gw-disabled") {
		t.Errorf("sofia.conf external gateways unexpected:\n%s", body)
	}

	// 4) sofia.conf internal profile -> must fall back to disk internal.xml
	w = httptest.NewRecorder()
	form = url.Values{"section": {"configuration"}, "key_value": {"sofia.conf"}, "profile": {"internal"}}
	r.ServeHTTP(w, fsXMLRequest(form, "fs", "tok-123"))
	if !strings.Contains(w.Body.String(), `<result status="not found"/>`) {
		t.Errorf("sofia.conf internal must return not found:\n%s", w.Body.String())
	}

	// 5) unknown config -> not found (zero regression)
	w = httptest.NewRecorder()
	form = url.Values{"section": {"configuration"}, "key_value": {"switch.conf"}}
	r.ServeHTTP(w, fsXMLRequest(form, "fs", "tok-123"))
	if !strings.Contains(w.Body.String(), `<result status="not found"/>`) {
		t.Errorf("switch.conf must return not found:\n%s", w.Body.String())
	}

	if got := testutil.ToFloat64(m.XMLCurlRequestsTotal.WithLabelValues("configuration", "hit")); got != 3 {
		t.Errorf("configuration hit count = %v, want 3", got)
	}
	if got := testutil.ToFloat64(m.XMLCurlRequestsTotal.WithLabelValues("configuration", "not_found")); got != 2 {
		t.Errorf("configuration not_found count = %v, want 2", got)
	}
}

func TestFSXMLDialplanDynamicRoutesAndStaticFallback(t *testing.T) {
	cfg := &fakeXMLConfigStore{
		timeRoutes: []store.CCTimeRoute{{
			Name: "workhours", AccessNumber: "7000", Wdays: "2-6", TimeRanges: "09:00-18:00", OpenTarget: "5001", ClosedTarget: "1002",
		}},
		queues: []store.CCQueue{{
			Name: "sales", AccessNumber: "5001", Strategy: "ring-all",
		}},
		ivrs: []store.IVRMenu{{
			Name: "main", AccessNumber: "6000",
			Entries: `[{"digits":"2","action":"collect","target":"4:6:8000:enter.wav:1001"}]`,
		}},
		conferences: []store.CCConference{{
			Name: "board", Number: "3001", AutoRecord: true,
		}},
		ringGroups: []store.CCRingGroup{{
			Name: "team", AccessNumber: "8000", Strategy: "simultaneous", Exts: "1000,1001",
		}},
		gateways: []store.Gateway{
			{Name: "gw-cheap", DialPrefix: "9", Prepend: "0086", RatePerMin: 10, Realm: "sip.a.test"},
			{Name: "gw-exp", DialPrefix: "9", Prepend: "0086", RatePerMin: 30, Realm: "sip.b.test"},
			{Name: "gw-off", DialPrefix: "8", Realm: "sip.off.test", Disabled: true},
		},
	}
	m := metrics.New()
	r := newFSXMLFullServer("tok-123", fakeExtStore{}, cfg, m)

	hitCases := []struct {
		name string
		dest string
		want []string
	}{
		{"time route", "7000", []string{`extension name="tr_workhours_open1"`, `extension name="tr_workhours_closed"`}},
		{"cc queue", "5001", []string{`extension name="ccq_sales"`, `RECORD_STEREO=true`, `cc_record_path=`}},
		{"ivr menu", "6000", []string{`extension name="ivr_main"`, `application="ivr" data="main"`}},
		{"ivr collect", "cccollect_main_2", []string{`extension name="cccollect_main_2"`, `play_and_get_digits`}},
		{"conference", "3001", []string{`extension name="conf_board"`, `RECORD_STEREO=true`, `board@default`}},
		{"ring group", "8000", []string{`extension name="rg_team"`, `RECORD_STEREO=true`, `user/1000,user/1001`}},
		{"lcr gateway", "913800138000", []string{`extension name="gw_out_p9"`, `cc_gateway=gw-cheap`, `sofia/gateway/gw-cheap/0086$1|sofia/gateway/gw-exp/0086$1`}},
	}
	for _, tc := range hitCases {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{
				"section":                   {"dialplan"},
				"Caller-Context":            {"default"},
				"Caller-Destination-Number": {tc.dest},
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, fsXMLRequest(form, "fs", "tok-123"))
			if w.Code != http.StatusOK {
				t.Fatalf("code=%d", w.Code)
			}
			body := w.Body.String()
			assertValidXML(t, body)
			for _, want := range tc.want {
				if !strings.Contains(body, want) {
					t.Errorf("dest %s missing %q:\n%s", tc.dest, want, body)
				}
			}
		})
	}

	missCases := []struct {
		name string
		ctx  string
		dest string
	}{
		{"static local extension", "default", "1001"},
		{"static demo queue", "default", "5000"},
		{"disabled gateway prefix", "default", "813800138000"},
		{"public inbound context", "public", "5001"},
	}
	for _, tc := range missCases {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{
				"section":                   {"dialplan"},
				"Caller-Context":            {tc.ctx},
				"Caller-Destination-Number": {tc.dest},
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, fsXMLRequest(form, "fs", "tok-123"))
			if !strings.Contains(w.Body.String(), `<result status="not found"/>`) {
				t.Errorf("expected not found for %s/%s:\n%s", tc.ctx, tc.dest, w.Body.String())
			}
		})
	}

	if got := testutil.ToFloat64(m.XMLCurlRequestsTotal.WithLabelValues("dialplan", "hit")); got != float64(len(hitCases)) {
		t.Errorf("dialplan hit count = %v, want %d", got, len(hitCases))
	}
	if got := testutil.ToFloat64(m.XMLCurlRequestsTotal.WithLabelValues("dialplan", "not_found")); got != float64(len(missCases)) {
		t.Errorf("dialplan not_found count = %v, want %d", got, len(missCases))
	}
}

func TestFSXMLMultiTenantDomainSanitizationAndTenantLimitDialplan(t *testing.T) {
	exts := fakeExtStore{
		"2001": {Ext: "2001", Password: "test-secret-password", Label: "Tenant Agent"},
	}
	cfg := &fakeXMLConfigStore{
		queues: []store.CCQueue{{
			Name: "support", AccessNumber: "5001", Strategy: "ring-all",
		}},
	}
	r := newFSXMLFullServer("tok-mt", exts, cfg, metrics.New())

	// 1. Valid multi-tenant SIP domains are honored verbatim and populate cc_tenant_domain.
	for _, dom := range []string{"acme.sip.example.com", "tenant-1.pbx.local", "10.0.0.5"} {
		form := url.Values{
			"section": {"directory"},
			"user":    {"2001"},
			"domain":  {dom},
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, fsXMLRequest(form, "fs", "tok-mt"))
		if w.Code != http.StatusOK {
			t.Fatalf("domain=%q code=%d", dom, w.Code)
		}
		body := w.Body.String()
		assertValidXML(t, body)
		if !strings.Contains(body, `<domain name="`+dom+`">`) {
			t.Errorf("expected <domain name=%q> in:\n%s", dom, body)
		}
		if !strings.Contains(body, `<variable name="cc_tenant_domain" value="`+dom+`"/>`) {
			t.Errorf("expected cc_tenant_domain=%q variable in:\n%s", dom, body)
		}
	}

	// 2. Empty or malicious/invalid domain inputs fall back cleanly to $${domain}.
	for _, badDom := range []string{"", "   ", `evil"><script>`, "bad domain", "../etc/passwd", "-bad.example.com", "foo..bar.com", "sip.example.com:5060"} {
		form := url.Values{
			"section": {"directory"},
			"user":    {"2001"},
			"domain":  {badDom},
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, fsXMLRequest(form, "fs", "tok-mt"))
		body := w.Body.String()
		assertValidXML(t, body)
		if !strings.Contains(body, `<domain name="$${domain}">`) {
			t.Errorf("bad domain %q should fall back to $${domain}, got:\n%s", badDom, body)
		}
		if strings.Contains(body, `cc_tenant_domain`) {
			t.Errorf("fallback domain should not emit cc_tenant_domain for %q:\n%s", badDom, body)
		}
	}

	// 3. Dynamic dialplan mirrors 28_tenant_limit.xml mod_hash per-tenant concurrency limit.
	form := url.Values{
		"section":                   {"dialplan"},
		"Caller-Context":            {"default"},
		"Caller-Destination-Number": {"5001"},
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, fsXMLRequest(form, "fs", "tok-mt"))
	body := w.Body.String()
	assertValidXML(t, body)
	for _, want := range []string{
		`<extension name="cc_tenant_concurrency_limit" continue="true">`,
		`field="${cc_tenant_max_calls}" expression="^[1-9]\d*$"`,
		`<action application="limit" data="hash cc_tenant_${cc_tenant_domain} ${cc_tenant_id} ${cc_tenant_max_calls} !USER_BUSY"/>`,
		`<extension name="ccq_support">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dynamic dialplan missing %q:\n%s", want, body)
		}
	}
}
