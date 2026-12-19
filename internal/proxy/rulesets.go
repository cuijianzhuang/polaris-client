package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// LocalizeRuleSets rewrites a subscription config's remote
// rule-sets to locally downloaded files. sing-box treats a failed
// remote rule-set download as a fatal startup error, so one dead
// upstream (a 404 from the panel's rule-set proxy, say) used to
// take the whole proxy down in a restart loop. Now the client
// downloads each set itself first:
//
//   - success → the entry becomes a local rule-set at
//     <dir>/rulesets/<tag>.srs|.json;
//   - failure with an earlier downloaded copy on disk → the stale
//     copy is used;
//   - failure with no copy → the set is dropped, together with
//     every route/DNS rule that would dangle (a rule whose only
//     condition was the dropped set is removed entirely, never
//     left to match everything).
//
// dropped returns the tags that were pruned. Configs without
// remote rule-sets pass through untouched.
func LocalizeRuleSets(ctx context.Context, raw []byte, dir string, logf func(string, ...any)) ([]byte, []string) {
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return raw, nil
	}
	route, _ := cfg["route"].(map[string]any)
	sets, _ := route["rule_set"].([]any)
	if len(sets) == 0 {
		return raw, nil
	}
	rsDir := filepath.Join(dir, "rulesets")
	type job struct {
		idx  int
		m    map[string]any
		tag  string
		url  string
		file string
	}
	var jobs []job
	changed := false
	for i, s := range sets {
		m, _ := s.(map[string]any)
		if m == nil || m["type"] != "remote" {
			continue
		}
		tag, _ := m["tag"].(string)
		url, _ := m["url"].(string)
		if tag == "" || url == "" {
			continue
		}
		ext := ".srs"
		if m["format"] == "source" {
			ext = ".json"
		}
		jobs = append(jobs, job{idx: i, m: m, tag: tag, url: url,
			file: filepath.Join(rsDir, sanitizeTag(tag)+ext)})
	}
	if len(jobs) == 0 {
		return raw, nil
	}
	_ = os.MkdirAll(rsDir, 0o755)

	dropped := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	client := &http.Client{Timeout: 20 * time.Second}
	for _, jb := range jobs {
		wg.Add(1)
		go func(jb job) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if err := downloadRuleSet(ctx, client, jb.url, jb.file); err != nil {
				if st, serr := os.Stat(jb.file); serr == nil && st.Size() > 0 {
					if logf != nil {
						logf("proxy: rule-set %s download failed (%v); using the cached copy", jb.tag, err)
					}
				} else {
					mu.Lock()
					dropped[jb.tag] = true
					mu.Unlock()
					if logf != nil {
						logf("proxy: rule-set %s unavailable (%v); dropping it and its rules", jb.tag, err)
					}
					return
				}
			}
			mu.Lock()
			// A local rule-set accepts only tag/type/path/format:
			// rebuild the entry from that whitelist instead of
			// deleting known remote keys — a surviving remote-only
			// field (download_detour) makes sing-box refuse the
			// whole config at decode time.
			entry := map[string]any{"tag": jb.tag, "type": "local", "path": jb.file}
			if f, ok := jb.m["format"]; ok {
				entry["format"] = f
			}
			sets[jb.idx] = entry
			mu.Unlock()
		}(jb)
	}
	wg.Wait()
	changed = true

	if len(dropped) > 0 {
		var kept []any
		for _, s := range sets {
			if m, _ := s.(map[string]any); m != nil {
				if tag, _ := m["tag"].(string); dropped[tag] {
					continue
				}
			}
			kept = append(kept, s)
		}
		route["rule_set"] = kept
		route["rules"] = scrubRuleSetRefs(route["rules"], dropped)
		if dns, _ := cfg["dns"].(map[string]any); dns != nil {
			dns["rules"] = scrubRuleSetRefs(dns["rules"], dropped)
		}
	}
	if !changed {
		return raw, nil
	}
	out, err := json.Marshal(cfg)
	if err != nil {
		return raw, nil
	}
	var tags []string
	for t := range dropped {
		tags = append(tags, t)
	}
	return out, tags
}

// scrubRuleSetRefs removes dropped tags from rules' rule_set
// conditions (string or list form). A rule left with an empty
// rule_set list is removed when rule_set was its only key besides
// the action/outbound — a condition-less rule would match all
// traffic, which is never the intent.
func scrubRuleSetRefs(rulesAny any, dropped map[string]bool) any {
	rules, _ := rulesAny.([]any)
	if rules == nil {
		return rulesAny
	}
	out := make([]any, 0, len(rules))
	for _, r := range rules {
		m, _ := r.(map[string]any)
		if m == nil {
			out = append(out, r)
			continue
		}
		switch v := m["rule_set"].(type) {
		case string:
			if dropped[v] {
				if len(m) <= 3 { // type/action/outbound + rule_set only
					continue
				}
				delete(m, "rule_set")
			}
		case []any:
			var kept []any
			for _, t := range v {
				if s, _ := t.(string); !dropped[s] {
					kept = append(kept, t)
				}
			}
			if len(kept) == 0 && len(v) > 0 {
				if len(m) <= 3 {
					continue
				}
				delete(m, "rule_set")
			} else {
				m["rule_set"] = kept
			}
		}
		out = append(out, m)
	}
	return out
}

func downloadRuleSet(ctx context.Context, client *http.Client, url, file string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "sing-box")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return fmt.Errorf("empty rule-set body")
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

func sanitizeTag(tag string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		default:
			return '_'
		}
	}, tag)
}
