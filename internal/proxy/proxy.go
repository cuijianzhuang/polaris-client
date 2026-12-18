// Package proxy is the client's proxy module (batch PX0 of the
// unified plan): it fetches the user's sing-box subscription, runs an
// EXTERNAL sing-box binary as a supervised child process (plan §3:
// no library embedding) and points the OS system proxy at it. TUN
// mode is PX1; this batch is system-proxy mode only, which cannot
// conflict with the mesh module's interfaces.
package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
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
func PrepareConfig(raw []byte) ([]byte, error) {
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
	if !hasMixed {
		inbounds = append(inbounds, map[string]any{
			"type":        "mixed",
			"tag":         "polaris-in",
			"listen":      "127.0.0.1",
			"listen_port": LocalPort,
		})
		cfg["inbounds"] = inbounds
	}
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
	return "", fmt.Errorf("sing-box binary not found: put it in %s or on PATH (the daemon downloads the pinned release automatically)", filepath.Join(dir, "bin"))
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
	prepared, err := PrepareConfig(raw)
	if err != nil {
		return err
	}
	cfgPath := filepath.Join(r.ConfigDir, "sing-box.json")
	if err := os.WriteFile(cfgPath, prepared, 0o600); err != nil {
		return fmt.Errorf("write sing-box config: %w", err)
	}
	cmd := exec.CommandContext(ctx, r.Bin, "run", "-c", cfgPath)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start sing-box: %w", err)
	}
	r.logf("proxy: sing-box running (pid %d), system proxy target 127.0.0.1:%d", cmd.Process.Pid, LocalPort)
	return cmd.Wait()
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
