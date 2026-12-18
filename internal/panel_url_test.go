package internal

import (
	"testing"

	"github.com/cuijianzhuang/polaris-client/internal/store"
)

func TestEffectivePanelURLPrecedence(t *testing.T) {
	st := &store.State{PanelURL: "https://stored.example"}
	if got := store.EffectivePanelURL(st); got != "https://stored.example" {
		t.Fatalf("stored only: %q", got)
	}
	t.Setenv("POLARIS_PANEL_URL", "https://env.example/")
	if got := store.EffectivePanelURL(st); got != "https://env.example" {
		t.Fatalf("env should win and be trimmed: %q", got)
	}
	t.Setenv("POLARIS_PANEL_URL", "")
	if got := store.EffectivePanelURL(st); got != "https://stored.example" {
		t.Fatalf("empty env falls back: %q", got)
	}
}
