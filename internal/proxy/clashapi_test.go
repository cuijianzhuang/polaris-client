package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEnsureClashAPIInjects(t *testing.T) {
	raw := []byte(`{"outbounds":[{"type":"selector","tag":"proxy","outbounds":["a"]}]}`)
	out, ep := EnsureClashAPI(raw, "/state/clash-cache.db")
	if ep != DefaultClashAPI {
		t.Fatalf("endpoint = %q", ep)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}
	exp := cfg["experimental"].(map[string]any)
	ca := exp["clash_api"].(map[string]any)
	// sing-box ≥1.8 FATALs on cache fields inside clash_api; the
	// cache must be experimental.cache_file and clash_api must
	// carry none of the legacy keys.
	if ca["external_controller"] != DefaultClashAPI {
		t.Fatalf("injected clash_api wrong: %v", ca)
	}
	for _, k := range []string{"cache_file", "cache_id", "store_fakeip", "store_selected"} {
		if _, ok := ca[k]; ok {
			t.Fatalf("legacy field %q left in clash_api: %v", k, ca)
		}
	}
	cf := exp["cache_file"].(map[string]any)
	if cf["enabled"] != true || cf["path"] != "/state/clash-cache.db" {
		t.Fatalf("injected cache_file wrong: %v", cf)
	}
}

func TestEnsureClashAPIRespectsExisting(t *testing.T) {
	raw := []byte(`{"experimental":{"clash_api":{"external_controller":"127.0.0.1:9999","secret":"s"}},"outbounds":[]}`)
	out, ep := EnsureClashAPI(raw, "/state/clash-cache.db")
	if ep != "127.0.0.1:9999" {
		t.Fatalf("existing endpoint not respected: ep=%q out=%s", ep, out)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}
	exp := cfg["experimental"].(map[string]any)
	if exp["clash_api"].(map[string]any)["secret"] != "s" {
		t.Fatalf("existing clash_api fields dropped: %s", out)
	}
	if exp["cache_file"].(map[string]any)["path"] != "/state/clash-cache.db" {
		t.Fatalf("cache_file not added for persistence: %s", out)
	}
	// Present but controller unset: sing-box default.
	raw2 := []byte(`{"experimental":{"clash_api":{}},"outbounds":[]}`)
	if _, ep := EnsureClashAPI(raw2, "/x"); ep != "127.0.0.1:9090" {
		t.Fatalf("default endpoint = %q", ep)
	}
}

// Subscription configs written for old sing-box carry the cache
// fields inside clash_api; sing-box 1.13.5 refuses to start on
// them, so they must be migrated, not respected as-is.
func TestEnsureClashAPIMigratesLegacyCacheFields(t *testing.T) {
	raw := []byte(`{"experimental":{"clash_api":{"external_controller":"127.0.0.1:9090","cache_file":"/old/cache.db","cache_id":"abc","store_fakeip":true,"store_selected":true}},"outbounds":[]}`)
	out, ep := EnsureClashAPI(raw, "/state/clash-cache.db")
	if ep != "127.0.0.1:9090" {
		t.Fatalf("endpoint = %q", ep)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}
	exp := cfg["experimental"].(map[string]any)
	ca := exp["clash_api"].(map[string]any)
	for _, k := range []string{"cache_file", "cache_id", "store_fakeip", "store_selected"} {
		if _, ok := ca[k]; ok {
			t.Fatalf("legacy field %q not stripped: %v", k, ca)
		}
	}
	cf := exp["cache_file"].(map[string]any)
	if cf["enabled"] != true || cf["path"] != "/old/cache.db" || cf["cache_id"] != "abc" || cf["store_fakeip"] != true {
		t.Fatalf("migrated cache_file wrong: %v", cf)
	}
}

func TestFetchGroupsAndSelect(t *testing.T) {
	var gotPUT string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			gotPUT = r.URL.Path
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"proxies": map[string]any{
			"proxy":  map[string]any{"type": "Selector", "now": "a", "all": []string{"a", "b"}},
			"a":      map[string]any{"type": "Shadowsocks"},
			"b":      map[string]any{"type": "VLESS"},
			"direct": map[string]any{"type": "Direct"},
		}})
	}))
	defer srv.Close()
	ep := strings.TrimPrefix(srv.URL, "http://")
	groups, err := FetchGroups(context.Background(), ep)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Name != "proxy" || groups[0].Now != "a" || len(groups[0].Members) != 2 {
		t.Fatalf("groups wrong: %+v", groups)
	}
	if err := SelectNode(context.Background(), ep, "proxy", "b"); err != nil {
		t.Fatal(err)
	}
	if gotPUT != "/proxies/proxy" {
		t.Fatalf("PUT path = %q", gotPUT)
	}
}
