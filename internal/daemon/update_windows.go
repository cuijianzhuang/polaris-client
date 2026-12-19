//go:build windows

package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/selfupdate"
)

func applyAppUpdate(ctx context.Context, asset *panel.UpdateAsset, appExePath string) error {
	return selfupdate.ApplyBinary(ctx, asset, appExePath, "polaris-app.exe")
}

func relaunchApp(appExePath string) {}

// restartDaemon hands the service restart to a detached helper:
// the service cannot stop itself and expect to start again.
func restartDaemon(dir string) {
	bat := filepath.Join(dir, "update-restart.bat")
	body := "@echo off\r\ntimeout /t 3 /nobreak >nul\r\nnet stop PolarisClient\r\nnet start PolarisClient\r\n"
	if err := os.WriteFile(bat, []byte(body), 0o644); err != nil {
		return
	}
	cmd := exec.Command("cmd", "/c", "start", "/min", "", bat)
	_ = cmd.Start()
}
