//go:build !darwin && !windows

package rd

// EnsureHostAgent is a no-op on Linux: x11grab capture runs in
// the daemon process itself (no GUI-session or TCC constraint
// like macOS, no session-0 trap like Windows). Wayland capture
// will need its own portal-based path when it lands.
func EnsureHostAgent(dir string, logf func(format string, args ...any)) error {
	return nil
}
