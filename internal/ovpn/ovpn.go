// Package ovpn is the client's OpenVPN access module: it runs
// an external openvpn binary (same external-binary pattern as
// the proxy module's sing-box) against a user-supplied .ovpn
// profile — typically one issued from the panel's user center
// for this device. OpenVPN is the second mesh carrier next to
// WireGuard (server-relay only; the panel inbound must allow
// client-to-client traffic for device-to-device reachability).
package ovpn

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

// FindOpenVPN locates the openvpn binary: <dir>/bin, then PATH.
// There is no auto-download: builds differ per distro (the panel
// project publishes its own pinned builds for nodes, not for
// desktops), so the module reports clearly when it is missing.
func FindOpenVPN(dir string) (string, error) {
	name := "openvpn"
	if runtime.GOOS == "windows" {
		name = "openvpn.exe"
	}
	cand := filepath.Join(dir, "bin", name)
	if _, err := os.Stat(cand); err == nil {
		return cand, nil
	}
	if p, err := exec.LookPath("openvpn"); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("openvpn binary not found: install OpenVPN (2.6+) or place %s in %s", name, filepath.Join(dir, "bin"))
}

// Runner supervises one openvpn child process.
type Runner struct {
	Bin         string
	ProfilePath string
	AuthPath    string // optional; passed via --auth-user-pass when present
	Logf        func(format string, args ...any)
}

// RunOnce runs openvpn until it exits.
func (r *Runner) RunOnce(ctx context.Context) error {
	args := []string{"--config", r.ProfilePath, "--auth-nocache"}
	if r.AuthPath != "" {
		if _, err := os.Stat(r.AuthPath); err == nil {
			args = append(args, "--auth-user-pass", r.AuthPath)
		}
	}
	cmd := exec.CommandContext(ctx, r.Bin, args...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start openvpn: %w", err)
	}
	r.logf("ovpn: openvpn running (pid %d) with profile %s", cmd.Process.Pid, filepath.Base(r.ProfilePath))
	return cmd.Wait()
}

// Supervise keeps openvpn alive with backoff until ctx ends.
func (r *Runner) Supervise(ctx context.Context) {
	backoff := 2 * time.Second
	for ctx.Err() == nil {
		if err := r.RunOnce(ctx); err != nil && ctx.Err() == nil {
			r.logf("ovpn: %v (restart in %s)", err, backoff)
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
