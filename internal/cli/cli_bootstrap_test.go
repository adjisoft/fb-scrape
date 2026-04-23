package cli

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadValidatedCookiesUsesValidCookies(t *testing.T) {
	t.Parallel()

	cookies := []*http.Cookie{
		{Name: "c_user", Value: "12345"},
		{Name: "xs", Value: "abcd"},
	}

	got, err := loadValidatedCookies(commonFlags{
		Cookies: filepath.Join(t.TempDir(), "cookies.txt"),
	}, cookieDeps{
		loadCookies: func(path string) ([]*http.Cookie, error) {
			return cookies, nil
		},
		validateCookies: func(cookies []*http.Cookie, now time.Time) error {
			return nil
		},
	})
	if err != nil {
		t.Fatalf("loadValidatedCookies returned error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 cookies, got %d", len(got))
	}
}

func TestLoadValidatedCookiesReturnsLoadError(t *testing.T) {
	t.Parallel()

	loadErr := errors.New("open cookies file: file does not exist")
	_, err := loadValidatedCookies(commonFlags{
		Cookies: filepath.Join(t.TempDir(), "cookies.txt"),
	}, cookieDeps{
		loadCookies: func(path string) ([]*http.Cookie, error) {
			return nil, loadErr
		},
		validateCookies: func(cookies []*http.Cookie, now time.Time) error {
			return nil
		},
	})
	if !errors.Is(err, loadErr) {
		t.Fatalf("expected load error, got %v", err)
	}
}

func TestLoadValidatedCookiesReturnsValidationError(t *testing.T) {
	t.Parallel()

	_, err := loadValidatedCookies(commonFlags{
		Cookies: filepath.Join(t.TempDir(), "cookies.txt"),
	}, cookieDeps{
		loadCookies: func(path string) ([]*http.Cookie, error) {
			return []*http.Cookie{{Name: "c_user", Value: "12345"}}, nil
		},
		validateCookies: func(cookies []*http.Cookie, now time.Time) error {
			return errors.New("required cookie \"xs\" is missing")
		},
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "invalid cookies in") {
		t.Fatalf("expected invalid cookies wrapper, got %v", err)
	}
}
