package session

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/storage"
	"github.com/chromedp/chromedp"
)

type BrowserConfig struct {
	Headless   bool
	Executable string
	Persona    *BrowserPersona
}

type BrowserPersona struct {
	UserAgent        string
	AcceptLanguage   string
	Platform         string
	Locale           string
	Timezone         string
	Width            int64
	Height           int64
	DeviceScale      float64
	Mobile           bool
	Touch            bool
	MaxTouchPoints   int64
	ConnectionType   network.ConnectionType
	DownloadBytesSec float64
	UploadBytesSec   float64
	LatencyMs        float64
}

type Browser struct {
	allocCtx context.Context
	cancel   context.CancelFunc
	persona  *BrowserPersona
}

func NewBrowser(parent context.Context, cfg BrowserConfig) (*Browser, error) {
	execPath, err := ResolveBrowserExecutable(cfg.Executable)
	if err != nil {
		return nil, err
	}

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(execPath),
		chromedp.Flag("headless", cfg.Headless),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("no-first-run", true),
		chromedp.Flag("disable-default-apps", true),
		chromedp.Flag("disable-extensions", true),
		chromedp.Flag("disable-blink-features", "AutomationControlled"),
	)

	allocCtx, cancel := chromedp.NewExecAllocator(parent, opts...)
	return &Browser{
		allocCtx: allocCtx,
		cancel:   cancel,
		persona:  cfg.Persona,
	}, nil
}

func (b *Browser) Close() {
	if b != nil && b.cancel != nil {
		b.cancel()
	}
}

func (b *Browser) NewContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := chromedp.NewContext(b.allocCtx)
	if timeout <= 0 {
		return ctx, cancel
	}
	timeoutCtx, timeoutCancel := context.WithTimeout(ctx, timeout)
	return timeoutCtx, func() {
		timeoutCancel()
		cancel()
	}
}

func (b *Browser) PrepareContext(ctx context.Context) error {
	actions := []chromedp.Action{
		network.Enable(),
	}

	if b != nil && b.persona != nil {
		persona := b.persona
		if persona.UserAgent != "" {
			action := emulation.SetUserAgentOverride(persona.UserAgent)
			if persona.AcceptLanguage != "" {
				action = action.WithAcceptLanguage(persona.AcceptLanguage)
			}
			if persona.Platform != "" {
				action = action.WithPlatform(persona.Platform)
			}
			actions = append(actions, action)
		}
		if persona.Width > 0 && persona.Height > 0 {
			scale := persona.DeviceScale
			if scale <= 0 {
				scale = 1
			}
			actions = append(actions, emulation.SetDeviceMetricsOverride(persona.Width, persona.Height, scale, persona.Mobile))
		}
		if persona.Touch {
			touch := emulation.SetTouchEmulationEnabled(true)
			if persona.MaxTouchPoints > 0 {
				touch = touch.WithMaxTouchPoints(persona.MaxTouchPoints)
			}
			actions = append(actions, touch)
		}
		if persona.Locale != "" {
			actions = append(actions, emulation.SetLocaleOverride().WithLocale(persona.Locale))
		}
		if persona.Timezone != "" {
			actions = append(actions, emulation.SetTimezoneOverride(persona.Timezone))
		}
		if persona.ConnectionType != "" || persona.DownloadBytesSec > 0 || persona.UploadBytesSec > 0 || persona.LatencyMs > 0 {
			action := network.OverrideNetworkState(false, persona.LatencyMs, persona.DownloadBytesSec, persona.UploadBytesSec)
			if persona.ConnectionType != "" {
				action = action.WithConnectionType(persona.ConnectionType)
			}
			actions = append(actions, action)
		}
	}

	return chromedp.Run(ctx, actions...)
}

func DefaultAndroidLoginPersona() *BrowserPersona {
	return &BrowserPersona{
		UserAgent:        "Mozilla/5.0 (Linux; Android 13; Pixel 7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/135.0.0.0 Mobile Safari/537.36",
		AcceptLanguage:   "en-US,en;q=0.9,id-ID;q=0.8,id;q=0.7",
		Platform:         "Android",
		Locale:           "en_US",
		Timezone:         "Asia/Jakarta",
		Width:            412,
		Height:           915,
		DeviceScale:      2.625,
		Mobile:           true,
		Touch:            true,
		MaxTouchPoints:   5,
		ConnectionType:   network.ConnectionTypeCellular4g,
		DownloadBytesSec: 20 * 1024 * 1024,
		UploadBytesSec:   10 * 1024 * 1024,
		LatencyMs:        40,
	}
}

func InjectCookies(ctx context.Context, cookies []*http.Cookie) error {
	if err := chromedp.Run(ctx, chromedp.Navigate("about:blank"), network.Enable()); err != nil {
		return fmt.Errorf("initialize browser context: %w", err)
	}

	return chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		chromeCtx := chromedp.FromContext(ctx)
		if chromeCtx == nil || chromeCtx.Browser == nil {
			return fmt.Errorf("browser context is not initialized")
		}

		params := make([]*network.CookieParam, 0, len(cookies))
		for _, cookie := range cookies {
			host := strings.TrimPrefix(strings.TrimSpace(cookie.Domain), ".")
			if host == "" {
				continue
			}

			param := &network.CookieParam{
				Name:       cookie.Name,
				Value:      cookie.Value,
				URL:        "https://" + host + firstNonEmptyPath(cookie.Path),
				Domain:     host,
				Path:       firstNonEmptyPath(cookie.Path),
				Secure:     cookie.Secure,
				HTTPOnly:   cookie.HttpOnly,
				SourcePort: -1,
			}
			if !cookie.Expires.IsZero() {
				expiry := cdp.TimeSinceEpoch(cookie.Expires.UTC())
				param.Expires = &expiry
			}
			params = append(params, param)
		}

		if len(params) == 0 {
			return nil
		}

		return storage.SetCookies(params).Do(cdp.WithExecutor(ctx, chromeCtx.Browser))
	}))
}

func ExportCookies(ctx context.Context, urls ...string) ([]*http.Cookie, error) {
	params := network.GetCookies()
	if len(urls) > 0 {
		params = params.WithURLs(urls)
	}

	exported, err := params.Do(ctx)
	if err != nil {
		return nil, fmt.Errorf("get browser cookies: %w", err)
	}

	result := make([]*http.Cookie, 0, len(exported))
	for _, cookie := range exported {
		if cookie == nil {
			continue
		}
		item := &http.Cookie{
			Name:     cookie.Name,
			Value:    cookie.Value,
			Domain:   cookie.Domain,
			Path:     cookie.Path,
			Secure:   cookie.Secure,
			HttpOnly: cookie.HTTPOnly,
		}
		if cookie.Expires >= 0 {
			item.Expires = time.Unix(int64(cookie.Expires), 0).UTC()
		}
		result = append(result, item)
	}
	return result, nil
}

func firstNonEmptyPath(value string) string {
	if strings.TrimSpace(value) == "" {
		return "/"
	}
	return value
}

func ResolveBrowserExecutable(override string) (string, error) {
	candidates := []string{}
	if override != "" {
		candidates = append(candidates, override)
	}
	if env := os.Getenv("FB_SCRAPE_BROWSER"); env != "" {
		candidates = append(candidates, env)
	}

	candidates = append(candidates,
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
	)

	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if _, err := os.Stat(filepath.Clean(candidate)); err == nil {
			return filepath.Clean(candidate), nil
		}
	}

	return "", fmt.Errorf("could not find Edge/Chrome executable; set --browser or FB_SCRAPE_BROWSER")
}
