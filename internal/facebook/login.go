package facebook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"fb-scrape/internal/output"
	"fb-scrape/internal/session"

	"github.com/chromedp/chromedp"
)

type LoginOptions struct {
	Timeout     time.Duration
	RawDir      string
	CookiesPath string
}

type loginSnapshot struct {
	CurrentURL         string `json:"currentUrl"`
	Title              string `json:"title"`
	BodyText           string `json:"bodyText"`
	HTML               string `json:"html"`
	HasIdentifierField bool   `json:"hasIdentifierField"`
	HasPasswordField   bool   `json:"hasPasswordField"`
	HasOTPField        bool   `json:"hasOtpField"`
	HasAccountList     bool   `json:"hasAccountList"`
	HasLoginMethodList bool   `json:"hasLoginMethodList"`
}

type loginState struct {
	IdentifierType   string
	IdentifierValue  string
	PasswordAttempts int
	OTPAttempts      int
}

func LoginAndRefreshSession(ctx context.Context, browser *session.Browser, creds session.LoginCredentials, prompter session.Prompter, opts LoginOptions) ([]*http.Cookie, *output.LoginResult, error) {
	result := &output.LoginResult{
		Status:    "failed",
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 2 * time.Minute
	}
	if prompter == nil {
		prompter = session.NewTerminalPrompter()
	}

	browserCtx, cancel := browser.NewContext(opts.Timeout)
	defer cancel()

	if err := browser.PrepareContext(browserCtx); err != nil {
		result.Errors = append(result.Errors, output.JobError{Stage: "browser", Message: err.Error()})
		result.SessionStatus = output.SessionStatusUnknownFailure
		result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return nil, result, err
	}

	if err := chromedp.Run(browserCtx, chromedp.Navigate("https://m.facebook.com/login/")); err != nil {
		result.Errors = append(result.Errors, output.JobError{Stage: "navigate", Message: err.Error()})
		result.SessionStatus = output.SessionStatusUnknownFailure
		result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return nil, result, fmt.Errorf("navigate login page: %w", err)
	}

	state := &loginState{}
	var finalSnapshot loginSnapshot

	for step := 0; step < 8; step++ {
		if err := waitForDocumentReady(browserCtx, 20*time.Second); err != nil {
			result.Errors = append(result.Errors, output.JobError{Stage: "login", Message: err.Error()})
			result.SessionStatus = output.SessionStatusUnknownFailure
			result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
			return nil, result, err
		}
		if err := sleepWithContext(browserCtx, 1200*time.Millisecond); err != nil {
			result.Errors = append(result.Errors, output.JobError{Stage: "login", Message: err.Error()})
			result.SessionStatus = output.SessionStatusUnknownFailure
			result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
			return nil, result, err
		}

		snapshot, err := captureLoginSnapshot(browserCtx)
		if err != nil {
			result.Errors = append(result.Errors, output.JobError{Stage: "snapshot", Message: err.Error()})
			result.SessionStatus = output.SessionStatusUnknownFailure
			result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
			return nil, result, err
		}
		finalSnapshot = snapshot
		result.CurrentURL = snapshot.CurrentURL

		status := ClassifySessionStatus(snapshot.CurrentURL, snapshot.Title, snapshot.BodyText)

		if status == output.SessionStatusReady {
			if cookies, err := collectAndPersistCookies(browserCtx, opts.CookiesPath); err == nil {
				result.Status = "success"
				result.SessionStatus = output.SessionStatusReady
				result.CookiesUpdated = true
				result.CookiesPath = output.NormalizePath(opts.CookiesPath)
				result.RawArtifacts = writePosterArtifacts(opts.RawDir, snapshot.HTML, snapshot.BodyText)
				result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
				return cookies, result, nil
			}
		}

		switch status {
		case output.SessionStatusRateLimited, output.SessionStatusTemporarilyBlocked:
			result.SessionStatus = status
			result.Errors = append(result.Errors, output.JobError{Stage: "login", Message: fmt.Sprintf("session is %s", status)})
			result.RawArtifacts = writePosterArtifacts(opts.RawDir, snapshot.HTML, snapshot.BodyText)
			result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
			return nil, result, &session.StatusError{Status: status, Err: fmt.Errorf("session is %s", status)}
		case output.SessionStatusCheckpoint:
			if !snapshot.HasOTPField && !snapshot.HasAccountList && !snapshot.HasLoginMethodList && !snapshot.HasPasswordField && !snapshot.HasIdentifierField {
				result.SessionStatus = status
				result.Errors = append(result.Errors, output.JobError{Stage: "login", Message: fmt.Sprintf("session is %s", status)})
				result.RawArtifacts = writePosterArtifacts(opts.RawDir, snapshot.HTML, snapshot.BodyText)
				result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
				return nil, result, &session.StatusError{Status: status, Err: fmt.Errorf("session is %s", status)}
			}
		}

		if message := detectLoginFailure(snapshot.BodyText); message != "" && state.PasswordAttempts > 0 {
			if state.PasswordAttempts >= 3 {
				result.SessionStatus = output.SessionStatusLoginRequired
				result.Errors = append(result.Errors, output.JobError{Stage: "login", Message: message})
				result.RawArtifacts = writePosterArtifacts(opts.RawDir, snapshot.HTML, snapshot.BodyText)
				result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
				return nil, result, &session.StatusError{Status: output.SessionStatusLoginRequired, Err: errors.New(message)}
			}
		}

		if snapshot.HasOTPField {
			code, err := prompter.PromptText("Facebook OTP: ")
			if err != nil {
				result.Errors = append(result.Errors, output.JobError{Stage: "prompt", Message: err.Error()})
				result.SessionStatus = output.SessionStatusUnknownFailure
				result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
				return nil, result, err
			}
			result.PromptedOTP = true
			state.OTPAttempts++
			if err := fillLoginInput(browserCtx, "otp-field", []string{
				`input[autocomplete="one-time-code"]`,
				`input[name*="code"]`,
				`input[id*="code"]`,
				`input[name*="approvals"]`,
				`input[id*="approvals"]`,
				`input[inputmode="numeric"]`,
			}, code); err != nil {
				result.Errors = append(result.Errors, output.JobError{Stage: "otp", Message: err.Error()})
				result.SessionStatus = output.SessionStatusUnknownFailure
				result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
				return nil, result, err
			}
			if err := clickLoginButton(browserCtx, []string{"continue", "submit", "confirm", "next", "lanjutkan", "kirim", "masuk"}); err != nil {
				result.Errors = append(result.Errors, output.JobError{Stage: "otp", Message: err.Error()})
				result.SessionStatus = output.SessionStatusUnknownFailure
				result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
				return nil, result, err
			}
			continue
		}

		if snapshot.HasAccountList {
			if err := chromedp.Run(browserCtx, chromedp.Click(`a[href*="/login/device-based/"], div[data-sigil="touchable account-profile"]`, chromedp.ByQuery, chromedp.NodeVisible)); err != nil {
				_ = chromedp.Run(browserCtx, chromedp.Submit(`form[action*="/login/device-based/"]`, chromedp.ByQuery))
			}
			continue
		}

		if snapshot.HasLoginMethodList {
			if err := clickLoginButton(browserCtx, []string{"continue", "next", "lanjutkan", "send sms", "send code", "kirim kode"}); err != nil {
				result.Errors = append(result.Errors, output.JobError{Stage: "login-method", Message: err.Error()})
				result.SessionStatus = output.SessionStatusUnknownFailure
				result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
				return nil, result, err
			}
			continue
		}

		if snapshot.HasIdentifierField || snapshot.HasPasswordField {
			kind, identifier, err := ensureLoginIdentifier(creds, state, prompter)
			if err != nil {
				result.Errors = append(result.Errors, output.JobError{Stage: "prompt", Message: err.Error()})
				result.SessionStatus = output.SessionStatusUnknownFailure
				result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
				return nil, result, err
			}
			result.IdentifierType = kind
			result.IdentifierValue = identifier

			if snapshot.HasIdentifierField {
				if err := fillLoginInput(browserCtx, "identifier-field", []string{
					`input[name="email"]`,
					`input[autocomplete="username"]`,
					`input[type="email"]`,
					`input[type="text"]`,
					`input[inputmode="email"]`,
					`input[inputmode="tel"]`,
					`input[type="tel"]`,
				}, identifier); err != nil {
					result.Errors = append(result.Errors, output.JobError{Stage: "identifier", Message: err.Error()})
					result.SessionStatus = output.SessionStatusUnknownFailure
					result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
					return nil, result, err
				}
			}

			if snapshot.HasPasswordField {
				password, err := prompter.PromptPassword("Facebook password: ")
				if err != nil {
					result.Errors = append(result.Errors, output.JobError{Stage: "prompt", Message: err.Error()})
					result.SessionStatus = output.SessionStatusUnknownFailure
					result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
					return nil, result, err
				}
				result.PromptedPass = true
				state.PasswordAttempts++
				if err := fillLoginInput(browserCtx, "password-field", []string{
					`input[name="pass"]`,
					`input[type="password"]`,
				}, password); err != nil {
					result.Errors = append(result.Errors, output.JobError{Stage: "password", Message: err.Error()})
					result.SessionStatus = output.SessionStatusUnknownFailure
					result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
					return nil, result, err
				}
				if err := clickLoginButton(browserCtx, []string{"log in", "login", "masuk", "continue", "lanjutkan"}); err != nil {
					result.Errors = append(result.Errors, output.JobError{Stage: "password", Message: err.Error()})
					result.SessionStatus = output.SessionStatusUnknownFailure
					result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
					return nil, result, err
				}
				continue
			}

			if err := clickLoginButton(browserCtx, []string{"continue", "next", "log in", "masuk", "lanjutkan"}); err != nil {
				result.Errors = append(result.Errors, output.JobError{Stage: "identifier", Message: err.Error()})
				result.SessionStatus = output.SessionStatusUnknownFailure
				result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
				return nil, result, err
			}
			continue
		}
	}

	result.SessionStatus = ClassifySessionStatus(finalSnapshot.CurrentURL, finalSnapshot.Title, finalSnapshot.BodyText)
	if result.SessionStatus == output.SessionStatusReady {
		result.SessionStatus = output.SessionStatusUnknownFailure
	}
	result.Errors = append(result.Errors, output.JobError{Stage: "login", Message: "login flow did not reach an authenticated session"})
	result.RawArtifacts = writePosterArtifacts(opts.RawDir, finalSnapshot.HTML, finalSnapshot.BodyText)
	result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	return nil, result, &session.StatusError{Status: result.SessionStatus, Err: errors.New("login flow did not complete")}
}

func captureLoginSnapshot(ctx context.Context) (loginSnapshot, error) {
	var payload string
	if err := chromedp.Run(ctx, chromedp.Evaluate(loginSnapshotJS(), &payload)); err != nil {
		return loginSnapshot{}, fmt.Errorf("capture login snapshot: %w", err)
	}

	var snapshot loginSnapshot
	if err := json.Unmarshal([]byte(payload), &snapshot); err != nil {
		return loginSnapshot{}, fmt.Errorf("decode login snapshot: %w", err)
	}
	return snapshot, nil
}

func loginSnapshotJS() string {
	return `JSON.stringify((() => {
	  const visible = (el) => {
	    if (!el) return false;
	    const style = window.getComputedStyle(el);
	    const rect = el.getBoundingClientRect();
	    return style.display !== 'none' && style.visibility !== 'hidden' && rect.width > 0 && rect.height > 0;
	  };
	  const hasVisible = (selectors) => selectors.some((selector) => Array.from(document.querySelectorAll(selector)).some(visible));
	  return {
	    currentUrl: location.href,
	    title: document.title || '',
	    bodyText: document.body ? document.body.innerText : '',
	    html: document.documentElement ? document.documentElement.outerHTML : '',
	    hasIdentifierField: hasVisible([
	      'input[name="email"]',
	      'input[autocomplete="username"]',
	      'input[type="email"]',
	      'input[type="text"]',
	      'input[inputmode="email"]',
	      'input[inputmode="tel"]',
	      'input[type="tel"]'
	    ]),
	    hasPasswordField: hasVisible([
	      'input[name="pass"]',
	      'input[type="password"]'
	    ]),
	    hasOtpField: hasVisible([
	      'input[autocomplete="one-time-code"]',
	      'input[name*="code"]',
	      'input[id*="code"]',
	      'input[name*="approvals"]',
	      'input[id*="approvals"]'
	    ]),
	    hasAccountList: hasVisible([
	      'a[href*="/login/device-based/"]',
	      'div[data-sigil="touchable account-profile"]',
	      'form[action*="/login/device-based/"]'
	    ]),
	    hasLoginMethodList: hasVisible([
	      'form[action*="/recover/code/"]',
	      'form[action*="/login/recover/"]',
	      'input[name="recover_method"]'
	    ])
	  };
	})())`
}

func ensureLoginIdentifier(creds session.LoginCredentials, state *loginState, prompter session.Prompter) (string, string, error) {
	if state.IdentifierValue != "" {
		return state.IdentifierType, state.IdentifierValue, nil
	}

	if kind, value := creds.PreferredIdentifier(); value != "" {
		state.IdentifierType = kind
		state.IdentifierValue = value
		return kind, value, nil
	}

	value, err := prompter.PromptText("Facebook email/phone: ")
	if err != nil {
		return "", "", err
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "", fmt.Errorf("login identifier is required")
	}

	kind := "phone_number"
	if strings.Contains(value, "@") {
		kind = "email"
	}
	state.IdentifierType = kind
	state.IdentifierValue = value
	return kind, value, nil
}

func fillLoginInput(ctx context.Context, marker string, selectors []string, value string) error {
	selector, err := markVisibleElement(ctx, marker, selectors)
	if err != nil {
		return err
	}

	if err := chromedp.Run(ctx,
		chromedp.Focus(selector, chromedp.ByQuery),
		chromedp.SetValue(selector, "", chromedp.ByQuery),
	); err != nil {
		return err
	}

	for _, char := range value {
		if err := chromedp.Run(ctx, chromedp.KeyEvent(string(char))); err != nil {
			return err
		}
		delay := time.Duration(rand.Intn(100)+50) * time.Millisecond
		if err := sleepWithContext(ctx, delay); err != nil {
			return err
		}
	}
	return nil
}

func clickLoginButton(ctx context.Context, labels []string) error {
	selector, err := markButtonByLabels(ctx, "login-button", "", labels)
	if err != nil {
		return err
	}

	delay := time.Duration(rand.Intn(1000)+500) * time.Millisecond
	if err := sleepWithContext(ctx, delay); err != nil {
		return err
	}
	return chromedp.Run(ctx, chromedp.Click(selector, chromedp.ByQuery))
}

func detectLoginFailure(bodyText string) string {
	bodyText = strings.ToLower(normalizeWhitespace(bodyText))
	switch {
	case containsAny(bodyText, "incorrect password", "the password you entered is incorrect", "wrong password", "kata sandi salah", "password salah"):
		return "facebook rejected the password"
	case containsAny(bodyText, "invalid username", "couldn't find your account", "we couldn't find an account", "akun tidak ditemukan"):
		return "facebook rejected the login identifier"
	default:
		return ""
	}
}

func collectAndPersistCookies(ctx context.Context, cookiesPath string) ([]*http.Cookie, error) {
	cookies, err := session.ExportCookies(ctx,
		"https://www.facebook.com/",
		"https://m.facebook.com/",
	)
	if err != nil {
		return nil, err
	}
	if err := session.ValidateCookies(cookies, time.Now()); err != nil {
		return nil, err
	}
	if err := session.SaveNetscapeCookies(cookiesPath, cookies); err != nil {
		return nil, err
	}

	reloaded, err := session.LoadNetscapeCookies(cookiesPath)
	if err != nil {
		return nil, err
	}
	if err := session.ValidateCookies(reloaded, time.Now()); err != nil {
		return nil, err
	}
	return reloaded, nil
}

func loginArtifactsDir(rawBase string) string {
	if strings.TrimSpace(rawBase) == "" {
		return ""
	}
	return filepath.Join(rawBase, "login")
}
