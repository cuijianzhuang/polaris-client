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
	ca := cfg["experimental"].(map[string]any)["clash_api"].(map[string]any)
	if ca["external_controller"] != DefaultClashAPI || ca["store_selected"] != true || ca["cache_file"] != "/state/clash-cache.db" {
		t.Fatalf("injected clash_api wrong: %v", ca)
	}
}

func TestEnsureClashAPIRespectsExisting(t *testing.T) {
	raw := []byte(`{"experimental":{"clash_api":{"external_controller":"127.0.0.1:9999","secret":"s"}},"outbounds":[]}`)
	out, ep := EnsureClashAPI(raw, "/x")
	if ep != "127.0.0.1:9999" || string(out) != string(raw) {
		t.Fatalf("existing config not respected: ep=%q out=%s", ep, out)
	}
	// Present but controller unset: sing-box default.
	raw2 := []byte(`{"experimental":{"clash_api":{}},"outbounds":[]}`)
	if _, ep := EnsureClashAPI(raw2, "/x"); ep != "127.0.0.1:9090" {
		t.Fatalf("default endpoint = %q", ep)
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
