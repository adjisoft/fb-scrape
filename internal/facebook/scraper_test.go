package facebook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeRawContentFixture(t *testing.T) {
	t.Parallel()

	fixturePath := filepath.Join("..", "tests", "fixtures", "content-extraction.json")
	data, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	var raw rawContent
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}

	item := normalizeRawContent(raw)
	if item.Author != "Example Author" {
		t.Fatalf("unexpected author: %s", item.Author)
	}
	if len(item.Media) != 2 {
		t.Fatalf("expected 2 deduplicated media entries, got %d", len(item.Media))
	}
	if len(item.Comments) != 2 {
		t.Fatalf("expected 2 comments, got %d", len(item.Comments))
	}
}

func TestEnrichContentFromArtifactsPrefersNativeVideo(t *testing.T) {
	t.Parallel()

	raw := rawContent{
		ResolvedURL: "https://www.facebook.com/example/videos/foo/111/",
		ContentType: "unknown",
		FacebookID:  "61582782911204",
		Author:      "Bad Author",
		Media: []rawMedia{
			{Type: "image", URL: "https://static.xx.fbcdn.net/rsrc.php/yv/r/QgSPOmVJB_Z.webp", Width: 36, Height: 36, Quality: "visible"},
		},
	}

	pageHTML := `"video_id":"1289101629264800","browser_native_hd_url":"https:\/\/video.xx.fbcdn.net\/video-hd.mp4","browser_native_sd_url":"https:\/\/video.xx.fbcdn.net\/video-sd.mp4","preferred_thumbnail":{"image":{"uri":"https:\/\/scontent.xx.fbcdn.net\/thumb.jpg"}},"video_owner":{"name":"Duckman"},"message":{"text":"Caption here"},"publish_time":1776795730,"shareable_url":"https:\/\/www.facebook.com\/reel\/1289101629264800"`

	enriched := enrichContentFromArtifacts(raw, pageHTML, `[]`, raw.ResolvedURL)
	if enriched.FacebookID != "1289101629264800" {
		t.Fatalf("expected enriched video id, got %s", enriched.FacebookID)
	}
	if enriched.ContentType != "reel" {
		t.Fatalf("expected content type reel, got %s", enriched.ContentType)
	}
	if enriched.Author != "Duckman" {
		t.Fatalf("expected author Duckman, got %s", enriched.Author)
	}
	if len(enriched.Media) < 2 || enriched.Media[0].Type != "video" {
		t.Fatalf("expected native video media first, got %+v", enriched.Media)
	}
	if enriched.Media[0].URL != "https://video.xx.fbcdn.net/video-hd.mp4" {
		t.Fatalf("expected hd video first, got %s", enriched.Media[0].URL)
	}
}
