package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/cc/internal/config"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"gorm.io/gorm"
)

func TestWave3RecordingRangeStreaming(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/recordings/range_test.wav" {
			if r.Header.Get("Range") == "bytes=0-3" {
				w.Header().Set("Content-Type", "audio/wav")
				w.Header().Set("Accept-Ranges", "bytes")
				w.Header().Set("Content-Range", "bytes 0-3/11")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write([]byte("RIFF"))
				return
			}
			w.Header().Set("Content-Type", "audio/wav")
			w.Header().Set("Accept-Ranges", "bytes")
			_, _ = w.Write([]byte("RIFFfakewav"))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer upstream.Close()

	r := newFSTestRouter(t, upstream.URL)
	w := httptest.NewRecorder()
	req := asAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/fs/recordings/range_test.wav", nil))
	req.Header.Set("Range", "bytes=0-3")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusPartialContent {
		t.Fatalf("want 206 Partial Content, got %d body=%s", w.Code, w.Body.String())
	}
	if w.Header().Get("Content-Range") != "bytes 0-3/11" {
		t.Fatalf("Content-Range=%q", w.Header().Get("Content-Range"))
	}
	if w.Body.String() != "RIFF" {
		t.Fatalf("partial body=%q", w.Body.String())
	}
}

func TestWave3WebPhoneConfigAndTenantFSFilter(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/extensions":
			_, _ = w.Write([]byte(`{"total":2,"list":[{"ext":"2001","password":"secretA","label":"A"},{"ext":"2002","password":"secretB","label":"B"}]}`))
		case "/v1/registrations":
			_, _ = w.Write([]byte(`{"total":2,"list":[{"reg_user":"2001"},{"reg_user":"2002"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	r := newFSTestRouter(t, upstream.URL)
	fsTestSrv.SIPDomain = "pbx.example.com"
	fsTestSrv.SIPWSSURL = "wss://pbx.example.com:7443"
	r.GET("/api/v1/cc/webphone/config", fsTestSrv.WebPhoneConfig)

	if err := fsTestSrv.Store.DB().Create(&store.Agent{TenantID: 2, UserID: 9, Extension: "2001", DisplayName: "Alice"}).Error; err != nil {
		t.Fatalf("seed agent: %v", err)
	}

	// WebPhone config returns ONLY bound agent's own password
	w := httptest.NewRecorder()
	r.ServeHTTP(w, asTenantAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/webphone/config", nil), "2"))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"sip_password":"secretA"`) || strings.Contains(w.Body.String(), "secretB") {
		t.Fatalf("webphone config: code=%d body=%s", w.Code, w.Body.String())
	}

	// Explicit ICEServersJSON="[]" overrides default STUN (LAN deployment)
	fsTestSrv.ICEServersJSON = "[]"
	w = httptest.NewRecorder()
	r.ServeHTTP(w, asTenantAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/webphone/config", nil), "2"))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ice_servers":[]`) {
		t.Fatalf("webphone empty ice override: code=%d body=%s", w.Code, w.Body.String())
	}
	fsTestSrv.ICEServersJSON = ""

	// FSExtensions for tenant 2 returns ONLY 2001 and strips password
	w = httptest.NewRecorder()
	r.ServeHTTP(w, asTenantAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/fs/extensions", nil), "2"))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ext":"2001"`) || strings.Contains(w.Body.String(), "2002") || strings.Contains(w.Body.String(), "secretA") {
		t.Fatalf("tenant extensions: code=%d body=%s", w.Code, w.Body.String())
	}

	// FSRegistrations for tenant 2 returns ONLY 2001
	w = httptest.NewRecorder()
	r.ServeHTTP(w, asTenantAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/fs/registrations", nil), "2"))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"reg_user":"2001"`) || strings.Contains(w.Body.String(), "2002") {
		t.Fatalf("tenant registrations: code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestWave3SemanticLLMAndAutoQCAndTenantKeywords(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&store.Call{}, &store.CCTranscript{}, &store.CCQcKeyword{}, &store.CCQcResult{}, &store.CCTranscribeJob{}, &store.CCVoiceNotify{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]string{
						"content": `{"llm_score":84,"summary":"坐席耐心核对订单并礼貌结束通话","sentiment":"positive","compliance_issues":[],"highlights":["礼貌问候","快速定位问题"]}`,
					},
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer llmSrv.Close()

	st := store.NewWithDB(db)
	srv := &Server{
		Store:         st,
		FS:            fsclient.New("http://fs.local", "tok"),
		Speech:        config.NewSpeechReader(nil, config.SpeechSettings{ASRURL: "http://asr.local", ASRModel: "whisper-1"}),
		AutoQCEnabled: true,
		QCLLMURL:      llmSrv.URL,
		QCLLMKey:      "test-key",
		QCLLMModel:    "gpt-4o-mini",
	}

	// 1. 两个租户可以定义相同的质检关键词（复合唯一索引）
	if err := st.CreateKeyword(context.Background(), &store.CCQcKeyword{TenantID: 1, Word: "您好", Type: "required"}); err != nil {
		t.Fatalf("t1 keyword: %v", err)
	}
	if err := st.CreateKeyword(context.Background(), &store.CCQcKeyword{TenantID: 2, Word: "您好", Type: "required"}); err != nil {
		t.Fatalf("t2 keyword: %v", err)
	}

	// 2. 语义 LLM 质检 + 话者分离
	segs := `[{"start":0.0,"end":2.5,"text":"您好，请问有什么可以帮您"},{"start":4.0,"end":7.2,"text":"我想查一下物流进度"}]`
	score, hits, err := srv.runQcWithSegments(context.Background(), 1, "11111111-1111-1111-1111-111111111111", "您好，请问有什么可以帮您\n我想查一下物流进度", segs)
	if err != nil {
		t.Fatalf("runQcWithSegments: %v", err)
	}
	if score != 92 { // (100 + 84) / 2
		t.Fatalf("blended score = %d, want 92", score)
	}
	if len(hits) != 1 || hits[0].Count != 1 {
		t.Fatalf("hits = %+v", hits)
	}
	qcRes, err := st.GetQcResult(context.Background(), 1, "11111111-1111-1111-1111-111111111111")
	if err != nil {
		t.Fatalf("GetQcResult: %v", err)
	}
	if qcRes.QcMode != "llm+keyword" || qcRes.LLMScore == nil || *qcRes.LLMScore != 84 || !strings.Contains(qcRes.LLMSummary, "坐席耐心") {
		t.Fatalf("qcRes = %+v", qcRes)
	}
	if !strings.Contains(qcRes.SpeakerAnalysisJSON, `"turn_count":2`) {
		t.Fatalf("speaker analysis = %s", qcRes.SpeakerAnalysisJSON)
	}

	// 3. AutoQC 对常规挂机录音自动入队转写任务
	srv.maybeEnqueueVoiceQC(context.Background(), &store.Call{
		TenantID:  1,
		CallID:    "22222222-2222-2222-2222-222222222222",
		Recording: "/var/lib/freeswitch/recordings/auto_qc_test.wav",
	})
	job, err := st.GetTranscribeJobByCall(context.Background(), 1, "22222222-2222-2222-2222-222222222222")
	if err != nil || job == nil || job.RecordingFile != "auto_qc_test.wav" {
		t.Fatalf("auto qc job = %+v err=%v", job, err)
	}
}
