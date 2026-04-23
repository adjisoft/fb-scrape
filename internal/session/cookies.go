package session

import (
	"bufio"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

func LoadNetscapeCookies(path string) ([]*http.Cookie, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open cookies file: %w", err)
	}
	defer file.Close()

	var cookies []*http.Cookie
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "# ") {
			continue
		}

		httpOnly := false
		if strings.HasPrefix(line, "#HttpOnly_") {
			httpOnly = true
			line = strings.TrimPrefix(line, "#HttpOnly_")
		} else if strings.HasPrefix(line, "#") {
			continue
		}

		parts := strings.Split(line, "\t")
		if len(parts) != 7 {
			continue
		}

		expires, err := strconv.ParseInt(parts[4], 10, 64)
		if err != nil {
			continue
		}

		cookies = append(cookies, &http.Cookie{
			Domain:   parts[0],
			Path:     parts[2],
			Secure:   strings.EqualFold(parts[3], "TRUE"),
			HttpOnly: httpOnly,
			Expires:  time.Unix(expires, 0).UTC(),
			Name:     parts[5],
			Value:    parts[6],
		})
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan cookies file: %w", err)
	}
	if len(cookies) == 0 {
		return nil, fmt.Errorf("no cookies loaded from %s", path)
	}
	return cookies, nil
}

func ValidateCookies(cookies []*http.Cookie, now time.Time) error {
	required := []string{"c_user", "xs"}
	for _, name := range required {
		cookie := FindCookie(cookies, name)
		if cookie == nil || strings.TrimSpace(cookie.Value) == "" {
			return fmt.Errorf("required cookie %q is missing", name)
		}
		if !cookie.Expires.IsZero() && cookie.Expires.UTC().Before(now.UTC()) {
			return fmt.Errorf("required cookie %q expired at %s", name, cookie.Expires.UTC().Format(time.RFC3339))
		}
	}
	return nil
}

func FindCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, cookie := range cookies {
		if cookie == nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(cookie.Name), name) {
			return cookie
		}
	}
	return nil
}

func SaveNetscapeCookies(path string, cookies []*http.Cookie) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create cookies dir: %w", err)
	}

	filtered := make([]*http.Cookie, 0, len(cookies))
	for _, cookie := range cookies {
		if cookie == nil {
			continue
		}
		if strings.TrimSpace(cookie.Name) == "" || strings.TrimSpace(cookie.Domain) == "" {
			continue
		}
		filtered = append(filtered, cookie)
	}
	if len(filtered) == 0 {
		return fmt.Errorf("no cookies to save")
	}

	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].Domain != filtered[j].Domain {
			return filtered[i].Domain < filtered[j].Domain
		}
		if filtered[i].Path != filtered[j].Path {
			return filtered[i].Path < filtered[j].Path
		}
		return filtered[i].Name < filtered[j].Name
	})

	tmpPath := path + ".tmp"
	file, err := os.Create(tmpPath)
	if err != nil {
		return fmt.Errorf("create temp cookies file: %w", err)
	}

	writer := bufio.NewWriter(file)
	if _, err := writer.WriteString("# Netscape HTTP Cookie File\n"); err != nil {
		file.Close()
		return fmt.Errorf("write cookies header: %w", err)
	}
	if _, err := writer.WriteString("# https://curl.se/docs/http-cookies.html\n"); err != nil {
		file.Close()
		return fmt.Errorf("write cookies header: %w", err)
	}

	for _, cookie := range filtered {
		domain := strings.TrimSpace(cookie.Domain)
		prefix := ""
		if cookie.HttpOnly {
			prefix = "#HttpOnly_"
		}
		pathValue := firstCookiePath(cookie.Path)
		includeSubdomains := "FALSE"
		if strings.HasPrefix(domain, ".") {
			includeSubdomains = "TRUE"
		}
		secure := "FALSE"
		if cookie.Secure {
			secure = "TRUE"
		}
		expires := "0"
		if !cookie.Expires.IsZero() {
			expires = strconv.FormatInt(cookie.Expires.UTC().Unix(), 10)
		}

		line := strings.Join([]string{
			prefix + domain,
			includeSubdomains,
			pathValue,
			secure,
			expires,
			cookie.Name,
			cookie.Value,
		}, "\t") + "\n"
		if _, err := writer.WriteString(line); err != nil {
			file.Close()
			return fmt.Errorf("write cookie %s: %w", cookie.Name, err)
		}
	}

	if err := writer.Flush(); err != nil {
		file.Close()
		return fmt.Errorf("flush cookies file: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close cookies file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace cookies file: %w", err)
	}
	return nil
}

func firstCookiePath(value string) string {
	if strings.TrimSpace(value) == "" {
		return "/"
	}
	return value
}

func NewHTTPClient(cookies []*http.Cookie, timeout time.Duration) (*http.Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("create cookie jar: %w", err)
	}

	for _, cookie := range cookies {
		scheme := "https"
		host := strings.TrimPrefix(cookie.Domain, ".")
		if host == "" {
			continue
		}

		u, err := url.Parse(scheme + "://" + host)
		if err != nil {
			continue
		}

		jar.SetCookies(u, []*http.Cookie{cookie})
	}

	return &http.Client{
		Jar:     jar,
		Timeout: timeout,
	}, nil
}
