package facebook

import "testing"

func TestNormalizeContentURL(t *testing.T) {
	t.Parallel()

	url, kind, id, err := NormalizeContentURL("https://m.facebook.com/story.php?story_fbid=1234567890&id=42")
	if err != nil {
		t.Fatalf("NormalizeContentURL returned error: %v", err)
	}

	if url != "https://facebook.com/story.php?story_fbid=1234567890&id=42" {
		t.Fatalf("unexpected normalized url: %s", url)
	}
	if kind != "post" {
		t.Fatalf("expected kind post, got %s", kind)
	}
	if id != "1234567890" {
		t.Fatalf("expected id 1234567890, got %s", id)
	}
}

func TestNormalizeProfileInput(t *testing.T) {
	t.Parallel()

	url, username, err := NormalizeProfileInput("zuck")
	if err != nil {
		t.Fatalf("NormalizeProfileInput returned error: %v", err)
	}

	if url != "https://www.facebook.com/zuck" {
		t.Fatalf("unexpected url: %s", url)
	}
	if username != "zuck" {
		t.Fatalf("unexpected username: %s", username)
	}
}

func TestNormalizeProfileInputProfilePHPKeepsIDQuery(t *testing.T) {
	t.Parallel()

	url, username, err := NormalizeProfileInput("https://www.facebook.com/profile.php?id=100092305837318")
	if err != nil {
		t.Fatalf("NormalizeProfileInput returned error: %v", err)
	}

	if url != "https://www.facebook.com/profile.php?id=100092305837318" {
		t.Fatalf("unexpected url: %s", url)
	}
	if username != "100092305837318" {
		t.Fatalf("unexpected username: %s", username)
	}
}

func TestNormalizePostingTargetRejectsLookalikeHost(t *testing.T) {
	t.Parallel()

	if _, err := NormalizePostingTarget("https://facebook.com.evil.example/zuck"); err == nil {
		t.Fatalf("expected lookalike host to be rejected")
	}
}

func TestNormalizeContentURLVideosPathUsesVideoID(t *testing.T) {
	t.Parallel()

	url, kind, id, err := NormalizeContentURL("https://www.facebook.com/61582782911204/videos/example-slug/1289101629264800/")
	if err != nil {
		t.Fatalf("NormalizeContentURL returned error: %v", err)
	}

	if url != "https://www.facebook.com/61582782911204/videos/example-slug/1289101629264800/" {
		t.Fatalf("unexpected normalized url: %s", url)
	}
	if kind != "video" {
		t.Fatalf("expected kind video, got %s", kind)
	}
	if id != "1289101629264800" {
		t.Fatalf("expected trailing video id, got %s", id)
	}
}
