package session

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadNetscapeCookies(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "cookies.txt")
	content := "# Netscape HTTP Cookie File\n#HttpOnly_.facebook.com\tTRUE\t/\tTRUE\t1793166707\txs\tabc123\n.facebook.com\tTRUE\t/\tTRUE\t1808395922\tc_user\t12345\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write cookie fixture: %v", err)
	}

	cookies, err := LoadNetscapeCookies(path)
	if err != nil {
		t.Fatalf("LoadNetscapeCookies returned error: %v", err)
	}

	if len(cookies) != 2 {
		t.Fatalf("expected 2 cookies, got %d", len(cookies))
	}

	if got := cookies[0].Name; got != "xs" {
		t.Fatalf("expected first cookie xs, got %q", got)
	}
	if !cookies[0].HttpOnly {
		t.Fatalf("expected first cookie to be HttpOnly")
	}
	if cookies[1].Expires.Before(time.Unix(1800000000, 0)) {
		t.Fatalf("expected second cookie expiry to be parsed, got %v", cookies[1].Expires)
	}
}

func TestValidateCookies(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 4, 23, 0, 0, 0, 0, time.UTC)
	cookies := []*http.Cookie{
		{Name: "c_user", Value: "12345", Expires: now.Add(24 * time.Hour)},
		{Name: "xs", Value: "abcd", Expires: now.Add(24 * time.Hour)},
	}

	if err := ValidateCookies(cookies, now); err != nil {
		t.Fatalf("ValidateCookies returned error: %v", err)
	}
}

func TestValidateCookiesMissingRequired(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 4, 23, 0, 0, 0, 0, time.UTC)
	cookies := []*http.Cookie{
		{Name: "c_user", Value: "12345", Expires: now.Add(24 * time.Hour)},
	}

	err := ValidateCookies(cookies, now)
	if err == nil || !strings.Contains(err.Error(), `"xs"`) {
		t.Fatalf("expected missing xs error, got %v", err)
	}
}

func TestValidateCookiesExpired(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 4, 23, 0, 0, 0, 0, time.UTC)
	cookies := []*http.Cookie{
		{Name: "c_user", Value: "12345", Expires: now.Add(-time.Hour)},
		{Name: "xs", Value: "abcd", Expires: now.Add(24 * time.Hour)},
	}

	err := ValidateCookies(cookies, now)
	if err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expected expiry error, got %v", err)
	}
}

func TestSaveNetscapeCookiesRoundTrip(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "cookies.txt")
	now := time.Date(2026, 4, 23, 0, 0, 0, 0, time.UTC)
	source := []*http.Cookie{
		{
			Name:     "xs",
			Value:    "abcd",
			Domain:   ".facebook.com",
			Path:     "/",
			Secure:   true,
			HttpOnly: true,
			Expires:  now.Add(24 * time.Hour),
		},
		{
			Name:    "c_user",
			Value:   "12345",
			Domain:  ".facebook.com",
			Path:    "/",
			Secure:  true,
			Expires: now.Add(24 * time.Hour),
		},
	}

	if err := SaveNetscapeCookies(path, source); err != nil {
		t.Fatalf("SaveNetscapeCookies returned error: %v", err)
	}

	loaded, err := LoadNetscapeCookies(path)
	if err != nil {
		t.Fatalf("LoadNetscapeCookies returned error: %v", err)
	}
	if len(loaded) != 2 {
		t.Fatalf("expected 2 cookies, got %d", len(loaded))
	}
	if FindCookie(loaded, "xs") == nil {
		t.Fatalf("expected xs cookie after roundtrip")
	}
	if FindCookie(loaded, "c_user") == nil {
		t.Fatalf("expected c_user cookie after roundtrip")
	}
}
