package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// DefaultClashAPI is the loopback endpoint the client injects
// into prepared sing-box configs so the desktop app can offer
// node selection. A high port keeps it clear of the conventional
// 9090 (often taken by other tools).
const DefaultClashAPI = "127.0.0.1:19090"

// EnsureClashAPI guarantees the config exposes a Clash API and
// reports the effective endpoint. A config that already defines
// experimental.clash_api keeps its endpoint (read back); otherwise
// the client's endpoint is injected. Either way selection
// persistence goes through experimental.cache_file in the state
// dir, so a sing-box restart keeps the user's node choice.
//
// The cache settings must NOT live inside clash_api: sing-box
// ≥1.8 (the client pins 1.13.5) FATALs at startup on the legacy
// clash_api cache_file / cache_id / store_fakeip / store_selected
// fields ("cache_file and related fields in Clash API is
// deprecated"), which put the proxy into a crash-restart loop.
// Subscription configs still carrying those fields are migrated:
// the values move to experimental.cache_file and the legacy keys
// are stripped. Verified against the pinned 1.13.5 binary's
// `check` (legacy form exits 1, migrated form exits 0).
func EnsureClashAPI(raw []byte, cacheFile string) ([]byte, string) {
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return raw, ""
	}
	exp, _ := cfg["experimental"].(map[string]any)
	if exp == nil {
		exp = map[string]any{}
		cfg["experimental"] = exp
	}
	ca, _ := exp["clash_api"].(map[string]any)
	ep := DefaultClashAPI
	changed := false
	if ca != nil {
		if s, _ := ca["external_controller"].(string); s != "" {
			ep = s
		} else {
			ep = "127.0.0.1:9090" // sing-box default
		}
	} else {
		ca = map[string]any{"external_controller": DefaultClashAPI}
		exp["clash_api"] = ca
		changed = true
	}
	// Migrate/strip the legacy cache fields sing-box ≥1.8 rejects.
	legacy := map[string]any{}
	for _, k := range []string{"cache_file", "cache_id", "store_fakeip", "store_selected"} {
		if v, ok := ca[k]; ok {
			legacy[k] = v
			delete(ca, k)
			changed = true
		}
	}
	if _, ok := exp["cache_file"].(map[string]any); !ok {
		cf := map[string]any{"enabled": true, "path": cacheFile}
		if p, ok := legacy["cache_file"].(string); ok && p != "" {
			cf["path"] = p
		}
		if v, ok := legacy["cache_id"]; ok {
			cf["cache_id"] = v
		}
		if v, ok := legacy["store_fakeip"]; ok {
			cf["store_fakeip"] = v
		}
		exp["cache_file"] = cf
		changed = true
	}
	if !changed {
		return raw, ep
	}
	out, err := json.Marshal(cfg)
	if err != nil {
		return raw, ""
	}
	return out, ep
}

// ClashMember is one selectable node inside a group.
type ClashMember struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// ClashGroup is one selector/urltest outbound as the app renders
// it: the group, its current pick and its members.
type ClashGroup struct {
	Name    string        `json:"name"`
	Type    string        `json:"type"`
	Now     string        `json:"now"`
	Members []ClashMember `json:"members"`
}

type clashProxyEntry struct {
	Type string   `json:"type"`
	Now  string   `json:"now"`
	All  []string `json:"all"`
}

func clashGet(ctx context.Context, endpoint, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+endpoint+path, nil)
	if err != nil {
		return err
	}
	cli := &http.Client{Timeout: 5 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("clash api: %s", resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

// FetchGroups lists the config's selector groups from a running
// sing-box's Clash API.
func FetchGroups(ctx context.Context, endpoint string) ([]ClashGroup, error) {
	var all struct {
		Proxies map[string]clashProxyEntry `json:"proxies"`
	}
	if err := clashGet(ctx, endpoint, "/proxies", &all); err != nil {
		return nil, err
	}
	var groups []ClashGroup
	for name, e := range all.Proxies {
		if e.Type != "Selector" && e.Type != "URLTest" {
			continue
		}
		g := ClashGroup{Name: name, Type: e.Type, Now: e.Now}
		for _, m := range e.All {
			mt := ""
			if me, ok := all.Proxies[m]; ok {
				mt = me.Type
			}
			g.Members = append(g.Members, ClashMember{Name: m, Type: mt})
		}
		groups = append(groups, g)
	}
	// Deterministic order for the UI.
	for i := 0; i < len(groups); i++ {
		for j := i + 1; j < len(groups); j++ {
			if groups[j].Name < groups[i].Name {
				groups[i], groups[j] = groups[j], groups[i]
			}
		}
	}
	return groups, nil
}

// SelectNode switches a selector group to the named member.
func SelectNode(ctx context.Context, endpoint, group, name string) error {
	body, _ := json.Marshal(map[string]string{"name": name})
	req, err := http.NewRequestWithContext(ctx, http.MethodPut,
		"http://"+endpoint+"/proxies/"+url.PathEscape(group), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	cli := &http.Client{Timeout: 5 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("clash api select: %s", resp.Status)
	}
	return nil
}

// NodeDelay measures one node's latency through the Clash API
// (milliseconds; -1 when the probe failed).
func NodeDelay(ctx context.Context, endpoint, name string) (int, error) {
	q := url.Values{
		"timeout": {"3000"},
		"url":     {"https://www.gstatic.com/generate_204"},
	}
	var out struct {
		Delay int `json:"delay"`
	}
	if err := clashGet(ctx, endpoint, "/proxies/"+url.PathEscape(name)+"/delay?"+q.Encode(), &out); err != nil {
		return -1, err
	}
	return out.Delay, nil
}
