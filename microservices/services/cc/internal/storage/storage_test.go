package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

func TestCleanKey(t *testing.T) {
	good := map[string]string{
		"cc/recordings/2/2026/07/call-1.wav":  "cc/recordings/2/2026/07/call-1.wav",
		"/cc/recordings/2/2026/07/call-1.wav": "cc/recordings/2/2026/07/call-1.wav",
		"cc\\recordings\\a.wav":               "cc/recordings/a.wav",
	}
	for in, want := range good {
		got, err := CleanKey(in)
		if err != nil || got != want {
			t.Fatalf("CleanKey(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "/", ".", "..", "../secret.wav", "cc/../../secret.wav"} {
		if _, err := CleanKey(bad); err == nil {
			t.Fatalf("CleanKey(%q) expected error, got nil", bad)
		}
	}
}

func TestRecordingObjectKey(t *testing.T) {
	at := time.Date(2026, 7, 17, 15, 0, 0, 0, time.UTC)
	got := RecordingObjectKey(42, "fee34799-dc2c-4b04-94aa-4aeec9891d3c", at)
	want := "cc/recordings/42/2026/07/fee34799-dc2c-4b04-94aa-4aeec9891d3c.wav"
	if got != want {
		t.Fatalf("RecordingObjectKey = %q, want %q", got, want)
	}
	// Traversal characters stripped and tenant 0 normalized to 1.
	gotSanitized := RecordingObjectKey(0, "../evil/call_1", at)
	if gotSanitized != "cc/recordings/1/2026/07/evilcall_1.wav" {
		t.Fatalf("sanitized key = %q", gotSanitized)
	}
}

func TestMemoryStoreCRUDAndConcurrentAccess(t *testing.T) {
	ms := NewMemoryStore()
	ctx := context.Background()
	key := "cc/recordings/1/2026/07/call-mem.wav"
	payload := []byte("RIFF0123456789WAVE")

	if _, _, err := ms.Open(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Open missing err = %v, want ErrNotFound", err)
	}
	if err := ms.Put(ctx, key, bytes.NewReader(payload), int64(len(payload)), "audio/wav"); err != nil {
		t.Fatalf("Put: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rsc, meta, err := ms.Open(ctx, key)
			if err != nil {
				t.Errorf("Open: %v", err)
				return
			}
			defer func() { _ = rsc.Close() }()
			if meta.Size != int64(len(payload)) || meta.ContentType != "audio/wav" {
				t.Errorf("meta = %+v", meta)
			}
			if _, err := rsc.Seek(4, io.SeekStart); err != nil {
				t.Errorf("Seek: %v", err)
			}
			got, _ := io.ReadAll(rsc)
			if string(got) != "0123456789WAVE" {
				t.Errorf("partial read = %q", string(got))
			}
		}()
	}
	wg.Wait()

	if err := ms.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, _, err := ms.Open(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Open after delete err = %v, want ErrNotFound", err)
	}
}
