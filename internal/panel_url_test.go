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
