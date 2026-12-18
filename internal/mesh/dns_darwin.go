//go:build darwin

package mesh

import (
	"fmt"
	"strings"
)

// Supported reports whether OS-level DNS integration exists on
// this platform. macOS: yes, via networksetup on the primary
// service (the utun backend has no per-interface DNS API).
func Supported() bool { return true }

func (m *DNSManager) primaryService() (string, error) {
	iface := ""
	if out, err := m.run("route", "-n", "get", "default"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "interface:") {
				iface = strings.TrimSpace(strings.TrimPrefix(line, "interface:"))
			}
		}
	}
	out, err := m.run("networksetup", "-listnetworkserviceorder")
	if err != nil {
		return "", fmt.Errorf("networksetup -listnetworkserviceorder: %w", err)
	}
	return parsePrimaryService(out, iface)
}

func (m *DNSManager) getDNS(service string) ([]string, error) {
	out, err := m.run("networksetup", "-getdnsservers", service)
	if err != nil {
		return nil, fmt.Errorf("networksetup -getdnsservers: %w", err)
	}
	return parseGetDNSOutput(out), nil
}

func (m *DNSManager) setDNS(service string, servers []string) error {
	args := []string{"-setdnsservers", service}
	if len(servers) == 0 {
		args = append(args, "empty")
	} else {
		args = append(args, servers...)
	}
	if _, err := m.run("networksetup", args...); err != nil {
		return fmt.Errorf("networksetup -setdnsservers: %w", err)
	}
	return nil
}
