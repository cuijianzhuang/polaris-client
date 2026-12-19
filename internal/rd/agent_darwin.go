//go:build darwin

package rd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// LaunchAgentLabel is the per-user host agent's launchd label.
// The agent must live in the console user's GUI session: the
// root LaunchDaemon has no WindowServer connection, so capture
// there yields no frames regardless of TCC grants.
const LaunchAgentLabel = "com.cuijianzhuang.polaris-client.rd-agent"

const launchAgentPlistPath = "/Library/LaunchAgents/" + LaunchAgentLabel + ".plist"

// LaunchAgentPlist renders the agent plist for a state dir. The
// pkg postinstall writes the same shape from the shipped
// template; the daemon self-heals with this copy so in-app
// updates (which never re-run postinstall) still migrate
// existing installs onto the agent host.
func LaunchAgentPlist(dir string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>/usr/local/bin/polaris-client</string>
		<string>rd-agent</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>POLARIS_CLIENT_HOME</key>
		<string>%s</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>StandardOutPath</key>
	<string>/tmp/polaris-rd-agent.log</string>
	<key>StandardErrorPath</key>
	<string>/tmp/polaris-rd-agent.log</string>
</dict>
</plist>
`, LaunchAgentLabel, dir)
}

// consoleUID is the uid owning /dev/console (the GUI login), 0
// when nobody is logged in (loginwindow owns it as root).
func consoleUID() int {
	fi, err := os.Stat("/dev/console")
	if err != nil {
		return 0
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid)
	}
	return 0
}

// EnsureLaunchAgent makes sure the user-session host agent is
// installed and running. Called by the root daemon while hosting
// is allowed; a no-op when the agent already answers. Writing
// /Library/LaunchAgents needs root — when the daemon itself runs
// unprivileged (dev), this reports and the caller just logs.
// EnsureHostAgent is the cross-platform name the daemon calls;
// on macOS it installs/bootstraps the LaunchAgent.
func EnsureHostAgent(dir string, logf func(format string, args ...any)) error {
	return EnsureLaunchAgent(dir, logf)
}

func EnsureLaunchAgent(dir string, logf func(format string, args ...any)) error {
	if AgentReachable(dir) {
		return nil
	}
	uid := consoleUID()
	if uid == 0 {
		return fmt.Errorf("no console user logged in; host agent waits for GUI login")
	}
	plist := LaunchAgentPlist(dir)
	if cur, err := os.ReadFile(launchAgentPlistPath); err != nil || string(cur) != plist {
		if err := os.MkdirAll(filepath.Dir(launchAgentPlistPath), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(launchAgentPlistPath, []byte(plist), 0o644); err != nil {
			return fmt.Errorf("install host agent plist: %w", err)
		}
		if logf != nil {
			logf("rd: installed user-session host agent (%s)", launchAgentPlistPath)
		}
	}
	domain := fmt.Sprintf("gui/%d", uid)
	// bootstrap is idempotent-ish: it errors when already loaded,
	// in which case kickstart restarts the (unresponsive) agent
	// onto the current binary after an upgrade.
	out, err := exec.Command("launchctl", "bootstrap", domain, launchAgentPlistPath).CombinedOutput()
	if err != nil && !strings.Contains(string(out), "already") {
		if logf != nil {
			logf("rd: launchctl bootstrap %s: %v: %s", domain, err, strings.TrimSpace(string(out)))
		}
	}
	if out, err := exec.Command("launchctl", "kickstart", "-k", domain+"/"+LaunchAgentLabel).CombinedOutput(); err != nil {
		return fmt.Errorf("kickstart host agent: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
