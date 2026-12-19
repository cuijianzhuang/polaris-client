//go:build darwin

package rd

import (
	"sync"

	"github.com/ebitengine/purego"
)

// macOS TCC probe, run in the daemon process on purpose: the
// daemon (root LaunchDaemon, /usr/local/bin/polaris-client) is
// the process that spawns ffmpeg capture and posts CGEvents, so
// it — not the desktop app — is the permission subject the user
// must grant in System Settings. Probing from the app would
// report the app bundle's grant and guide the user to authorize
// the wrong object.
var (
	permOnce      sync.Once
	permScreen    func() bool
	permAccess    func() bool
	permAvailable bool
)

func permLoad() {
	permOnce.Do(func() {
		cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			return
		}
		as, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			return
		}
		purego.RegisterLibFunc(&permScreen, cg, "CGPreflightScreenCaptureAccess")
		purego.RegisterLibFunc(&permAccess, as, "AXIsProcessTrusted")
		permAvailable = permScreen != nil && permAccess != nil
	})
}

// ProbePermissions reports (supported, screenRecording,
// accessibility) for this process.
func ProbePermissions() (bool, bool, bool) {
	permLoad()
	if !permAvailable {
		return false, false, false
	}
	return true, permScreen(), permAccess()
}
