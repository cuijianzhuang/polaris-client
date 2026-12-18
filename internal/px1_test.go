package internal

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cuijianzhuang/polaris-client/internal/proxy"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

const px1Sub = `{
  "dns": {"servers": [{"type": "udp", "server": "1.1.1.1"}]},
  "inbounds": [{"type": "mixed", "tag": "polaris-in", "listen": "127.0.0.1", "listen_port": 2080}],
  "outbounds": [{"type": "vless", "tag": "out"}],
  "route": {"rules": [{"action": "sniff"}], "final": "out"}
}`

func TestPrepareConfigTUN(t *testing.T) {
	out, err := proxy.PrepareConfigTUN([]byte(px1Sub), proxy.TUNOptions{Exclude: []string{"10.12.0.0/24", "203.0.113.7/32"}})
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}
	inbounds := cfg["inbounds"].([]any)
	if len(inbounds) != 1 {
		t.Fatalf("system-proxy inbound must be dropped in TUN mode, got %d inbounds", len(inbounds))
	}
	tun := inbounds[0].(map[string]any)
	if tun["type"] != "tun" || tun["interface_name"] != "polaris-proxy" || tun["auto_route"] != true {
		t.Fatalf("tun inbound = %v", tun)
	}
	ex := tun["route_exclude_address"].([]any)
	if len(ex) != 2 || ex[0] != "10.12.0.0/24" {
		t.Fatalf("exclusions = %v", ex)
	}
	rules := cfg["route"].(map[string]any)["rules"].([]any)
	if rules[0].(map[string]any)["action"] != "hijack-dns" {
		t.Fatalf("dns hijack rule must lead, rules = %v", rules)
	}
	// idempotent
	out2, err := proxy.PrepareConfigTUN(out, proxy.TUNOptions{Exclude: []string{"10.12.0.0/24", "203.0.113.7/32"}})
	if err != nil {
		t.Fatal(err)
	}
	var cfg2 map[string]any
	_ = json.Unmarshal(out2, &cfg2)
	if got := len(cfg2["inbounds"].([]any)); got != 1 {
		t.Fatalf("re-prepare must keep exactly one tun inbound, got %d", got)
	}
	if !strings.Contains(string(out), "polaris-tun") {
		t.Fatal("tun tag missing")
	}
}

func TestProxyModeRoundtrip(t *testing.T) {
	dir := t.TempDir()
	if got := store.ProxyMode(dir); got != "system" {
		t.Fatalf("default mode = %q", got)
	}
	if err := store.SetProxyMode(dir, "tun"); err != nil {
		t.Fatal(err)
	}
	if got := store.ProxyMode(dir); got != "tun" {
		t.Fatalf("mode = %q", got)
	}
	if err := store.SetProxyMode(dir, "bogus"); err == nil {
		t.Fatal("bogus mode must be rejected")
	}
}
