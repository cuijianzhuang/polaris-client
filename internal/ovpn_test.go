package internal

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/ovpn"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

func TestOVPNRunnerWithFakeBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fake binary")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-openvpn")
	script := "#!/bin/sh\necho \"fake openvpn args: $@\"\nexit 0\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(dir, "p.ovpn")
	_ = os.WriteFile(profile, []byte("client\nremote 127.0.0.1 1194\n"), 0o600)
	r := &ovpn.Runner{Bin: bin, ProfilePath: profile}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce with fake binary: %v", err)
	}
}

func TestOVPNPathsAndFind(t *testing.T) {
	dir := t.TempDir()
	if store.OVPNProfilePath(dir) != filepath.Join(dir, "ovpn-profile.ovpn") {
		t.Fatal("profile path")
	}
	if _, err := ovpn.FindOpenVPN(dir); err != nil {
		// PATH may or may not carry openvpn in the test env; only
		// the bin/ placement is deterministic.
		binDir := filepath.Join(dir, "bin")
		_ = os.MkdirAll(binDir, 0o755)
		name := "openvpn"
		if runtime.GOOS == "windows" {
			name = "openvpn.exe"
		}
		_ = os.WriteFile(filepath.Join(binDir, name), []byte("x"), 0o755)
		p, err2 := ovpn.FindOpenVPN(dir)
		if err2 != nil || p != filepath.Join(binDir, name) {
			t.Fatalf("bin/ lookup = %q, %v", p, err2)
		}
	}
}
