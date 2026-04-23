package facebook

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"fb-scrape/internal/output"
)

var queueIDSanitizer = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)
var retryScheduleDurations = []time.Duration{
	30 * time.Second,
	2 * time.Minute,
	10 * time.Minute,
}

type AutopostConfig struct {
	Interval     time.Duration
	Jitter       float64
	Resume       bool
	StatePath    string
	MaxRetries   int
	CooldownBase time.Duration
	CooldownMax  time.Duration
	RawRoot      string
}

type QueuePost struct {
	Request   output.PostRequest
	NotBefore time.Time
}

type PostExecutor func(ctx context.Context, request output.PostRequest, attempt int, jobID, rawDir string) (*output.PostResult, error)

func LoadQueueFile(path string) (*output.QueueFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read queue file: %w", err)
	}

	var queue output.QueueFile
	if err := json.Unmarshal(data, &queue); err != nil {
		return nil, fmt.Errorf("decode queue file: %w", err)
	}
	if queue.Version != 1 {
		return nil, fmt.Errorf("unsupported queue version %d", queue.Version)
	}
	return &queue, nil
}

func ResolveQueuePosts(queuePath string) ([]QueuePost, time.Duration, error) {
	queue, err := LoadQueueFile(queuePath)
	if err != nil {
		return nil, 0, err
	}

	queueDir := filepath.Dir(queuePath)
	var interval time.Duration
	if strings.TrimSpace(queue.Defaults.Interval) != "" {
		interval, err = time.ParseDuration(strings.TrimSpace(queue.Defaults.Interval))
		if err != nil {
			return nil, 0, fmt.Errorf("parse queue defaults interval: %w", err)
		}
	}

	posts := make([]QueuePost, 0, len(queue.Posts))
	seenIDs := map[string]struct{}{}
	for index, item := range queue.Posts {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			id = fmt.Sprintf("post-%03d", index+1)
		}
		if _, ok := seenIDs[id]; ok {
			return nil, 0, fmt.Errorf("duplicate queue item id %q", id)
		}
		seenIDs[id] = struct{}{}

		targetURL, err := NormalizePostingTarget(item.TargetURL)
		if err != nil {
			return nil, 0, fmt.Errorf("item %s target_url: %w", id, err)
		}

		media := make([]string, 0, len(item.Media))
		for _, mediaPath := range item.Media {
			mediaPath = strings.TrimSpace(mediaPath)
			if mediaPath == "" {
				continue
			}
			if !filepath.IsAbs(mediaPath) {
				mediaPath = filepath.Join(queueDir, mediaPath)
			}
			media = append(media, filepath.Clean(mediaPath))
		}

		var notBefore time.Time
		if strings.TrimSpace(item.NotBefore) != "" {
			notBefore, err = time.Parse(time.RFC3339, strings.TrimSpace(item.NotBefore))
			if err != nil {
				return nil, 0, fmt.Errorf("item %s not_before: %w", id, err)
			}
		}

		posts = append(posts, QueuePost{
			Request: output.PostRequest{
				ID:        id,
				TargetURL: targetURL,
				Text:      item.Text,
				Media:     media,
			},
			NotBefore: notBefore,
		})
	}

	return posts, interval, nil
}

func ParseJitter(value string) (float64, error) {
	value = strings.TrimSpace(strings.TrimSuffix(value, "%"))
	if value == "" {
		return 0, nil
	}

	parsed, err := strconvParseFloat(value)
	if err != nil {
		return 0, fmt.Errorf("parse jitter: %w", err)
	}

	if parsed > 1 {
		parsed = parsed / 100
	}
	if parsed < 0 {
		return 0, fmt.Errorf("jitter must be non-negative")
	}
	return parsed, nil
}

func LoadAutopostState(path string) (*output.AutopostState, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &output.AutopostState{
				Items: map[string]output.AutopostItemState{},
			}, nil
		}
		return nil, fmt.Errorf("read autopost state: %w", err)
	}

	var state output.AutopostState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("decode autopost state: %w", err)
	}
	if state.Items == nil {
		state.Items = map[string]output.AutopostItemState{}
	}
	return &state, nil
}

func SaveAutopostState(path string, state *output.AutopostState) error {
	state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return output.WriteJSON(path, state)
}

func RunAutopost(ctx context.Context, queuePath, jobID string, cfg AutopostConfig, execute PostExecutor) (*output.AutopostReport, *output.AutopostState, error) {
	posts, queueInterval, err := ResolveQueuePosts(queuePath)
	if err != nil {
		return nil, nil, err
	}

	state, err := LoadAutopostState(cfg.StatePath)
	if err != nil {
		return nil, nil, err
	}
	state.QueuePath = output.NormalizePath(queuePath)

	if cfg.Interval <= 0 {
		cfg.Interval = queueInterval
	}
	if cfg.Interval <= 0 {
		cfg.Interval = 30 * time.Minute
	}
	if cfg.CooldownBase <= 0 {
		cfg.CooldownBase = 6 * time.Hour
	}
	if cfg.CooldownMax <= 0 {
		cfg.CooldownMax = cfg.CooldownBase
	}
	if cfg.MaxRetries < 0 {
		cfg.MaxRetries = 0
	}
	if cfg.MaxRetries > 3 {
		cfg.MaxRetries = 3
	}

	report := &output.AutopostReport{
		Job:       jobID,
		QueuePath: output.NormalizePath(queuePath),
		Interval:  cfg.Interval.String(),
		Jitter:    formatJitter(cfg.Jitter),
		StartedAt: time.Now().UTC().Format(time.RFC3339),
		Throttle:  state.Throttle,
	}

	if blockedUntil := parseRFC3339(state.Throttle.BlockedUntil); !blockedUntil.IsZero() && time.Now().Before(blockedUntil) {
		err := fmt.Errorf("autopost is blocked until %s", blockedUntil.UTC().Format(time.RFC3339))
		report.Errors = append(report.Errors, output.JobError{Stage: "throttle", Message: err.Error()})
		report.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return report, state, err
	}

	for index, item := range posts {
		if ctx.Err() != nil {
			break
		}

		itemState := state.Items[item.Request.ID]
		if cfg.Resume && itemState.Status == "posted" {
			report.Results = append(report.Results, output.PostResult{
				Request:       item.Request,
				Status:        "skipped",
				SessionStatus: state.Throttle.SessionStatus,
				FinishedAt:    time.Now().UTC().Format(time.RFC3339),
			})
			continue
		}

		if !item.NotBefore.IsZero() && time.Now().Before(item.NotBefore) {
			report.Results = append(report.Results, output.PostResult{
				Request:       item.Request,
				Status:        "scheduled",
				SessionStatus: state.Throttle.SessionStatus,
				FinishedAt:    time.Now().UTC().Format(time.RFC3339),
			})
			continue
		}

		success := false

		for attempt := 1; attempt <= cfg.MaxRetries+1; attempt++ {
			rawDir := ""
			if cfg.RawRoot != "" {
				rawDir = filepath.Join(cfg.RawRoot, fmt.Sprintf("%02d-%s", index+1, sanitizeQueueID(item.Request.ID)), fmt.Sprintf("attempt-%02d", attempt))
			}

			result, execErr := execute(ctx, item.Request, attempt, jobID, rawDir)
			if result == nil {
				result = &output.PostResult{
					Request:       item.Request,
					Status:        "failed",
					SessionStatus: output.SessionStatusUnknownFailure,
					StartedAt:     time.Now().UTC().Format(time.RFC3339),
					FinishedAt:    time.Now().UTC().Format(time.RFC3339),
				}
				if execErr != nil {
					result.Errors = append(result.Errors, output.JobError{Stage: "publish", Message: execErr.Error()})
				}
			}
			result.Attempt = attempt
			itemState.TargetURL = item.Request.TargetURL
			itemState.Attempts++
			itemState.LastTriedAt = time.Now().UTC().Format(time.RFC3339)
			if execErr == nil && result.Published {
				itemState.Status = "posted"
				itemState.PostedAt = result.PublishedAt
				itemState.LastError = ""
				state.Items[item.Request.ID] = itemState
				state.Throttle = output.ThrottleState{
					SessionStatus: output.SessionStatusReady,
				}
				success = true
				report.Results = append(report.Results, *result)
				if saveErr := SaveAutopostState(cfg.StatePath, state); saveErr != nil {
					report.Errors = append(report.Errors, output.JobError{Stage: "state", Message: saveErr.Error()})
				}
				break
			}

			status := result.SessionStatus
			if status == "" {
				status = output.SessionStatusUnknownFailure
			}
			itemState.Status = "failed"
			if execErr != nil {
				itemState.LastError = execErr.Error()
			} else {
				itemState.LastError = fmt.Sprintf("post attempt failed with status %s", status)
			}
			state.Items[item.Request.ID] = itemState

			switch status {
			case output.SessionStatusLoginRequired, output.SessionStatusSessionExpired, output.SessionStatusCheckpoint:
				state.Throttle = output.ThrottleState{
					SessionStatus: status,
					FailureStreak: state.Throttle.FailureStreak + 1,
					LastError:     itemState.LastError,
					LastFailureAt: time.Now().UTC().Format(time.RFC3339),
				}
				report.Throttle = state.Throttle
				report.Results = append(report.Results, *result)
				report.Errors = append(report.Errors, output.JobError{Stage: "session", Message: itemState.LastError})
				report.FinishedAt = time.Now().UTC().Format(time.RFC3339)
				_ = SaveAutopostState(cfg.StatePath, state)
				return report, state, fmt.Errorf("session is %s", status)
			case output.SessionStatusTemporarilyBlocked, output.SessionStatusRateLimited:
				blockDelay := computeBlockedDelay(cfg.CooldownBase, cfg.CooldownMax, state.Throttle.FailureStreak+1)
				blockedUntil := time.Now().Add(blockDelay).UTC().Format(time.RFC3339)
				state.Throttle = output.ThrottleState{
					SessionStatus: status,
					FailureStreak: state.Throttle.FailureStreak + 1,
					BlockedUntil:  blockedUntil,
					LastError:     itemState.LastError,
					LastFailureAt: time.Now().UTC().Format(time.RFC3339),
				}
				report.Throttle = state.Throttle
				report.Results = append(report.Results, *result)
				report.Errors = append(report.Errors, output.JobError{Stage: "throttle", Message: itemState.LastError})
				report.FinishedAt = time.Now().UTC().Format(time.RFC3339)
				_ = SaveAutopostState(cfg.StatePath, state)
				return report, state, fmt.Errorf("session is %s until %s", status, blockedUntil)
			}

			if attempt <= cfg.MaxRetries {
				delay := applyJitter(retryDelay(attempt), cfg.Jitter)
				state.Throttle = output.ThrottleState{
					SessionStatus: output.SessionStatusUnknownFailure,
					FailureStreak: state.Throttle.FailureStreak + 1,
					RetryCount:    attempt,
					LastError:     itemState.LastError,
					LastFailureAt: time.Now().UTC().Format(time.RFC3339),
					NextRetryAt:   time.Now().Add(delay).UTC().Format(time.RFC3339),
				}
				report.Throttle = state.Throttle
				if saveErr := SaveAutopostState(cfg.StatePath, state); saveErr != nil {
					report.Errors = append(report.Errors, output.JobError{Stage: "state", Message: saveErr.Error()})
				}
				if err := sleepWithContext(ctx, delay); err != nil {
					report.Errors = append(report.Errors, output.JobError{Stage: "sleep", Message: err.Error()})
					report.FinishedAt = time.Now().UTC().Format(time.RFC3339)
					return report, state, err
				}
				continue
			}

			state.Throttle = output.ThrottleState{
				SessionStatus: status,
				FailureStreak: state.Throttle.FailureStreak + 1,
				LastError:     itemState.LastError,
				LastFailureAt: time.Now().UTC().Format(time.RFC3339),
			}
			report.Results = append(report.Results, *result)
			report.Errors = append(report.Errors, output.JobError{Stage: "publish", Message: itemState.LastError})
			report.Throttle = state.Throttle
			if saveErr := SaveAutopostState(cfg.StatePath, state); saveErr != nil {
				report.Errors = append(report.Errors, output.JobError{Stage: "state", Message: saveErr.Error()})
			}
		}

		if ctx.Err() != nil {
			break
		}
		if !success {
			continue
		}

		if index < len(posts)-1 {
			delay := applyJitter(cfg.Interval, cfg.Jitter)
			if err := sleepWithContext(ctx, delay); err != nil {
				report.Errors = append(report.Errors, output.JobError{Stage: "sleep", Message: err.Error()})
				report.FinishedAt = time.Now().UTC().Format(time.RFC3339)
				return report, state, err
			}
		}
	}

	report.Throttle = state.Throttle
	report.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	if saveErr := SaveAutopostState(cfg.StatePath, state); saveErr != nil {
		report.Errors = append(report.Errors, output.JobError{Stage: "state", Message: saveErr.Error()})
	}
	return report, state, collectReportErrors(report.Errors)
}

func retryDelay(retry int) time.Duration {
	schedule := retryScheduleDurations
	if retry <= 0 {
		return schedule[0]
	}
	if retry > len(schedule) {
		return schedule[len(schedule)-1]
	}
	return schedule[retry-1]
}

func computeBlockedDelay(base, max time.Duration, streak int) time.Duration {
	if base <= 0 {
		base = 6 * time.Hour
	}
	if max <= 0 {
		max = base
	}
	if streak < 1 {
		streak = 1
	}
	delay := float64(base) * math.Pow(2, float64(streak-1))
	if time.Duration(delay) > max {
		return max
	}
	return time.Duration(delay)
}

func applyJitter(base time.Duration, jitter float64) time.Duration {
	if base <= 0 || jitter <= 0 {
		return base
	}

	delta := jitter * (rand.Float64()*2 - 1)
	value := float64(base) * (1 + delta)
	if value < float64(time.Second) {
		value = float64(time.Second)
	}
	return time.Duration(value)
}

func collectReportErrors(errs []output.JobError) error {
	if len(errs) == 0 {
		return nil
	}

	parts := make([]string, 0, len(errs))
	for _, item := range errs {
		parts = append(parts, fmt.Sprintf("%s: %s", item.Stage, item.Message))
	}
	return fmt.Errorf("%s", strings.Join(parts, "; "))
}

func sanitizeQueueID(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return "item"
	}
	return strings.Trim(queueIDSanitizer.ReplaceAllString(value, "-"), "-")
}

func parseRFC3339(value string) time.Time {
	if strings.TrimSpace(value) == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

func formatJitter(jitter float64) string {
	if jitter <= 0 {
		return "0%"
	}
	return fmt.Sprintf("%.0f%%", jitter*100)
}

func strconvParseFloat(value string) (float64, error) {
	return strconv.ParseFloat(value, 64)
}
