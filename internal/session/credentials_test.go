package session

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadCredentials(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "creds.json")
	content := `{"phone_number":"08123456789","email":"user@example.com"}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write creds fixture: %v", err)
	}

	creds, err := LoadCredentials(path)
	if err != nil {
		t.Fatalf("LoadCredentials returned error: %v", err)
	}
	if creds.PhoneNumber != "08123456789" {
		t.Fatalf("unexpected phone number: %s", creds.PhoneNumber)
	}
	if creds.Email != "user@example.com" {
		t.Fatalf("unexpected email: %s", creds.Email)
	}
}

func TestLoadCredentialsInvalidJSON(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "creds.json")
	content := "{ invalid }"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write creds fixture: %v", err)
	}

	if _, err := LoadCredentials(path); err == nil {
		t.Fatalf("expected invalid json error")
	}
}

func TestValidateCredentials(t *testing.T) {
	t.Parallel()

	if err := ValidateCredentials(LoginCredentials{Email: "user@example.com"}); err != nil {
		t.Fatalf("expected email-only credentials to validate: %v", err)
	}
	if err := ValidateCredentials(LoginCredentials{PhoneNumber: "08123"}); err != nil {
		t.Fatalf("expected phone-only credentials to validate: %v", err)
	}
	if err := ValidateCredentials(LoginCredentials{}); err == nil {
		t.Fatalf("expected empty credentials to fail validation")
	}
}

func TestPreferredIdentifier(t *testing.T) {
	t.Parallel()

	kind, value := (LoginCredentials{Email: "user@example.com", PhoneNumber: "08123"}).PreferredIdentifier()
	if kind != "email" || value != "user@example.com" {
		t.Fatalf("expected email preferred, got %s %s", kind, value)
	}
}
