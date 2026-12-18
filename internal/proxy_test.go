package internal

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cuijianzhuang/polaris-client/internal/proxy"
)

func TestPrepareConfigInjectsMixedInbound(t *testing.T) {
	raw := []byte(`{"outbounds":[{"type":"direct","tag":"direct"}],"route":{"final":"direct"}}`)
	out, err := proxy.PrepareConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}
	inbounds, _ := cfg["inbounds"].([]any)
	if len(inbounds) != 1 {
		t.Fatalf("inbounds = %v", cfg["inbounds"])
	}
	m, _ := inbounds[0].(map[string]any)
	if m["type"] != "mixed" || int(m["listen_port"].(float64)) != proxy.LocalPort {
		t.Fatalf("injected inbound = %v", m)
	}
	// second pass must not duplicate
	out2, err := proxy.PrepareConfig(out)
	if err != nil {
		t.Fatal(err)
	}
	var cfg2 map[string]any
	_ = json.Unmarshal(out2, &cfg2)
	if len(cfg2["inbounds"].([]any)) != 1 {
		t.Fatalf("duplicated inbound: %v", cfg2["inbounds"])
	}
}

func TestPrepareConfigRejectsGarbage(t *testing.T) {
	if _, err := proxy.PrepareConfig([]byte("not json")); err == nil {
		t.Fatal("expected error for non-JSON")
	}
	if _, err := proxy.PrepareConfig([]byte(`{"inbounds":[]}`)); err == nil {
		t.Fatal("expected error for config without outbounds")
	}
}

func TestSysProxyCommandShapes(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		on := proxy.SysProxyCommands(goos, true)
		off := proxy.SysProxyCommands(goos, false)
		if len(on) == 0 || len(off) == 0 {
			t.Fatalf("%s: empty plan on=%d off=%d", goos, len(on), len(off))
		}
		joined := ""
		for _, c := range on {
			joined += strings.Join(c, " ") + "\n"
		}
		if !strings.Contains(joined, "2080") {
			t.Errorf("%s: enable plan lacks the local port:\n%s", goos, joined)
		}
	}
	if got := proxy.SysProxyCommands("plan9", true); got != nil {
		t.Errorf("unknown OS should have no plan, got %v", got)
	}
}
