package session

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

type LoginCredentials struct {
	PhoneNumber string `json:"phone_number"`
	Email       string `json:"email"`
}

func LoadCredentials(path string) (LoginCredentials, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return LoginCredentials{}, fmt.Errorf("read creds file: %w", err)
	}

	var creds LoginCredentials
	if err := json.Unmarshal(data, &creds); err != nil {
		return LoginCredentials{}, fmt.Errorf("decode creds file: %w", err)
	}

	creds.PhoneNumber = strings.TrimSpace(creds.PhoneNumber)
	creds.Email = strings.TrimSpace(creds.Email)
	return creds, nil
}

func ValidateCredentials(creds LoginCredentials) error {
	if creds.PhoneNumber == "" && creds.Email == "" {
		return fmt.Errorf("creds file must contain phone_number or email")
	}
	return nil
}

func (c LoginCredentials) PreferredIdentifier() (kind, value string) {
	switch {
	case c.Email != "":
		return "email", c.Email
	case c.PhoneNumber != "":
		return "phone_number", c.PhoneNumber
	default:
		return "", ""
	}
}
