//go:build !windows

package main

import "fmt"

// runAsServiceIfNeeded is Windows-only: macOS runs the daemon via
// the .pkg's LaunchDaemon and Linux via its package's unit, both of
// which exec `polaris-client daemon` in the foreground.
func runAsServiceIfNeeded(string) (bool, error) { return false, nil }

func cmdService([]string) error {
	return fmt.Errorf("the daemon service is managed by the installer on this platform (macOS: LaunchDaemon com.cuijianzhuang.polaris-client)")
}
