//go:build windows

package daemon

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// ensureFirewallRules adds the inbound allow rule the remote
// desktop handshake listener (TCP 47920) and LAN discovery
// (UDP 47921) need. Windows Firewall blocks unsolicited inbound
// to the tunnel interface by default, which presented as
// "dial host handshake: i/o timeout" on the controller while
// the panel session was already accepted. The daemon runs as
// SYSTEM, so it can create the rule itself — the user should
// never have to. Idempotent: an existing rule is left alone.
func ensureFirewallRules(logf func(format string, args ...any)) {
	exe, err := os.Executable()
	if err != nil {
		logf("firewall: executable path: %v", err)
		return
	}
	script := fmt.Sprintf(`
$ErrorActionPreference = 'Stop'
if (-not (Get-NetFirewallRule -DisplayName 'Polaris Client' -ErrorAction SilentlyContinue)) {
  New-NetFirewallRule -DisplayName 'Polaris Client' -Direction Inbound -Program '%s' -Action Allow | Out-Null
  Write-Output 'added'
} else {
  Write-Output 'exists'
}`, strings.ReplaceAll(exe, "'", "''"))
	out, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
	if err != nil {
		logf("firewall: ensure rule: %v: %s", err, strings.TrimSpace(string(out)))
		return
	}
	logf("firewall: inbound allow rule for %s (%s)", exe, strings.TrimSpace(string(out)))
}
