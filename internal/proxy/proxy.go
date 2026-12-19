// Package proxy is the client's proxy module (batch PX0 of the
// unified plan): it fetches the user's sing-box subscription, runs an
// EXTERNAL sing-box binary as a supervised child process (plan §3:
// no library embedding) and points the OS system proxy at it. TUN
// mode is PX1; this batch is system-proxy mode only, which cannot
// conflict with the mesh module's interfaces.
package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// LocalPort is the fixed mixed-inbound port for PX0.
const LocalPort = 2080

// FetchSubscription downloads a sing-box JSON configuration.
func FetchSubscription(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "sing-box")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch subscription: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("fetch subscription: %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	return raw, nil
}

// PrepareConfig validates a fetched sing-box config and ensures a
// local mixed inbound exists on LocalPort, returning the config to
// write to disk. A config that already defines inbounds is left
// untouched except that the mixed inbound is appended when missing.
func PrepareConfig(raw []byte) ([]byte, error) { return PrepareConfigLAN(raw, false) }

// PrepareConfigLAN is PrepareConfig with the local mixed inbound
// optionally listening on 0.0.0.0 (LAN sharing).
func PrepareConfigLAN(raw []byte, allowLAN bool) ([]byte, error) {
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("subscription is not a sing-box JSON config: %w", err)
	}
	if _, ok := cfg["outbounds"]; !ok {
		return nil, fmt.Errorf("subscription config has no outbounds; not a usable sing-box config")
	}
	inbounds, _ := cfg["inbounds"].([]any)
	hasMixed := false
	for _, ib := range inbounds {
		m, _ := ib.(map[string]any)
		if m == nil {
			continue
		}
		if m["type"] == "mixed" {
			if p, ok := m["listen_port"].(float64); ok && int(p) == LocalPort {
				hasMixed = true
			}
		}
	}
	listen := "127.0.0.1"
	if allowLAN {
		listen = "0.0.0.0"
	}
	if !hasMixed {
		inbounds = append(inbounds, map[string]any{
			"type":        "mixed",
			"tag":         "polaris-in",
			"listen":      listen,
			"listen_port": LocalPort,
		})
		cfg["inbounds"] = inbounds
	} else if allowLAN {
		// The subscription's own mixed inbound on our port: widen it.
		for _, ib := range inbounds {
			if m, ok := ib.(map[string]any); ok && m["type"] == "mixed" {
				if lp, ok := m["listen_port"].(float64); ok && int(lp) == LocalPort {
					m["listen"] = listen
				}
			}
		}
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return out, nil
}

// TUNOptions configures the PX1 tun inbound.
type TUNOptions struct {
	// Exclude lists CIDRs/IPs that must never enter the proxy TUN:
	// mesh pools, hub endpoints and the panel address — the
	// network-coordinator anti-loop rule from the client plan.
	Exclude []string
}

// PrepareConfigTUN rewrites a subscription config for PX1 TUN
// mode: it drops our own system-proxy inbound, adds a sing-box
// tun inbound with auto_route, and (when the config carries a dns
// section) a DNS hijack rule so name resolution follows the
// tunnel. Idempotent: re-preparing a prepared config yields the
// same single tun inbound.
func PrepareConfigTUN(raw []byte, opts TUNOptions) ([]byte, error) {
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("subscription is not a sing-box JSON config: %w", err)
	}
	if _, ok := cfg["outbounds"]; !ok {
		return nil, fmt.Errorf("subscription config has no outbounds; not a usable sing-box config")
	}
	var inbounds []any
	for _, ib := range cfg["inbounds"].([]any) {
		m, _ := ib.(map[string]any)
		if m == nil {
			continue
		}
		if m["tag"] == "polaris-tun" || m["tag"] == "polaris-in" {
			continue // ours: re-added below (tun) or dropped (mixed)
		}
		inbounds = append(inbounds, ib)
	}
	tun := map[string]any{
		"type":           "tun",
		"tag":            "polaris-tun",
		"interface_name": "polaris-proxy",
		"address":        []string{"172.19.0.1/30"},
		"mtu":            1280,
		"auto_route":     true,
		"strict_route":   false,
		"stack":          "gvisor",
	}
	if len(opts.Exclude) > 0 {
		ex := make([]any, len(opts.Exclude))
		for i, e := range opts.Exclude {
			ex[i] = e
		}
		tun["route_exclude_address"] = ex
	}
	inbounds = append(inbounds, tun)
	cfg["inbounds"] = inbounds
	// Route actions (sing-box >= 1.13 removed the legacy inbound
	// sniff field): sniffing and DNS hijack are route rules now.
	route, _ := cfg["route"].(map[string]any)
	if route == nil {
		route = map[string]any{}
		cfg["route"] = route
	}
	var rules []any
	hasSniff, hasHijack := false, false
	for _, rl := range route["rules"].([]any) {
		m, _ := rl.(map[string]any)
		if m != nil {
			if m["action"] == "sniff" {
				hasSniff = true
			}
			if m["action"] == "hijack-dns" {
				hasHijack = true
			}
		}
		rules = append(rules, rl)
	}
	var head []any
	if !hasSniff {
		head = append(head, map[string]any{"action": "sniff"})
	}
	if _, hasDNS := cfg["dns"]; hasDNS && !hasHijack {
		head = append(head, map[string]any{"protocol": "dns", "action": "hijack-dns"})
	}
	route["rules"] = append(head, rules...)
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return out, nil
}

// FindSingBox locates the external sing-box binary: explicit path,
// then <dir>/bin/sing-box[.exe], then PATH.
func FindSingBox(dir, explicit string) (string, error) {
	if explicit != "" {
		if _, err := os.Stat(explicit); err == nil {
			return explicit, nil
		}
		return "", fmt.Errorf("sing-box binary not found at %s", explicit)
	}
	name := "sing-box"
	if isWindows() {
		name = "sing-box.exe"
	}
	cand := filepath.Join(dir, "bin", name)
	if _, err := os.Stat(cand); err == nil {
		return cand, nil
	}
	if p, err := exec.LookPath("sing-box"); err == nil {
		return p, nil
	}
	// GUI apps and launchd services run with a minimal PATH that
	// misses package-manager locations (Homebrew above all) — probe
	// them explicitly so the app and the daemon agree on "installed".
	for _, d := range wellKnownBinDirs() {
		cand := filepath.Join(d, name)
		if _, err := os.Stat(cand); err == nil {
			return cand, nil
		}
	}
	return "", fmt.Errorf("sing-box binary not found: put it in %s or on PATH (the daemon downloads the pinned release automatically)", filepath.Join(dir, "bin"))
}

// wellKnownBinDirs lists package-manager and system locations that
// a minimal-PATH process (GUI app, launchd/systemd service) would
// otherwise miss.
func wellKnownBinDirs() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/opt/homebrew/bin", "/usr/local/bin", "/opt/local/bin"}
	case "windows":
		return []string{`C:\Program Files\sing-box`}
	default:
		return []string{"/usr/local/bin", "/usr/local/sbin", "/snap/bin"}
	}
}

// Runner supervises one sing-box child process.
type Runner struct {
	Bin       string
	ConfigDir string // state dir; config written to ConfigDir/sing-box.json
	Logf      func(format string, args ...any)
	// Fetch overrides the subscription source (e.g. the panel's
	// device-token subscription endpoint). When nil, the plain
	// subscription URL passed to RunOnce/Supervise is fetched.
	Fetch func(ctx context.Context) ([]byte, error)
	// Mode reports "system" (PX0) or "tun" (PX1); nil = system.
	Mode func() string
	// Exclusions lists CIDRs/IPs kept out of the proxy TUN in tun
	// mode (mesh pools, hub and panel endpoints).
	Exclusions func() []string
	// AllowLAN reports whether the mixed inbound may listen on
	// 0.0.0.0 (system-proxy mode only; TUN captures everything).
	AllowLAN func() bool
	// Report, when set, receives lifecycle updates: running=true
	// once sing-box is up; running=false with the exit error when
	// it stops (the error includes sing-box's last fatal line).
	Report func(running bool, mode string, err error)
	// Rules supplies the local split-routing rules merged into
	// every prepared config (nil = none).
	Rules func() []UserRule
	// ClashNotify, when set, receives the effective Clash API
	// endpoint of each prepared config ("" when unknown).
	ClashNotify func(endpoint string)
}

func (r *Runner) mode() string {
	if r.Mode != nil && r.Mode() == "tun" {
		return "tun"
	}
	return "system"
}

// RunOnce fetches, prepares and runs sing-box until it exits.
func (r *Runner) RunOnce(ctx context.Context, subURL string) error {
	var raw []byte
	var err error
	if r.Fetch != nil {
		raw, err = r.Fetch(ctx)
	} else {
		raw, err = FetchSubscription(ctx, subURL)
	}
	if err != nil {
		return err
	}
	// Remote rule-sets are a startup single point of failure (one
	// 404 = sing-box refuses to start): localize them first, and
	// prune the ones that cannot be fetched at all.
	raw, _ = LocalizeRuleSets(ctx, raw, r.ConfigDir, r.logf)
	// Node selection needs a known Clash API endpoint in every
	// prepared config; local split rules merge at the same stage.
	var clashEP string
	raw, clashEP = EnsureClashAPI(raw, filepath.Join(r.ConfigDir, "clash-cache.db"))
	if r.ClashNotify != nil {
		r.ClashNotify(clashEP)
	}
	if r.Rules != nil {
		raw = ApplyUserRules(raw, r.Rules(), r.logf)
	}
	mode := r.mode()
	var prepared []byte
	if mode == "tun" {
		var ex []string
		if r.Exclusions != nil {
			ex = r.Exclusions()
		}
		prepared, err = PrepareConfigTUN(raw, TUNOptions{Exclude: ex})
	} else {
		lan := r.AllowLAN != nil && r.AllowLAN()
		prepared, err = PrepareConfigLAN(raw, lan)
	}
	if err != nil {
		return err
	}
	cfgPath := filepath.Join(r.ConfigDir, "sing-box.json")
	if err := os.WriteFile(cfgPath, prepared, 0o600); err != nil {
		return fmt.Errorf("write sing-box config: %w", err)
	}
	cmd := exec.CommandContext(ctx, r.Bin, "run", "-c", cfgPath)
	tw := &tailWriter{w: os.Stderr}
	cmd.Stdout = tw
	cmd.Stderr = tw
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start sing-box: %w", err)
	}
	if r.Report != nil {
		r.Report(true, mode, nil)
	}
	if mode == "tun" {
		r.logf("proxy: sing-box running (pid %d), TUN mode (interface polaris-proxy)", cmd.Process.Pid)
	} else {
		r.logf("proxy: sing-box running (pid %d), system proxy target 127.0.0.1:%d", cmd.Process.Pid, LocalPort)
	}
	err = cmd.Wait()
	if r.Report != nil {
		r.Report(false, mode, err)
	}
	if err != nil {
		if line := tw.lastErrorLine(); line != "" {
			return fmt.Errorf("%w — %s", err, line)
		}
	}
	return err
}

// tailWriter forwards sing-box's output to the daemon log while
// remembering the last few lines, so an exit error can carry the
// child's own fatal message (e.g. an unsupported outbound type)
// instead of a bare "exit status 1".
type tailWriter struct {
	w     io.Writer
	mu    sync.Mutex
	buf   []byte
	lines []string
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.buf = append(t.buf, p...)
	for {
		i := bytes.IndexByte(t.buf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimSpace(string(t.buf[:i]))
		t.buf = t.buf[i+1:]
		if line != "" {
			t.lines = append(t.lines, line)
			if len(t.lines) > 8 {
				t.lines = t.lines[len(t.lines)-8:]
			}
		}
	}
	t.mu.Unlock()
	return t.w.Write(p)
}

func (t *tailWriter) lastErrorLine() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := len(t.lines) - 1; i >= 0; i-- {
		if strings.Contains(t.lines[i], "FATAL") || strings.Contains(t.lines[i], "ERROR") {
			return t.lines[i]
		}
	}
	if len(t.lines) > 0 {
		return t.lines[len(t.lines)-1]
	}
	return ""
}

// Supervise keeps sing-box alive with backoff until ctx ends.
func (r *Runner) Supervise(ctx context.Context, subURL string) {
	backoff := 2 * time.Second
	for ctx.Err() == nil {
		if err := r.RunOnce(ctx, subURL); err != nil && ctx.Err() == nil {
			r.logf("proxy: %v (restart in %s)", err, backoff)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (r *Runner) logf(format string, args ...any) {
	if r.Logf != nil {
		r.Logf(format, args...)
	}
}
