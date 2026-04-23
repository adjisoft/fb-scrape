package facebook

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fb-scrape/internal/output"
	"fb-scrape/internal/session"

	"github.com/chromedp/chromedp"
)

type PostOptions struct {
	Timeout time.Duration
	RawDir  string
	DryRun  bool
}

type Poster struct {
	browser *session.Browser
	cookies []*http.Cookie
}

func NewPoster(browser *session.Browser, cookies []*http.Cookie) *Poster {
	return &Poster{
		browser: browser,
		cookies: cookies,
	}
}

func (p *Poster) Publish(ctx context.Context, request output.PostRequest, jobID string, opts PostOptions) (*output.PostResult, error) {
	targetURL, err := NormalizePostingTarget(request.TargetURL)
	if err != nil {
		return nil, err
	}

	media, err := validateLocalMedia(request.Media)
	if err != nil {
		return nil, err
	}
	request.TargetURL = targetURL
	request.Media = media

	if strings.TrimSpace(request.Text) == "" && len(request.Media) == 0 {
		return nil, fmt.Errorf("post requires --text, --media, or both")
	}

	result := &output.PostResult{
		Job:       jobID,
		Request:   request,
		Status:    "failed",
		StartedAt: time.Now().UTC().Format(time.RFC3339),
		DryRun:    opts.DryRun,
	}

	browserCtx, cancel := p.browser.NewContext(opts.Timeout)
	defer cancel()

	if err := session.InjectCookies(browserCtx, p.cookies); err != nil {
		result.Errors = append(result.Errors, output.JobError{Stage: "session", Message: err.Error()})
		result.SessionStatus = output.SessionStatusUnknownFailure
		result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return result, err
	}

	if err := chromedp.Run(browserCtx, chromedp.Navigate(targetURL)); err != nil {
		result.Errors = append(result.Errors, output.JobError{Stage: "navigate", Message: err.Error()})
		result.SessionStatus = output.SessionStatusUnknownFailure
		result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return result, fmt.Errorf("navigate target: %w", err)
	}
	if err := waitForDocumentReady(browserCtx, 20*time.Second); err != nil {
		result.Errors = append(result.Errors, output.JobError{Stage: "navigate", Message: err.Error()})
		result.SessionStatus = output.SessionStatusUnknownFailure
		result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return result, err
	}

	currentURL, title, pageHTML, bodyText, snapshotErr := capturePageSnapshot(browserCtx)
	if snapshotErr != nil {
		result.Errors = append(result.Errors, output.JobError{Stage: "snapshot", Message: snapshotErr.Error()})
		result.SessionStatus = output.SessionStatusUnknownFailure
		result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return result, snapshotErr
	}

	result.CurrentURL = currentURL
	result.TargetType = DetectPostingTargetType(currentURL, title, bodyText)
	if result.TargetType == "unknown" {
		result.TargetType = detectTargetTypeFromURL(targetURL)
	}
	result.SessionStatus = ClassifySessionStatus(currentURL, title, bodyText)
	if result.SessionStatus != output.SessionStatusReady {
		result.Errors = append(result.Errors, output.JobError{Stage: "session", Message: fmt.Sprintf("session is %s", result.SessionStatus)})
		result.RawArtifacts = writePosterArtifacts(opts.RawDir, pageHTML, bodyText)
		result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return result, fmt.Errorf("session is %s", result.SessionStatus)
	}

	if err := openComposer(browserCtx); err != nil {
		result.Errors = append(result.Errors, output.JobError{Stage: "composer", Message: err.Error()})
		result.RawArtifacts = writePosterArtifacts(opts.RawDir, pageHTML, bodyText)
		result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return result, err
	}

	if opts.DryRun {
		result.Status = "dry_run"
		result.RawArtifacts = writePosterArtifacts(opts.RawDir, pageHTML, bodyText)
		result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return result, nil
	}

	if strings.TrimSpace(request.Text) != "" {
		if err := fillComposerText(browserCtx, request.Text); err != nil {
			result.Errors = append(result.Errors, output.JobError{Stage: "compose", Message: err.Error()})
			result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
			return result, err
		}
	}

	if len(request.Media) > 0 {
		if err := uploadComposerMedia(browserCtx, request.Media); err != nil {
			result.Errors = append(result.Errors, output.JobError{Stage: "upload", Message: err.Error()})
			result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
			return result, err
		}
	}

	if err := submitComposer(browserCtx); err != nil {
		result.Errors = append(result.Errors, output.JobError{Stage: "publish", Message: err.Error()})
		result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return result, err
	}

	if err := waitForPublishResult(browserCtx); err != nil {
		result.Errors = append(result.Errors, output.JobError{Stage: "publish", Message: err.Error()})
		result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return result, err
	}

	finalURL, finalTitle, finalHTML, finalBody, finalErr := capturePageSnapshot(browserCtx)
	if finalErr == nil {
		result.CurrentURL = finalURL
		result.TargetType = DetectPostingTargetType(finalURL, finalTitle, finalBody)
		result.SessionStatus = ClassifySessionStatus(finalURL, finalTitle, finalBody)
		result.RawArtifacts = writePosterArtifacts(opts.RawDir, finalHTML, finalBody)
	} else {
		result.Errors = append(result.Errors, output.JobError{Stage: "snapshot", Message: finalErr.Error()})
		result.RawArtifacts = writePosterArtifacts(opts.RawDir, pageHTML, bodyText)
	}

	if result.SessionStatus != "" && result.SessionStatus != output.SessionStatusReady {
		result.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return result, fmt.Errorf("session changed to %s after publish", result.SessionStatus)
	}

	result.Status = "posted"
	result.Published = true
	result.PublishedAt = time.Now().UTC().Format(time.RFC3339)
	result.FinishedAt = result.PublishedAt
	return result, nil
}

func validateLocalMedia(paths []string) ([]string, error) {
	resolved := make([]string, 0, len(paths))
	for _, item := range paths {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		abs, err := filepath.Abs(filepath.Clean(item))
		if err != nil {
			return nil, fmt.Errorf("resolve media path %q: %w", item, err)
		}
		info, err := os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("stat media path %q: %w", item, err)
		}
		if info.IsDir() {
			return nil, fmt.Errorf("media path %q is a directory", item)
		}
		resolved = append(resolved, abs)
	}
	return resolved, nil
}

func capturePageSnapshot(ctx context.Context) (string, string, string, string, error) {
	var currentURL string
	var title string
	var html string
	var bodyText string

	if err := chromedp.Run(ctx,
		chromedp.Location(&currentURL),
		chromedp.Evaluate(`document.title || ""`, &title),
		chromedp.Evaluate(`document.documentElement ? document.documentElement.outerHTML : ""`, &html),
		chromedp.Evaluate(`document.body ? document.body.innerText : ""`, &bodyText),
	); err != nil {
		return "", "", "", "", fmt.Errorf("capture page snapshot: %w", err)
	}

	return currentURL, title, html, bodyText, nil
}

func openComposer(ctx context.Context) error {
	if err := waitForComposerSurface(ctx, 5*time.Second); err == nil {
		return nil
	}

	selector, err := markVisibleElement(ctx, "open-composer", []string{
		`div[role="button"][aria-label*="Create a post"]`,
		`div[role="button"][aria-label*="What's on your mind"]`,
		`div[role="button"][aria-label*="on your mind"]`,
		`[data-pagelet*="Composer"] div[role="button"]`,
		`[aria-label="Create a post"]`,
	})
	if err != nil {
		return err
	}

	if err := chromedp.Run(ctx, chromedp.Click(selector, chromedp.ByQuery)); err != nil {
		return fmt.Errorf("open composer: %w", err)
	}

	return waitForComposerSurface(ctx, 20*time.Second)
}

func waitForComposerSurface(ctx context.Context, timeout time.Duration) error {
	return waitForJSCondition(ctx, timeout, `(() => {
	  const visible = (el) => {
	    if (!el) return false;
	    const style = window.getComputedStyle(el);
	    const rect = el.getBoundingClientRect();
	    return style.display !== 'none' && style.visibility !== 'hidden' && rect.width > 0 && rect.height > 0;
	  };
	  const selectors = [
	    'div[role="dialog"] [contenteditable="true"]',
	    'div[role="dialog"] textarea',
	    '[contenteditable="true"][role="textbox"]',
	    'textarea[placeholder]'
	  ];
	  return selectors.some((selector) => Array.from(document.querySelectorAll(selector)).some(visible));
	})()`, "composer surface")
}

func fillComposerText(ctx context.Context, text string) error {
	selector, err := markEditableBox(ctx, "composer-textbox")
	if err != nil {
		return err
	}
	return chromedp.Run(ctx,
		chromedp.Click(selector, chromedp.ByQuery),
		chromedp.SendKeys(selector, text, chromedp.ByQuery),
	)
}

func uploadComposerMedia(ctx context.Context, media []string) error {
	selector, err := markFileInput(ctx, "composer-file-input")
	if err != nil {
		if clickErr := clickMediaButton(ctx); clickErr != nil {
			return err
		}
		selector, err = markFileInput(ctx, "composer-file-input")
		if err != nil {
			return err
		}
	}

	if err := chromedp.Run(ctx, chromedp.SetUploadFiles(selector, media, chromedp.ByQuery)); err != nil {
		return fmt.Errorf("set upload files: %w", err)
	}

	return waitForUploadCompletion(ctx, 45*time.Second)
}

func submitComposer(ctx context.Context) error {
	selector, err := markButtonByLabels(ctx, "composer-submit", "", []string{"post", "publish"})
	if err != nil {
		return err
	}
	return chromedp.Run(ctx, chromedp.Click(selector, chromedp.ByQuery))
}

func waitForUploadCompletion(ctx context.Context, timeout time.Duration) error {
	return waitForJSCondition(ctx, timeout, `(() => {
	  const visible = (el) => {
	    if (!el) return false;
	    const style = window.getComputedStyle(el);
	    const rect = el.getBoundingClientRect();
	    return style.display !== 'none' && style.visibility !== 'hidden' && rect.width > 0 && rect.height > 0;
	  };
	  const loading = Array.from(document.querySelectorAll('[role="progressbar"], [aria-label*="Uploading"], [data-visualcompletion="loading-state"]')).some(visible);
	  if (loading) return false;
	  const bodyText = (document.body?.innerText || '').toLowerCase();
	  return !bodyText.includes('uploading');
	})()`, "media upload completion")
}

func waitForPublishResult(ctx context.Context) error {
	if err := waitForJSCondition(ctx, 45*time.Second, `(() => {
	  const visible = (el) => {
	    if (!el) return false;
	    const style = window.getComputedStyle(el);
	    const rect = el.getBoundingClientRect();
	    return style.display !== 'none' && style.visibility !== 'hidden' && rect.width > 0 && rect.height > 0;
	  };
	  const anyDialog = Array.from(document.querySelectorAll('[role="dialog"]')).some(visible);
	  if (anyDialog) return false;
	  const bodyText = (document.body?.innerText || '').toLowerCase();
	  return !bodyText.includes('posting') && !bodyText.includes('publishing');
	})()`, "publish completion"); err != nil {
		return err
	}

	currentURL, title, _, bodyText, err := capturePageSnapshot(ctx)
	if err != nil {
		return err
	}

	status := ClassifySessionStatus(currentURL, title, bodyText)
	if status != output.SessionStatusReady {
		return fmt.Errorf("session changed to %s", status)
	}
	return nil
}

func clickMediaButton(ctx context.Context) error {
	selector, err := markButtonByLabels(ctx, "composer-media-button", "", []string{
		"photo/video",
		"add photos/videos",
		"photo",
		"video",
	})
	if err != nil {
		return err
	}
	return chromedp.Run(ctx, chromedp.Click(selector, chromedp.ByQuery))
}

func markEditableBox(ctx context.Context, marker string) (string, error) {
	return markElementByScript(ctx, marker, `(() => {
	  const visible = (el) => {
	    if (!el) return false;
	    const style = window.getComputedStyle(el);
	    const rect = el.getBoundingClientRect();
	    return style.display !== 'none' && style.visibility !== 'hidden' && rect.width > 0 && rect.height > 0;
	  };
	  const selectors = [
	    'div[role="dialog"] [contenteditable="true"]',
	    'div[role="dialog"] textarea',
	    '[contenteditable="true"][role="textbox"]',
	    'textarea[placeholder]'
	  ];
	  for (const selector of selectors) {
	    for (const el of Array.from(document.querySelectorAll(selector))) {
	      if (visible(el) && el.getAttribute('aria-disabled') !== 'true') {
	        return el;
	      }
	    }
	  }
	  return null;
	})()`)
}

func markFileInput(ctx context.Context, marker string) (string, error) {
	return markElementByScript(ctx, marker, `(() => {
	  const inputs = Array.from(document.querySelectorAll('input[type="file"]'));
	  return inputs.find((el) => !el.disabled) || null;
	})()`)
}

func markVisibleElement(ctx context.Context, marker string, selectors []string) (string, error) {
	payload, err := json.Marshal(selectors)
	if err != nil {
		return "", fmt.Errorf("encode selectors: %w", err)
	}

	script := fmt.Sprintf(`(() => {
	  const visible = (el) => {
	    if (!el) return false;
	    const style = window.getComputedStyle(el);
	    const rect = el.getBoundingClientRect();
	    return style.display !== 'none' && style.visibility !== 'hidden' && rect.width > 0 && rect.height > 0;
	  };
	  const selectors = %s;
	  for (const selector of selectors) {
	    for (const el of Array.from(document.querySelectorAll(selector))) {
	      if (visible(el) && el.getAttribute('aria-disabled') !== 'true') {
	        return el;
	      }
	    }
	  }
	  return null;
	})()`, string(payload))

	return markElementByScript(ctx, marker, script)
}

func markButtonByLabels(ctx context.Context, marker, rootSelector string, labels []string) (string, error) {
	labelPayload, err := json.Marshal(labels)
	if err != nil {
		return "", fmt.Errorf("encode labels: %w", err)
	}
	rootPayload, err := json.Marshal(rootSelector)
	if err != nil {
		return "", fmt.Errorf("encode root selector: %w", err)
	}

	script := fmt.Sprintf(`(() => {
	  const visible = (el) => {
	    if (!el) return false;
	    const style = window.getComputedStyle(el);
	    const rect = el.getBoundingClientRect();
	    return style.display !== 'none' && style.visibility !== 'hidden' && rect.width > 0 && rect.height > 0;
	  };
	  const labels = %s.map((value) => String(value).toLowerCase());
	  const rootSelector = %s;
	  const root = rootSelector ? document.querySelector(rootSelector) : document;
	  if (!root) return null;
	  const candidates = Array.from(root.querySelectorAll('button, [role="button"], div[tabindex], span[tabindex]'));
	  return candidates.find((el) => {
	    if (!visible(el) || el.getAttribute('aria-disabled') === 'true' || el.disabled) {
	      return false;
	    }
	    const label = ((el.getAttribute('aria-label') || '') + ' ' + (el.textContent || '')).toLowerCase();
	    return labels.some((item) => label.includes(item));
	  }) || null;
	})()`, string(labelPayload), string(rootPayload))

	return markElementByScript(ctx, marker, script)
}

func markElementByScript(ctx context.Context, marker, elementScript string) (string, error) {
	attrName := "data-fb-scrape-" + marker
	attrPayload, err := json.Marshal(attrName)
	if err != nil {
		return "", fmt.Errorf("encode marker attr: %w", err)
	}

	var selector string
	script := fmt.Sprintf(`(() => {
	  const attr = %s;
	  document.querySelectorAll('[' + attr + ']').forEach((el) => el.removeAttribute(attr));
	  const element = %s;
	  if (!element) return '';
	  element.setAttribute(attr, '1');
	  return '[' + attr + '="1"]';
	})()`, string(attrPayload), elementScript)

	if err := chromedp.Run(ctx, chromedp.Evaluate(script, &selector)); err != nil {
		return "", fmt.Errorf("find element %s: %w", marker, err)
	}
	if selector == "" {
		return "", fmt.Errorf("could not find element %s", marker)
	}
	return selector, nil
}

func writePosterArtifacts(rawDir, pageHTML, bodyText string) []output.RawArtifact {
	if rawDir == "" {
		return nil
	}
	artifacts, err := writeRawArtifacts(rawDir, map[string]string{
		"body.txt":  bodyText,
		"page.html": pageHTML,
	})
	if err != nil {
		return []output.RawArtifact{{
			Kind: "error",
			Path: output.NormalizePath(filepath.Join(rawDir, "artifact-error.txt")),
		}}
	}
	return artifacts
}
