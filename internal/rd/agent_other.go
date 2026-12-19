//go:build !darwin

package rd

// EnsureLaunchAgent is macOS-only: Windows/Linux capture runs in
// the daemon process itself (gdigrab/x11grab have no GUI-session
// or TCC constraint like macOS).
func EnsureLaunchAgent(dir string, logf func(format string, args ...any)) error {
	return nil
}
