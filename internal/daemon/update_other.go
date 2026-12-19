//go:build !darwin && !linux && !windows

package daemon

import (
	"context"

	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/selfupdate"
)

func applyAppUpdate(ctx context.Context, asset *panel.UpdateAsset, appExePath string) error {
	return selfupdate.ApplyBinary(ctx, asset, appExePath, "polaris-app")
}

func relaunchApp(appExePath string) {}

func restartDaemon(dir string) {}
