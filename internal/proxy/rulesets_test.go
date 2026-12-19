package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalizeRuleSetsPrunesDead(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/good.srs") {
			_, _ = w.Write([]byte("SRS-DATA"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	cfg := map[string]any{
		"outbounds": []any{map[string]any{"type": "direct", "tag": "direct"}},
		"route": map[string]any{
			"rule_set": []any{
				map[string]any{"type": "remote", "tag": "good", "format": "binary", "url": srv.URL + "/good.srs", "download_detour": "proxy", "update_interval": "24h"},
				map[string]any{"type": "remote", "tag": "geoip-cloudflare", "format": "binary", "url": srv.URL + "/dead.srs"},
			},
			"rules": []any{
				map[string]any{"rule_set": "geoip-cloudflare", "action": "route", "outbound": "direct"},
				map[string]any{"rule_set": []any{"good", "geoip-cloudflare"}, "domain_suffix": []any{"example.com"}, "action": "route", "outbound": "direct"},
				map[string]any{"ip_is_private": true, "action": "route", "outbound": "direct"},
			},
			"final": "direct",
		},
	}
	raw, _ := json.Marshal(cfg)
	dir := t.TempDir()
	out, dropped := LocalizeRuleSets(context.Background(), raw, dir, nil)
	if len(dropped) != 1 || dropped[0] != "geoip-cloudflare" {
		t.Fatalf("dropped = %v", dropped)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	route := got["route"].(map[string]any)
	sets := route["rule_set"].([]any)
	if len(sets) != 1 {
		t.Fatalf("rule_set len = %d", len(sets))
	}
	good := sets[0].(map[string]any)
	if good["type"] != "local" || good["url"] != nil {
		t.Fatalf("good set not localized: %v", good)
	}
	for _, k := range []string{"download_detour", "update_interval", "http_client"} {
		if _, ok := good[k]; ok {
			t.Fatalf("remote-only field %s survived localization: %v", k, good)
		}
	}
	if good["format"] != "binary" || good["tag"] != "good" {
		t.Fatalf("kept fields wrong: %v", good)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "rulesets", "good.srs")); err != nil || string(data) != "SRS-DATA" {
		t.Fatalf("cached file: %v %q", err, data)
	}
	rules := route["rules"].([]any)
	if len(rules) != 2 {
		t.Fatalf("rules len = %d, want 2 (dead-only rule pruned)", len(rules))
	}
	mixed := rules[0].(map[string]any)
	if rs, _ := mixed["rule_set"].([]any); len(rs) != 1 || rs[0] != "good" {
		t.Fatalf("mixed rule rule_set = %v", mixed["rule_set"])
	}
}

func TestLocalizeRuleSetsPassthrough(t *testing.T) {
	raw := []byte(`{"outbounds":[],"route":{"rules":[]}}`)
	out, dropped := LocalizeRuleSets(context.Background(), raw, t.TempDir(), nil)
	if string(out) != string(raw) || dropped != nil {
		t.Fatalf("passthrough changed the config")
	}
}
