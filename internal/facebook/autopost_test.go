package facebook

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	"fb-scrape/internal/output"
)

func TestResolveQueuePostsResolvesRelativeMedia(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mediaPath := filepath.Join(dir, "assets", "photo.jpg")
	if err := output.WriteText(mediaPath, "image"); err != nil {
		t.Fatalf("write media fixture: %v", err)
	}

	queuePath := filepath.Join(dir, "posts.json")
	if err := output.WriteJSON(queuePath, output.QueueFile{
		Version: 1,
		Defaults: output.QueueDefaults{
			Interval: "45m",
		},
		Posts: []output.QueueItem{{
			ID:        "post-001",
			TargetURL: "https://www.facebook.com/example.page",
			Text:      "Halo",
			Media:     []string{"./assets/photo.jpg"},
			NotBefore: "2026-04-24T09:00:00+07:00",
		}},
	}); err != nil {
		t.Fatalf("write queue file: %v", err)
	}

	posts, interval, err := ResolveQueuePosts(queuePath)
	if err != nil {
		t.Fatalf("ResolveQueuePosts returned error: %v", err)
	}
	if interval != 45*time.Minute {
		t.Fatalf("expected 45m interval, got %s", interval)
	}
	if len(posts) != 1 {
		t.Fatalf("expected one post, got %d", len(posts))
	}
	if posts[0].Request.Media[0] != filepath.Clean(mediaPath) {
		t.Fatalf("expected resolved media path %s, got %s", filepath.Clean(mediaPath), posts[0].Request.Media[0])
	}
	if posts[0].Request.ID != "post-001" {
		t.Fatalf("unexpected request id %s", posts[0].Request.ID)
	}
}

func TestParseJitter(t *testing.T) {
	t.Parallel()

	got, err := ParseJitter("20%")
	if err != nil {
		t.Fatalf("ParseJitter returned error: %v", err)
	}
	if math.Abs(got-0.2) > 1e-9 {
		t.Fatalf("expected 0.2 jitter, got %v", got)
	}
}

func TestRunAutopostResumeSkipsPostedItem(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	queuePath := filepath.Join(dir, "posts.json")
	statePath := filepath.Join(dir, "state", "autopost-state.json")
	if err := output.WriteJSON(queuePath, output.QueueFile{
		Version: 1,
		Posts: []output.QueueItem{{
			ID:        "post-001",
			TargetURL: "https://www.facebook.com/example.page",
			Text:      "Halo",
		}},
	}); err != nil {
		t.Fatalf("write queue file: %v", err)
	}
	if err := output.WriteJSON(statePath, output.AutopostState{
		Items: map[string]output.AutopostItemState{
			"post-001": {Status: "posted", PostedAt: "2026-04-23T00:00:00Z"},
		},
	}); err != nil {
		t.Fatalf("write state file: %v", err)
	}

	called := false
	report, state, err := RunAutopost(context.Background(), queuePath, "job-1", AutopostConfig{
		Resume:    true,
		StatePath: statePath,
	}, func(ctx context.Context, request output.PostRequest, attempt int, jobID, rawDir string) (*output.PostResult, error) {
		called = true
		return nil, nil
	})
	if err != nil {
		t.Fatalf("RunAutopost returned error: %v", err)
	}
	if called {
		t.Fatalf("expected posted item to be skipped without executing")
	}
	if len(report.Results) != 1 || report.Results[0].Status != "skipped" {
		t.Fatalf("expected skipped result, got %+v", report.Results)
	}
	if got := state.Items["post-001"].Status; got != "posted" {
		t.Fatalf("expected state to remain posted, got %s", got)
	}
}

func TestRunAutopostRateLimitedWritesBlockedUntil(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	queuePath := filepath.Join(dir, "posts.json")
	statePath := filepath.Join(dir, "state", "autopost-state.json")
	if err := output.WriteJSON(queuePath, output.QueueFile{
		Version: 1,
		Posts: []output.QueueItem{{
			ID:        "post-001",
			TargetURL: "https://www.facebook.com/example.page",
			Text:      "Halo",
		}},
	}); err != nil {
		t.Fatalf("write queue file: %v", err)
	}

	report, state, err := RunAutopost(context.Background(), queuePath, "job-1", AutopostConfig{
		StatePath:    statePath,
		CooldownBase: time.Hour,
		CooldownMax:  time.Hour,
	}, func(ctx context.Context, request output.PostRequest, attempt int, jobID, rawDir string) (*output.PostResult, error) {
		return &output.PostResult{
			Job:           jobID,
			Request:       request,
			Status:        "failed",
			SessionStatus: output.SessionStatusRateLimited,
			StartedAt:     time.Now().UTC().Format(time.RFC3339),
			FinishedAt:    time.Now().UTC().Format(time.RFC3339),
		}, nil
	})
	if err == nil {
		t.Fatalf("expected rate-limited autopost to fail")
	}
	if report.Throttle.BlockedUntil == "" {
		t.Fatalf("expected blocked_until to be recorded")
	}
	if state.Throttle.SessionStatus != output.SessionStatusRateLimited {
		t.Fatalf("expected rate_limited throttle status, got %s", state.Throttle.SessionStatus)
	}
}

func TestRunAutopostRetriesThenSucceeds(t *testing.T) {
	originalSchedule := retryScheduleDurations
	retryScheduleDurations = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	t.Cleanup(func() {
		retryScheduleDurations = originalSchedule
	})

	dir := t.TempDir()
	queuePath := filepath.Join(dir, "posts.json")
	statePath := filepath.Join(dir, "state", "autopost-state.json")
	if err := output.WriteJSON(queuePath, output.QueueFile{
		Version: 1,
		Posts: []output.QueueItem{{
			ID:        "post-001",
			TargetURL: "https://www.facebook.com/example.page",
			Text:      "Halo",
		}},
	}); err != nil {
		t.Fatalf("write queue file: %v", err)
	}

	attempts := 0
	report, state, err := RunAutopost(context.Background(), queuePath, "job-1", AutopostConfig{
		StatePath:  statePath,
		MaxRetries: 2,
	}, func(ctx context.Context, request output.PostRequest, attempt int, jobID, rawDir string) (*output.PostResult, error) {
		attempts++
		result := &output.PostResult{
			Job:        jobID,
			Request:    request,
			Status:     "failed",
			StartedAt:  time.Now().UTC().Format(time.RFC3339),
			FinishedAt: time.Now().UTC().Format(time.RFC3339),
		}
		if attempts < 3 {
			result.SessionStatus = output.SessionStatusUnknownFailure
			return result, context.DeadlineExceeded
		}
		result.Status = "posted"
		result.SessionStatus = output.SessionStatusReady
		result.Published = true
		result.PublishedAt = time.Now().UTC().Format(time.RFC3339)
		return result, nil
	})
	if err != nil {
		t.Fatalf("RunAutopost returned error: %v", err)
	}
	if attempts != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts)
	}
	if len(report.Results) != 1 || !report.Results[0].Published {
		t.Fatalf("expected successful published result, got %+v", report.Results)
	}
	if got := state.Items["post-001"].Status; got != "posted" {
		t.Fatalf("expected final state posted, got %s", got)
	}
}
