package facebook

import (
	"context"
	"fmt"
	"time"

	"github.com/chromedp/chromedp"
)

func waitForDocumentReady(ctx context.Context, timeout time.Duration) error {
	return waitForJSCondition(ctx, timeout, `(() => document.readyState === "complete" || document.readyState === "interactive")()`, "document ready")
}

func waitForJSCondition(ctx context.Context, timeout time.Duration, expr, description string) error {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	deadline := time.Now().Add(timeout)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		var ok bool
		if err := chromedp.Run(ctx, chromedp.Evaluate(expr, &ok)); err == nil && ok {
			return nil
		}

		if time.Now().After(deadline) {
			return fmt.Errorf("timeout waiting for %s", description)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func sleepWithContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}

	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
