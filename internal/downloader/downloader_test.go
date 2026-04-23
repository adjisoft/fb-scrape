package downloader

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"fb-scrape/internal/output"
)

func TestDownloadMediaRemovesPartialFilesOnCopyError(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Fatalf("response writer does not support hijack")
		}
		conn, buf, err := hj.Hijack()
		if err != nil {
			t.Fatalf("hijack response: %v", err)
		}
		defer conn.Close()

		if _, err := buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: image/jpeg\r\nContent-Length: 100\r\n\r\nshort"); err != nil {
			t.Fatalf("write raw response: %v", err)
		}
		if err := buf.Flush(); err != nil {
			t.Fatalf("flush raw response: %v", err)
		}
	}))
	defer server.Close()

	jobDir := t.TempDir()
	files, errs := DownloadMedia(context.Background(), server.Client(), jobDir, []output.Media{{
		Type: "image",
		URL:  server.URL + "/broken.jpg",
	}})
	if len(files) != 0 {
		t.Fatalf("expected no downloaded files, got %d", len(files))
	}
	if len(errs) != 1 {
		t.Fatalf("expected one download error, got %d", len(errs))
	}

	matches, err := filepath.Glob(filepath.Join(jobDir, "media", "*"))
	if err != nil {
		t.Fatalf("glob media dir: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("expected partial file cleanup, found %v", matches)
	}

	if _, err := os.Stat(filepath.Join(jobDir, "media")); err != nil {
		t.Fatalf("expected media directory to exist: %v", err)
	}
}
