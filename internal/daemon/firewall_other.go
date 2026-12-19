//go:build !windows

package daemon

func ensureFirewallRules(logf func(format string, args ...any)) {}
