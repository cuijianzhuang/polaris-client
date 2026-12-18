package internal

import (
	"testing"

	"github.com/cuijianzhuang/polaris-client/internal/store"
)

func TestResolvePanelURLPrecedence(t *testing.T) {
	cases := []struct{ flag, stored, baked, want string }{
		{"https://flag.example", "https://stored.example", "https://baked.example", "https://flag.example"},
		{"", "https://stored.example", "https://baked.example", "https://stored.example"}, // user-set stored beats baked default (self-deployed panels)
		{"", "", "https://baked.example", "https://baked.example"},
		{"", "", "", ""},
	}
	for _, c := range cases {
		if got := store.ResolvePanelURL(c.flag, c.stored, c.baked); got != c.want {
			t.Fatalf("ResolvePanelURL(%q,%q,%q) = %q, want %q", c.flag, c.stored, c.baked, got, c.want)
		}
	}
	// The environment variable is the default address: it beats
	// the stored address and the baked value, loses only to --panel.
	t.Setenv("POLARIS_PANEL_URL", "https://env.example/")
	if got := store.ResolvePanelURL("", "https://stored.example", "https://baked.example"); got != "https://env.example" {
		t.Fatalf("env should be the default address, got %q", got)
	}
	if got := store.ResolvePanelURL("https://flag.example", "https://stored.example", ""); got != "https://flag.example" {
		t.Fatalf("flag should beat env, got %q", got)
	}
}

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
