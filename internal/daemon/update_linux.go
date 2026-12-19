//go:build linux

package daemon

import (
	"context"
	"os"
	"os/exec"

	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/selfupdate"
)

func applyAppUpdate(ctx context.Context, asset *panel.UpdateAsset, appExePath string) error {
	return selfupdate.ApplyBinary(ctx, asset, appExePath, "polaris-app")
}

func relaunchApp(appExePath string) {}

// restartDaemon restarts the systemd unit when one is installed.
func restartDaemon(dir string) {
	for _, p := range []string{"/etc/systemd/system/polaris-client.service", "/lib/systemd/system/polaris-client.service", "/usr/lib/systemd/system/polaris-client.service"} {
		if _, err := os.Stat(p); err == nil {
			_ = exec.Command("systemctl", "restart", "polaris-client").Run()
			return
		}
	}
}
