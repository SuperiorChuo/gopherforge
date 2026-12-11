package fsclient

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStreamWithHeadersUsesRequestContextWithoutShortClientTimeout(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-CC-Token") != "tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Range") != "bytes=0-3" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("RIFF"))
	}))
	defer ts.Close()

	c := New(ts.URL, "tok")
	if c.streamHTTP == nil || c.streamHTTP.Timeout != 0 {
		t.Fatalf("streamHTTP.Timeout = %v, want 0 (governed by request context)", c.streamHTTP.Timeout)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := c.StreamWithHeaders(ctx, "/v1/recordings/a.wav", map[string]string{"Range": "bytes=0-3"})
	if err != nil {
		t.Fatalf("StreamWithHeaders: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent || string(body) != "RIFF" {
		t.Fatalf("got status=%d body=%q", resp.StatusCode, string(body))
	}

	// Verify canceled context aborts stream request cleanly.
	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if _, err := c.StreamWithHeaders(canceledCtx, "/v1/recordings/a.wav", nil); err == nil {
		t.Fatal("expected error for canceled context")
	}
}
