//go:build darwin

package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/selfupdate"
)

// applyAppUpdate swaps the .app bundle that contains the GUI
// executable at appExePath (<bundle>/Contents/MacOS/polaris-app).
func applyAppUpdate(ctx context.Context, asset *panel.UpdateAsset, appExePath string) error {
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(appExePath)))
	if !strings.HasSuffix(bundle, ".app") {
		return fmt.Errorf("app path %s is not inside a .app bundle", appExePath)
	}
	return selfupdate.ApplyMacApp(ctx, asset, bundle)
}

// relaunchApp quits the running GUI and reopens the new bundle
// as the console user (the daemon runs as root).
func relaunchApp(appExePath string) {
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(appExePath)))
	if !strings.HasSuffix(bundle, ".app") {
		return
	}
	_ = exec.Command("pkill", "-f", bundle+"/Contents/MacOS/polaris-app").Run()
	time.Sleep(time.Second)
	fi, err := os.Stat("/dev/console")
	if err != nil {
		return
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid == 0 {
		return
	}
	_ = exec.Command("launchctl", "asuser", fmt.Sprint(st.Uid), "open", bundle).Run()
}

// restartDaemon asks launchd to restart the daemon service so
// the swapped binary takes over.
func restartDaemon(dir string) {
	_ = exec.Command("launchctl", "kickstart", "-k", "system/com.cuijianzhuang.polaris-client").Run()
}
