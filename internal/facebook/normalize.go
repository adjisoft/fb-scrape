package facebook

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
)

var idRe = regexp.MustCompile(`\d{5,}`)

func NormalizeProfileInput(input string) (string, string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", "", fmt.Errorf("profile input is required")
	}

	if !strings.Contains(input, "://") {
		username := strings.Trim(strings.TrimSpace(input), "/")
		return "https://www.facebook.com/" + username, username, nil
	}

	u, err := url.Parse(input)
	if err != nil {
		return "", "", fmt.Errorf("parse profile input: %w", err)
	}
	if u.Host == "" {
		return "", "", fmt.Errorf("invalid profile input")
	}

	u.Scheme = "https"
	host := canonicalHost(u.Host)
	if !isAllowedHost(host, "facebook.com", "fb.com") {
		return "", "", fmt.Errorf("input is not a Facebook URL")
	}
	u.Host = host

	cleanPath := strings.Trim(path.Clean(u.Path), "/")
	query := u.Query()
	u.Path = "/" + cleanPath
	u.RawQuery = ""
	u.Fragment = ""

	username := cleanPath
	if strings.EqualFold(cleanPath, "profile.php") {
		if id := strings.TrimSpace(query.Get("id")); id != "" {
			username = id
			u.RawQuery = query.Encode()
		}
	} else if username == "." || username == "" {
		if id := query.Get("id"); id != "" {
			username = id
		}
	}

	return u.String(), username, nil
}

func NormalizeContentURL(input string) (string, string, string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", "", "", fmt.Errorf("content URL is required")
	}

	u, err := url.Parse(input)
	if err != nil {
		return "", "", "", fmt.Errorf("parse content url: %w", err)
	}
	if u.Scheme == "" {
		u.Scheme = "https"
	}
	if u.Host == "" {
		return "", "", "", fmt.Errorf("invalid Facebook URL")
	}

	u.Host = canonicalHost(u.Host)
	switch {
	case isAllowedHost(u.Host, "facebook.com"):
		u.Host = strings.TrimPrefix(u.Host, "m.")
		u.Host = strings.TrimPrefix(u.Host, "mobile.")
	case isAllowedHost(u.Host, "fb.watch"):
	default:
		return "", "", "", fmt.Errorf("input is not a Facebook content URL")
	}

	contentType := ClassifyContentURL(u)
	facebookID := ExtractFacebookID(u)
	u.Fragment = ""
	return u.String(), contentType, facebookID, nil
}

func NormalizePostingTarget(input string) (string, error) {
	resolved, _, err := NormalizeProfileInput(input)
	if err != nil {
		return "", err
	}
	return resolved, nil
}

func ClassifyContentURL(u *url.URL) string {
	pathValue := strings.ToLower(u.Path)
	switch {
	case strings.Contains(u.Host, "fb.watch"):
		return "reel"
	case strings.Contains(pathValue, "/videos/"):
		return "video"
	case strings.Contains(pathValue, "/reel/"), strings.Contains(pathValue, "/watch/"), u.Query().Get("v") != "":
		return "reel"
	case strings.Contains(pathValue, "/posts/"), strings.Contains(pathValue, "/permalink/"), strings.Contains(pathValue, "/story.php"), u.Query().Get("story_fbid") != "", u.Query().Get("fbid") != "":
		return "post"
	default:
		return "unknown"
	}
}

func ExtractFacebookID(u *url.URL) string {
	for _, key := range []string{"story_fbid", "fbid", "v", "id"} {
		if value := strings.TrimSpace(u.Query().Get(key)); value != "" && idRe.MatchString(value) {
			return value
		}
	}

	if match := idRe.FindString(u.Path); match != "" {
		all := idRe.FindAllString(u.Path, -1)
		if len(all) > 0 {
			return all[len(all)-1]
		}
	}

	return ""
}

func canonicalHost(host string) string {
	host = strings.TrimSpace(strings.ToLower(host))
	if idx := strings.Index(host, ":"); idx >= 0 {
		host = host[:idx]
	}
	return host
}

func isAllowedHost(host string, allowed ...string) bool {
	host = canonicalHost(host)
	for _, item := range allowed {
		item = canonicalHost(item)
		if host == item || strings.HasSuffix(host, "."+item) {
			return true
		}
	}
	return false
}

func detectTargetTypeFromURL(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "unknown"
	}

	cleanPath := strings.Trim(strings.ToLower(parsed.Path), "/")
	switch {
	case cleanPath == "":
		return "unknown"
	case strings.HasPrefix(cleanPath, "profile.php"):
		return "profile"
	case slices.Contains([]string{"pages", "pg"}, strings.Split(cleanPath, "/")[0]):
		return "page"
	default:
		return "unknown"
	}
}
