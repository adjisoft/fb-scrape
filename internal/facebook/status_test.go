package facebook

import (
	"testing"

	"fb-scrape/internal/output"
)

func TestClassifySessionStatus(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		currentURL string
		title      string
		body       string
		expected   output.SessionStatus
	}{
		{
			name:       "ready",
			currentURL: "https://www.facebook.com/zuck",
			title:      "Profile",
			body:       "Create a post Friends About",
			expected:   output.SessionStatusReady,
		},
		{
			name:       "login required",
			currentURL: "https://www.facebook.com/login/",
			title:      "Facebook - log in or sign up",
			body:       "Log in to Facebook",
			expected:   output.SessionStatusLoginRequired,
		},
		{
			name:       "logged out profile overlay",
			currentURL: "https://www.facebook.com/people/Ikhsan/pfbid123/",
			title:      "Ikhsan",
			body:       "See more on Facebook Email address or phone number Password Log in Forgotten password? or Create new account",
			expected:   output.SessionStatusLoginRequired,
		},
		{
			name:       "session expired",
			currentURL: "https://www.facebook.com/login/",
			title:      "Session expired",
			body:       "Your session has expired. Please log in again.",
			expected:   output.SessionStatusSessionExpired,
		},
		{
			name:       "checkpoint",
			currentURL: "https://www.facebook.com/checkpoint/123",
			title:      "Security Check",
			body:       "Confirm it's you",
			expected:   output.SessionStatusCheckpoint,
		},
		{
			name:       "temporarily blocked",
			currentURL: "https://www.facebook.com/zuck",
			title:      "Blocked",
			body:       "You can't post right now. Try again later.",
			expected:   output.SessionStatusTemporarilyBlocked,
		},
		{
			name:       "rate limited",
			currentURL: "https://www.facebook.com/zuck",
			title:      "Slow down",
			body:       "Too many attempts. Please slow down.",
			expected:   output.SessionStatusRateLimited,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := ClassifySessionStatus(tc.currentURL, tc.title, tc.body); got != tc.expected {
				t.Fatalf("expected %s, got %s", tc.expected, got)
			}
		})
	}
}

func TestDetectPostingTargetType(t *testing.T) {
	t.Parallel()

	if got := DetectPostingTargetType("https://www.facebook.com/somepage", "Some Page", "Page transparency Manage Page"); got != "page" {
		t.Fatalf("expected page target, got %s", got)
	}
	if got := DetectPostingTargetType("https://www.facebook.com/zuck", "Zuck", "Friends Timeline About intro"); got != "profile" {
		t.Fatalf("expected profile target, got %s", got)
	}
}
