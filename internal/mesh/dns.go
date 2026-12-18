package mesh

import (
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"sync"
)

// DNSManager writes the mesh's DNS servers into the OS resolver
// (macOS: networksetup on the primary service) and restores the
// previous setting when the mesh goes away. Platforms without an
// implementation report Supported() == false and Apply is a
// no-op: per-interface DNS already happens in the Windows device
// backend, and Linux resolver integration varies by distro.
type DNSManager struct {
	mu       sync.Mutex
	run      func(name string, args ...string) (string, error)
	service  string
	previous []string
	applied  []string
	active   bool
}

func NewDNSManager() *DNSManager {
	return &DNSManager{run: func(name string, args ...string) (string, error) {
		out, err := exec.Command(name, args...).CombinedOutput()
		return string(out), err
	}}
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	as := append([]string(nil), a...)
	bs := append([]string(nil), b...)
	sort.Strings(as)
	sort.Strings(bs)
	for i := range as {
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}

// Apply points the OS resolver at servers (union across active
// inbounds). Re-applying the same set is a no-op; the pre-mesh
// setting is captured once and kept for Restore.
func (m *DNSManager) Apply(servers []string) error {
	if !Supported() {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active && sameStringSet(m.applied, servers) {
		return nil
	}
	svc, err := m.primaryService()
	if err != nil {
		return err
	}
	if !m.active {
		prev, err := m.getDNS(svc)
		if err != nil {
			return err
		}
		m.previous = prev
		m.service = svc
	}
	if err := m.setDNS(svc, servers); err != nil {
		return err
	}
	m.applied = append([]string(nil), servers...)
	m.active = true
	return nil
}

// Restore puts back the DNS setting captured before the first
// Apply. Safe to call when inactive.
func (m *DNSManager) Restore() error {
	if !Supported() {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.active {
		return nil
	}
	if err := m.setDNS(m.service, m.previous); err != nil {
		return err
	}
	m.active = false
	m.applied = nil
	m.previous = nil
	return nil
}

// parseGetDNSOutput parses `networksetup -getdnsservers` output:
// one IP per line, or a sentence when none are set.
func parseGetDNSOutput(out string) []string {
	var servers []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.Contains(line, "aren't any") || strings.Contains(line, "No DNS") {
			return nil
		}
		servers = append(servers, line)
	}
	return servers
}

// parsePrimaryService picks the enabled service whose hardware
// device matches the default-route interface from
// -listnetworkserviceorder output; falls back to the first
// enabled service.
func parsePrimaryService(orderOut, defaultIface string) (string, error) {
	var firstEnabled string
	lines := strings.Split(orderOut, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		// Entry header: "(1) Wi-Fi" or "(*) Wi-Fi" when disabled.
		if !strings.HasPrefix(line, "(") {
			continue
		}
		close := strings.Index(line, ")")
		if close < 0 {
			continue
		}
		mark := line[1:close]
		name := strings.TrimSpace(line[close+1:])
		if mark == "*" || name == "" {
			continue // disabled service
		}
		if firstEnabled == "" {
			firstEnabled = name
		}
		// The next line carries "(Hardware Port: ..., Device: en0)".
		if i+1 < len(lines) && defaultIface != "" && strings.Contains(lines[i+1], "Device: "+defaultIface+")") {
			return name, nil
		}
	}
	if firstEnabled != "" {
		return firstEnabled, nil
	}
	return "", fmt.Errorf("no enabled network service found")
}
