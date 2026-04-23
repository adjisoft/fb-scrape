package facebook

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"maps"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"fb-scrape/internal/output"
	"fb-scrape/internal/session"

	"github.com/chromedp/chromedp"
)

type Scraper struct {
	browser *session.Browser
	client  *http.Client
	cookies []*http.Cookie
}

type ScrapeOptions struct {
	Timeout       time.Duration
	LimitPosts    int
	LimitComments int
	RawDir        string
}

type profileExtraction struct {
	Profile profileExtractionProfile `json:"profile"`
	Posts   []rawContent             `json:"posts"`
}

type profileExtractionProfile struct {
	DisplayName string `json:"displayName"`
	Username    string `json:"username"`
	ProfileURL  string `json:"profileUrl"`
	Bio         string `json:"bio"`
	AvatarURL   string `json:"avatarUrl"`
	Followers   string `json:"followers"`
	Friends     string `json:"friends"`
	Verified    bool   `json:"verified"`
}

type rawComment struct {
	Author    string `json:"author"`
	Text      string `json:"text"`
	Timestamp string `json:"timestamp"`
}

type rawMedia struct {
	Type    string `json:"type"`
	URL     string `json:"url"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Quality string `json:"quality"`
}

type rawContent struct {
	ResolvedURL string       `json:"resolvedUrl"`
	ContentType string       `json:"contentType"`
	FacebookID  string       `json:"facebookId"`
	Author      string       `json:"author"`
	Caption     string       `json:"caption"`
	CreatedAt   string       `json:"createdAt"`
	Media       []rawMedia   `json:"media"`
	Comments    []rawComment `json:"comments"`
}

func NewScraper(browser *session.Browser, client *http.Client, cookies []*http.Cookie) *Scraper {
	return &Scraper{
		browser: browser,
		client:  client,
		cookies: cookies,
	}
}

func (s *Scraper) ScrapeContent(ctx context.Context, inputURL string, jobID string, opts ScrapeOptions) (*output.Manifest, error) {
	resolved, contentType, facebookID, err := NormalizeContentURL(inputURL)
	if err != nil {
		return nil, err
	}

	manifest := &output.Manifest{
		Job:         jobID,
		InputURL:    inputURL,
		ResolvedURL: resolved,
		ContentType: contentType,
		FacebookID:  facebookID,
		ScrapedAt:   time.Now().UTC().Format(time.RFC3339),
	}

	raw, rawArtifacts, scrapeErr := s.scrapeContentWithBrowser(ctx, resolved, opts)
	manifest.RawArtifacts = append(manifest.RawArtifacts, rawArtifacts...)
	if scrapeErr != nil {
		manifest.Errors = append(manifest.Errors, output.JobError{Stage: "scrape", Message: scrapeErr.Error()})
		return manifest, scrapeErr
	}

	item := normalizeRawContent(raw)
	manifest.ResolvedURL = firstNonEmpty(item.ResolvedURL, manifest.ResolvedURL)
	manifest.ContentType = firstNonEmpty(item.ContentType, manifest.ContentType)
	manifest.FacebookID = firstNonEmpty(item.FacebookID, manifest.FacebookID)
	manifest.Author = item.Author
	manifest.Caption = item.Caption
	manifest.CreatedAt = item.CreatedAt
	manifest.Media = item.Media
	manifest.Comments = item.Comments

	return manifest, nil
}

func (s *Scraper) ScrapeProfile(ctx context.Context, input string, jobID string, opts ScrapeOptions) (*output.ProfileDump, error) {
	resolved, username, err := NormalizeProfileInput(input)
	if err != nil {
		return nil, err
	}

	dump := &output.ProfileDump{
		Job:       jobID,
		Input:     input,
		ScrapedAt: time.Now().UTC().Format(time.RFC3339),
		Profile: output.Profile{
			Username:   username,
			ProfileURL: resolved,
		},
	}

	extraction, rawArtifacts, scrapeErr := s.scrapeProfileWithBrowser(ctx, resolved, opts)
	dump.RawArtifacts = append(dump.RawArtifacts, rawArtifacts...)
	if scrapeErr != nil {
		dump.Errors = append(dump.Errors, output.JobError{Stage: "scrape", Message: scrapeErr.Error()})
		return dump, scrapeErr
	}

	dump.Profile = output.Profile{
		DisplayName: extraction.Profile.DisplayName,
		Username:    firstNonEmpty(extraction.Profile.Username, username),
		ProfileURL:  firstNonEmpty(extraction.Profile.ProfileURL, resolved),
		Bio:         extraction.Profile.Bio,
		AvatarURL:   extraction.Profile.AvatarURL,
		Followers:   extraction.Profile.Followers,
		Friends:     extraction.Profile.Friends,
		Verified:    extraction.Profile.Verified,
	}

	for _, post := range extraction.Posts {
		dump.Posts = append(dump.Posts, normalizeRawContent(post))
	}

	return dump, nil
}

func (s *Scraper) scrapeContentWithBrowser(ctx context.Context, targetURL string, opts ScrapeOptions) (rawContent, []output.RawArtifact, error) {
	var extractionJSON string
	var pageHTML string
	var resourcesJSON string

	browserCtx, cancel := s.browser.NewContext(opts.Timeout)
	defer cancel()

	if err := session.InjectCookies(browserCtx, s.cookies); err != nil {
		return rawContent{}, nil, err
	}

	if err := chromedp.Run(browserCtx,
		chromedp.Navigate(targetURL),
		chromedp.ActionFunc(func(ctx context.Context) error {
			if err := waitForDocumentReady(ctx, 15*time.Second); err != nil {
				return err
			}
			return scrollPage(ctx, 3)
		}),
		chromedp.Evaluate(`document.documentElement ? document.documentElement.outerHTML : ""`, &pageHTML),
		chromedp.Evaluate(contentExtractionJS(opts.LimitComments), &extractionJSON),
		chromedp.Evaluate(resourceEntriesJS(), &resourcesJSON),
	); err != nil {
		return rawContent{}, nil, fmt.Errorf("browser scrape content: %w", err)
	}

	artifacts, err := writeRawArtifacts(opts.RawDir, map[string]string{
		"page.html":       pageHTML,
		"extraction.json": extractionJSON,
		"resources.json":  resourcesJSON,
	})
	if err != nil {
		return rawContent{}, nil, err
	}

	var extraction rawContent
	if err := json.Unmarshal([]byte(extractionJSON), &extraction); err != nil {
		return rawContent{}, artifacts, fmt.Errorf("decode content extraction: %w", err)
	}

	if extraction.FacebookID == "" {
		extraction.FacebookID = extractIDFromHTML(pageHTML)
	}
	if extraction.ResolvedURL == "" {
		extraction.ResolvedURL = targetURL
	}
	if extraction.ContentType == "" {
		extraction.ContentType = "unknown"
	}
	extraction = enrichContentFromArtifacts(extraction, pageHTML, resourcesJSON, targetURL)

	return extraction, artifacts, nil
}

func (s *Scraper) scrapeProfileWithBrowser(ctx context.Context, targetURL string, opts ScrapeOptions) (profileExtraction, []output.RawArtifact, error) {
	var extractionJSON string
	var pageHTML string
	var resourcesJSON string

	browserCtx, cancel := s.browser.NewContext(opts.Timeout)
	defer cancel()

	if err := session.InjectCookies(browserCtx, s.cookies); err != nil {
		return profileExtraction{}, nil, err
	}

	if err := chromedp.Run(browserCtx,
		chromedp.Navigate(targetURL),
		chromedp.ActionFunc(func(ctx context.Context) error {
			if err := waitForDocumentReady(ctx, 15*time.Second); err != nil {
				return err
			}
			return scrollPage(ctx, max(2, opts.LimitPosts))
		}),
		chromedp.Evaluate(`document.documentElement ? document.documentElement.outerHTML : ""`, &pageHTML),
		chromedp.Evaluate(profileExtractionJS(opts.LimitPosts, opts.LimitComments), &extractionJSON),
		chromedp.Evaluate(resourceEntriesJS(), &resourcesJSON),
	); err != nil {
		return profileExtraction{}, nil, fmt.Errorf("browser scrape profile: %w", err)
	}

	artifacts, err := writeRawArtifacts(opts.RawDir, map[string]string{
		"page.html":       pageHTML,
		"extraction.json": extractionJSON,
		"resources.json":  resourcesJSON,
	})
	if err != nil {
		return profileExtraction{}, nil, err
	}

	var extraction profileExtraction
	if err := json.Unmarshal([]byte(extractionJSON), &extraction); err != nil {
		return profileExtraction{}, artifacts, fmt.Errorf("decode profile extraction: %w", err)
	}

	if extraction.Profile.ProfileURL == "" {
		extraction.Profile.ProfileURL = targetURL
	}

	return extraction, artifacts, nil
}

func normalizeRawContent(raw rawContent) output.ContentItem {
	raw.Media = filterAndSortMedia(raw.Media)

	item := output.ContentItem{
		ResolvedURL: strings.TrimSpace(raw.ResolvedURL),
		ContentType: strings.TrimSpace(raw.ContentType),
		FacebookID:  strings.TrimSpace(raw.FacebookID),
		Author:      strings.TrimSpace(raw.Author),
		Caption:     strings.TrimSpace(raw.Caption),
		CreatedAt:   strings.TrimSpace(raw.CreatedAt),
	}

	seenMedia := map[string]struct{}{}
	for _, media := range raw.Media {
		if media.URL == "" {
			continue
		}
		if _, ok := seenMedia[media.URL]; ok {
			continue
		}
		seenMedia[media.URL] = struct{}{}
		item.Media = append(item.Media, output.Media{
			Type:    strings.TrimSpace(media.Type),
			URL:     strings.TrimSpace(media.URL),
			Width:   media.Width,
			Height:  media.Height,
			Quality: strings.TrimSpace(media.Quality),
		})
	}

	for _, comment := range raw.Comments {
		if strings.TrimSpace(comment.Text) == "" {
			continue
		}
		item.Comments = append(item.Comments, output.Comment{
			Author:    strings.TrimSpace(comment.Author),
			Text:      strings.TrimSpace(comment.Text),
			Timestamp: strings.TrimSpace(comment.Timestamp),
		})
	}

	return item
}

func writeRawArtifacts(rawDir string, files map[string]string) ([]output.RawArtifact, error) {
	if rawDir == "" {
		return nil, nil
	}

	var artifacts []output.RawArtifact
	names := slices.Sorted(maps.Keys(files))
	for _, name := range names {
		value := files[name]
		path := filepath.Join(rawDir, name)
		if err := output.WriteText(path, value); err != nil {
			return nil, fmt.Errorf("write raw artifact %s: %w", name, err)
		}
		artifacts = append(artifacts, output.RawArtifact{
			Kind: strings.TrimSuffix(name, filepath.Ext(name)),
			Path: output.NormalizePath(path),
		})
	}
	return artifacts, nil
}

func scrollPage(ctx context.Context, rounds int) error {
	for i := 0; i < rounds; i++ {
		if err := chromedp.Run(ctx,
			chromedp.Evaluate(`window.scrollTo({top: document.body.scrollHeight, behavior: "instant"});`, nil),
		); err != nil {
			return err
		}
		if err := sleepWithContext(ctx, 1200*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func extractIDFromHTML(body string) string {
	matches := []*regexp.Regexp{
		regexp.MustCompile(`"video_id":"(\d+)"`),
		regexp.MustCompile(`"browser_native_hd_url":"[^"]+","id":"(\d+)"`),
		regexp.MustCompile(`"videoID":"(\d+)"`),
		regexp.MustCompile(`"story_fbid=(\d+)"`),
		regexp.MustCompile(`"post_id":"(\d+)"`),
	}
	for _, re := range matches {
		if match := re.FindStringSubmatch(body); len(match) == 2 {
			return match[1]
		}
	}
	return ""
}

func enrichContentFromArtifacts(raw rawContent, pageHTML, resourcesJSON, targetURL string) rawContent {
	for _, media := range extractMediaFromHTML(pageHTML) {
		raw.Media = append(raw.Media, media)
	}
	for _, media := range extractMediaFromResources(resourcesJSON) {
		raw.Media = append(raw.Media, media)
	}

	if resolved := firstNonEmpty(extractQuotedValue(pageHTML, `"shareable_url":"([^"]+)"`), extractQuotedValue(pageHTML, `"permalink_url":"([^"]+)"`)); resolved != "" {
		raw.ResolvedURL = resolved
	}
	if raw.ResolvedURL == "" {
		raw.ResolvedURL = targetURL
	}

	if id := firstNonEmpty(
		extractQuotedValue(pageHTML, `"video_id":"(\d+)"`),
		extractQuotedValue(pageHTML, `"playback_video":\{[^}]*"id":"(\d+)"`),
		extractQuotedValue(pageHTML, `"story_fbid":\["(\d+)"\]`),
	); id != "" {
		raw.FacebookID = id
	}

	if author := extractQuotedValue(pageHTML, `"video_owner":\{(?s:.*?)"name":"([^"]+)"`); author != "" {
		raw.Author = author
	}
	if caption := firstNonEmpty(
		extractQuotedValue(pageHTML, `"message":\{"text":"([^"]+)"`),
		extractQuotedValue(pageHTML, `"title":\{"text":"([^"]+)"`),
	); caption != "" {
		raw.Caption = caption
	}
	if publishTime := extractQuotedValue(pageHTML, `"publish_time":(\d+)`); publishTime != "" {
		if unix, err := strconv.ParseInt(publishTime, 10, 64); err == nil {
			raw.CreatedAt = time.Unix(unix, 0).UTC().Format(time.RFC3339)
		}
	}

	raw.Media = filterAndSortMedia(raw.Media)
	raw.ContentType = classifyRawContent(raw)
	return raw
}

func extractMediaFromHTML(pageHTML string) []rawMedia {
	patterns := []struct {
		kind    string
		quality string
		pattern string
	}{
		{kind: "video", quality: "hd", pattern: `"browser_native_hd_url":"([^"]+)"`},
		{kind: "video", quality: "sd", pattern: `"browser_native_sd_url":"([^"]+)"`},
		{kind: "video", quality: "hd", pattern: `"playable_url_quality_hd":"([^"]+)"`},
		{kind: "video", quality: "sd", pattern: `"playable_url":"([^"]+)"`},
		{kind: "image", quality: "thumbnail", pattern: `"first_frame_thumbnail":"([^"]+)"`},
		{kind: "image", quality: "thumbnail", pattern: `"thumbnailImage":\{"uri":"([^"]+)"`},
		{kind: "image", quality: "thumbnail", pattern: `"preferred_thumbnail":\{"image":\{"uri":"([^"]+)"`},
	}

	var media []rawMedia
	for _, item := range patterns {
		if value := extractQuotedValue(pageHTML, item.pattern); value != "" {
			media = append(media, rawMedia{
				Type:    item.kind,
				URL:     value,
				Quality: item.quality,
			})
		}
	}
	return media
}

type resourceEntry struct {
	Name          string `json:"name"`
	InitiatorType string `json:"initiatorType"`
}

func extractMediaFromResources(resourcesJSON string) []rawMedia {
	var entries []resourceEntry
	if err := json.Unmarshal([]byte(resourcesJSON), &entries); err != nil {
		return nil
	}

	var media []rawMedia
	for _, entry := range entries {
		switch {
		case strings.Contains(entry.Name, "video.") && strings.Contains(entry.Name, ".mp4"):
			media = append(media, rawMedia{Type: "video", URL: entry.Name, Quality: "network"})
		case strings.Contains(entry.Name, "scontent.") && looksLikeImageURL(entry.Name):
			media = append(media, rawMedia{Type: "image", URL: entry.Name, Quality: "network"})
		}
	}
	return media
}

func extractQuotedValue(body, pattern string) string {
	re := regexp.MustCompile(pattern)
	match := re.FindStringSubmatch(body)
	if len(match) != 2 {
		return ""
	}
	return decodeEscapedURL(match[1])
}

func decodeEscapedURL(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}

	unquoted, err := strconv.Unquote(`"` + value + `"`)
	if err == nil {
		value = unquoted
	}
	value = strings.ReplaceAll(value, `\/`, `/`)
	return html.UnescapeString(value)
}

func filterAndSortMedia(media []rawMedia) []rawMedia {
	seen := map[string]struct{}{}
	filtered := make([]rawMedia, 0, len(media))
	hasVideo := false

	for _, item := range media {
		item.URL = strings.TrimSpace(item.URL)
		item.Type = strings.TrimSpace(item.Type)
		item.Quality = strings.TrimSpace(item.Quality)
		if item.URL == "" || item.Type == "" {
			continue
		}
		if _, ok := seen[item.URL]; ok {
			continue
		}
		if shouldSkipMedia(item) {
			continue
		}
		seen[item.URL] = struct{}{}
		if item.Type == "video" {
			hasVideo = true
		}
		filtered = append(filtered, item)
	}

	if hasVideo {
		trimmed := make([]rawMedia, 0, len(filtered))
		keptThumbnail := false
		for _, item := range filtered {
			if item.Type == "video" {
				trimmed = append(trimmed, item)
				continue
			}
			if item.Type == "image" && !keptThumbnail && !isLowValueImage(item) {
				trimmed = append(trimmed, item)
				keptThumbnail = true
			}
		}
		filtered = trimmed
	}

	sort.SliceStable(filtered, func(i, j int) bool {
		return mediaRank(filtered[i]) < mediaRank(filtered[j])
	})

	return filtered
}

func shouldSkipMedia(item rawMedia) bool {
	if item.Type == "image" && isPlaceholderImage(item) {
		return true
	}
	if item.Type == "image" && item.Width > 0 && item.Height > 0 && item.Width < 80 && item.Height < 80 {
		return true
	}
	return false
}

func isPlaceholderImage(item rawMedia) bool {
	url := strings.ToLower(item.URL)
	return strings.Contains(url, "static.xx.fbcdn.net") || strings.Contains(url, "/rsrc.php/")
}

func looksLikeImageURL(value string) bool {
	value = strings.ToLower(value)
	return strings.Contains(value, ".jpg") || strings.Contains(value, ".jpeg") || strings.Contains(value, ".png") || strings.Contains(value, ".webp")
}

func isLowValueImage(item rawMedia) bool {
	url := strings.ToLower(item.URL)
	return isPlaceholderImage(item) ||
		strings.Contains(url, "hads-ak-prn2") ||
		strings.Contains(url, "s40x40") ||
		strings.Contains(url, "/t39.30808-1/") ||
		(item.Width > 0 && item.Height > 0 && item.Width < 120 && item.Height < 120)
}

func mediaRank(item rawMedia) int {
	switch {
	case item.Type == "video" && item.Quality == "hd":
		return 0
	case item.Type == "video" && item.Quality == "sd":
		return 1
	case item.Type == "video":
		return 2
	case item.Type == "image" && item.Quality == "thumbnail":
		return 3
	default:
		return 4
	}
}

func classifyRawContent(raw rawContent) string {
	if strings.Contains(raw.ResolvedURL, "/reel/") {
		return "reel"
	}
	if strings.Contains(raw.ResolvedURL, "/videos/") {
		return "video"
	}
	for _, media := range raw.Media {
		if media.Type == "video" {
			return "video"
		}
	}
	if raw.ContentType != "" && raw.ContentType != "unknown" {
		return raw.ContentType
	}
	return "unknown"
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
