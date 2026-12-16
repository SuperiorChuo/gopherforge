package storage

import "testing"

func TestSafeContentTypeIgnoresClientFallbackAndBlocksUnsafeTypes(t *testing.T) {
	cases := []struct {
		key      string
		fallback string
		want     string
	}{
		{key: "202612/a.txt", fallback: "text/html", want: "text/plain; charset=utf-8"},
		{key: "202612/b.png", fallback: "text/html; charset=utf-8", want: "image/png"},
		{key: "202612/c.html", fallback: "text/html", want: "application/octet-stream"},
		{key: "202612/d.svg", fallback: "image/svg+xml", want: "application/octet-stream"},
		{key: "202612/e.js", fallback: "application/javascript", want: "application/octet-stream"},
		{key: "202612/f.docx", fallback: "text/html", want: "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{key: "202612/g.mp4", fallback: "", want: "video/mp4"},
		{key: "202612/h.mp3", fallback: "", want: "audio/mpeg"},
		{key: "202612/i.unknown", fallback: "text/html", want: "application/octet-stream"},
	}

	for _, tc := range cases {
		got := contentTypeFor(tc.key, tc.fallback)
		if got != tc.want {
			t.Errorf("contentTypeFor(%q, %q) = %q, want %q", tc.key, tc.fallback, got, tc.want)
		}
	}
}

func TestIsUnsafeContentType(t *testing.T) {
	unsafe := []string{
		"text/html",
		"text/html; charset=utf-8",
		"application/xhtml+xml",
		"image/svg+xml",
		"text/xml; charset=utf-8",
		"application/xml",
		"text/javascript",
		"application/javascript",
		"application/rss+xml",
	}
	for _, ct := range unsafe {
		if !IsUnsafeContentType(ct) {
			t.Errorf("IsUnsafeContentType(%q) = false, want true", ct)
		}
	}

	safe := []string{
		"text/plain; charset=utf-8",
		"image/png",
		"image/jpeg",
		"application/pdf",
		"application/zip",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/octet-stream",
	}
	for _, ct := range safe {
		if IsUnsafeContentType(ct) {
			t.Errorf("IsUnsafeContentType(%q) = true, want false", ct)
		}
	}
}
