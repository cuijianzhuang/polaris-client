//go:build windows

package rd

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// EnsureHostAgent keeps the user-session host agent running on
// Windows. The daemon is a SYSTEM service in session 0: gdigrab
// there captures the session-0 desktop (blank) and SendInput
// injects into it, never reaching the interactive user — the same
// structural trap as the macOS root daemon. So, like RustDesk's
// service, the daemon spawns `polaris-client rd-agent` into the
// active console session (WTSQueryUserToken + CreateProcessAsUser
// on winsta0\default) and the agent owns capture+injection there,
// serving the daemon over the same unix-socket protocol as macOS
// (AF_UNIX is available on Windows 10 1803+).
//
// Liveness is the socket probe: when the user logs off the agent
// dies with the session, the probe fails, and the next ensure
// respawns it into whoever is logged in now. No console session
// (nobody logged in) is an explicit error, not a silent black
// screen; the login desktop itself is out of scope for v1.
func EnsureHostAgent(dir string, logf func(format string, args ...any)) error {
	if AgentReachable(dir) {
		return nil
	}
	session := windows.WTSGetActiveConsoleSessionId()
	if session == 0xFFFFFFFF {
		return fmt.Errorf("no console session; host agent waits for user login")
	}
	var userToken windows.Token
	if err := windows.WTSQueryUserToken(session, &userToken); err != nil {
		return fmt.Errorf("query console user token (session %d): %w", session, err)
	}
	defer userToken.Close()
	var primary windows.Token
	if err := windows.DuplicateTokenEx(userToken, windows.TOKEN_ALL_ACCESS, nil,
		windows.SecurityImpersonation, windows.TokenPrimary, &primary); err != nil {
		return fmt.Errorf("duplicate user token: %w", err)
	}
	defer primary.Close()

	var env *uint16
	if err := windows.CreateEnvironmentBlock(&env, primary, false); err != nil {
		return fmt.Errorf("create environment block: %w", err)
	}
	defer windows.DestroyEnvironmentBlock(env)

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmdline, err := syscall.UTF16PtrFromString(
		`"` + exe + `" rd-agent --config-dir "` + dir + `"`)
	if err != nil {
		return err
	}
	desktop, _ := syscall.UTF16PtrFromString(`winsta0\default`)
	workdir, _ := syscall.UTF16PtrFromString(filepath.Clean(dir))
	si := &windows.StartupInfo{Desktop: desktop}
	si.Cb = uint32(unsafe.Sizeof(*si))
	var pi windows.ProcessInformation
	flags := uint32(windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_NO_WINDOW)
	if err := windows.CreateProcessAsUser(primary, nil, cmdline, nil, nil,
		false, flags, env, workdir, si, &pi); err != nil {
		return fmt.Errorf("spawn host agent in session %d: %w", session, err)
	}
	_ = windows.CloseHandle(pi.Thread)
	_ = windows.CloseHandle(pi.Process)
	if logf != nil {
		logf("rd: host agent spawned in console session %d (pid %d)", session, pi.ProcessId)
	}
	return nil
}
