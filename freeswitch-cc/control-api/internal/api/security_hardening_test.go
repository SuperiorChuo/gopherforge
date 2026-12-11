package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/config"
	"github.com/gin-gonic/gin"
)

func TestTokenAuthFailClosedInProduction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	srv := &Server{Cfg: config.Config{AppEnv: "production", APIToken: ""}}
	r := srv.Router()

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/esl/api", strings.NewReader(`{"command":"status"}`)))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("prod empty APIToken status = %d, want 503; body=%s", w.Code, w.Body.String())
	}

	// fs-xml also fails closed in production when APIToken is empty.
	form := url.Values{}
	form.Set("section", "directory")
	form.Set("user", "2001")
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/fs-xml", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("prod fs-xml empty APIToken status = %d, want 503", w.Code)
	}
}

func TestESLAPIRejectsControlCharInjection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	srv := &Server{Cfg: config.Config{APIToken: "tok"}}
	r := srv.Router()

	for _, cmd := range []string{
		"status\n\napi hupall",
		"status\r\nhupall",
		"show channels\x00evil",
		"version\n",
	} {
		body := `{"command":` + quoteJSON(cmd) + `}`
		req := httptest.NewRequest(http.MethodPost, "/v1/esl/api", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CC-Token", "tok")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("cmd %q: status = %d, want 400; body=%s", cmd, w.Code, w.Body.String())
		}
	}
}

func TestUpdateExtensionRejectsTraversalAndMismatch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	srv := &Server{Cfg: config.Config{APIToken: "tok", ExtDir: t.TempDir()}}
	r := srv.Router()

	cases := []struct {
		name string
		path string
		body string
	}{
		{"path traversal ext", "/v1/extensions/..%2Fevil", `{"password":"abcd1234"}`},
		{"mismatched body ext", "/v1/extensions/2001", `{"ext":"../../etc/cron","password":"abcd1234"}`},
		{"mismatched numeric ext", "/v1/extensions/2001", `{"ext":"2002","password":"abcd1234"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-CC-Token", "tok")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest && w.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 400/404; body=%s", w.Code, w.Body.String())
			}
		})
	}
}

func quoteJSON(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, "\r", `\r`)
	s = strings.ReplaceAll(s, "\x00", `\u0000`)
	return `"` + s + `"`
}
