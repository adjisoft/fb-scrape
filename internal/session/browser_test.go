package session

import (
	"testing"

	"github.com/chromedp/cdproto/network"
)

func TestDefaultAndroidLoginPersona(t *testing.T) {
	t.Parallel()

	persona := DefaultAndroidLoginPersona()
	if persona == nil {
		t.Fatalf("expected persona")
	}
	if !persona.Mobile {
		t.Fatalf("expected mobile persona")
	}
	if !persona.Touch {
		t.Fatalf("expected touch enabled")
	}
	if persona.Platform != "Android" {
		t.Fatalf("unexpected platform %s", persona.Platform)
	}
	if persona.ConnectionType != network.ConnectionTypeCellular4g {
		t.Fatalf("unexpected connection type %s", persona.ConnectionType)
	}
	if persona.Width <= 0 || persona.Height <= 0 {
		t.Fatalf("expected positive viewport dimensions")
	}
}
