package facebook

import (
	"net/url"
	"strings"

	"fb-scrape/internal/output"
)

func ClassifySessionStatus(currentURL, title, bodyText string) output.SessionStatus {
	currentURL = strings.ToLower(strings.TrimSpace(currentURL))
	title = strings.ToLower(strings.TrimSpace(title))
	bodyText = strings.ToLower(normalizeWhitespace(bodyText))

	hasLoginForm := (containsAny(bodyText,
		"email address or phone number",
		"email address or mobile number",
		"forgotten password",
		"create new account",
		"see more on facebook",
		"alamat email atau nomor telepon",
		"nomor ponsel atau email",
		"lupa kata sandi",
		"buat akun baru",
	) && containsAny(bodyText,
		"password",
		"kata sandi",
		"log in",
		"masuk",
	))

	switch {
	case containsAny(currentURL, "/checkpoint/", "checkpoint=", "/recover/") || containsAny(bodyText, "security check", "confirm it's you", "checkpoint required"):
		return output.SessionStatusCheckpoint
	case containsAny(currentURL, "/login/", "login.php", "/recover/initiate") || hasLoginForm || containsAny(bodyText, "log in to facebook", "login to facebook", "session expired", "your session has expired"):
		if containsAny(bodyText, "session expired", "your session has expired") {
			return output.SessionStatusSessionExpired
		}
		return output.SessionStatusLoginRequired
	case containsAny(bodyText, "try again later", "temporarily blocked", "temporarily restricted", "we limit how often", "you can't post right now"):
		return output.SessionStatusTemporarilyBlocked
	case containsAny(bodyText, "rate limited", "too many times", "slow down", "too many attempts"):
		return output.SessionStatusRateLimited
	case strings.TrimSpace(bodyText) == "" && strings.TrimSpace(title) == "":
		return output.SessionStatusUnknownFailure
	default:
		return output.SessionStatusReady
	}
}

func DetectPostingTargetType(currentURL, title, bodyText string) string {
	if kind := detectTargetTypeFromURL(currentURL); kind != "unknown" {
		return kind
	}

	joined := strings.ToLower(normalizeWhitespace(title + " " + bodyText))
	switch {
	case containsAny(joined, "page transparency", "page insights", "manage page", "new page experience"):
		return "page"
	case containsAny(joined, "friends", "timeline", "about intro"):
		return "profile"
	default:
		return "unknown"
	}
}

func normalizeWhitespace(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func containsAny(value string, candidates ...string) bool {
	for _, item := range candidates {
		if strings.Contains(value, strings.ToLower(item)) {
			return true
		}
	}
	return false
}

func extractCurrentPath(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return parsed.Path
}
