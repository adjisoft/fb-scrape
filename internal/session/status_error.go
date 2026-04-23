package session

import (
	"fmt"

	"fb-scrape/internal/output"
)

type StatusError struct {
	Status output.SessionStatus
	Err    error
}

func (e *StatusError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		return string(e.Status)
	}
	if e.Status == "" {
		return e.Err.Error()
	}
	return fmt.Sprintf("%s: %v", e.Status, e.Err)
}

func (e *StatusError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}
