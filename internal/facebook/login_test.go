package facebook

import (
	"errors"
	"testing"

	"fb-scrape/internal/session"
)

type stubPrompter struct {
	texts     []string
	passwords []string
}

func (s *stubPrompter) PromptText(label string) (string, error) {
	if len(s.texts) == 0 {
		return "", errors.New("no text values left")
	}
	value := s.texts[0]
	s.texts = s.texts[1:]
	return value, nil
}

func (s *stubPrompter) PromptPassword(label string) (string, error) {
	if len(s.passwords) == 0 {
		return "", errors.New("no password values left")
	}
	value := s.passwords[0]
	s.passwords = s.passwords[1:]
	return value, nil
}

func TestDetectLoginFailure(t *testing.T) {
	t.Parallel()

	if got := detectLoginFailure("The password you entered is incorrect."); got == "" {
		t.Fatalf("expected password rejection to be detected")
	}
	if got := detectLoginFailure("Semua baik-baik saja."); got != "" {
		t.Fatalf("expected no login failure, got %q", got)
	}
}

func TestEnsureLoginIdentifierUsesCredsFirst(t *testing.T) {
	t.Parallel()

	state := &loginState{}
	kind, value, err := ensureLoginIdentifier(session.LoginCredentials{
		Email:       "user@example.com",
		PhoneNumber: "08123",
	}, state, &stubPrompter{})
	if err != nil {
		t.Fatalf("ensureLoginIdentifier returned error: %v", err)
	}
	if kind != "email" || value != "user@example.com" {
		t.Fatalf("unexpected identifier %s %s", kind, value)
	}
}

func TestEnsureLoginIdentifierPromptsWhenMissing(t *testing.T) {
	t.Parallel()

	state := &loginState{}
	kind, value, err := ensureLoginIdentifier(session.LoginCredentials{}, state, &stubPrompter{
		texts: []string{"08123456789"},
	})
	if err != nil {
		t.Fatalf("ensureLoginIdentifier returned error: %v", err)
	}
	if kind != "phone_number" || value != "08123456789" {
		t.Fatalf("unexpected identifier %s %s", kind, value)
	}
}
