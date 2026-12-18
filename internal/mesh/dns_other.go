//go:build !darwin

package mesh

// Supported: Windows applies DNS per tunnel interface in its
// device backend; Linux resolver integration is distro-specific
// and intentionally left to the rendered config for now.
func Supported() bool { return false }

func (m *DNSManager) primaryService() (string, error) { return "", nil }
func (m *DNSManager) getDNS(string) ([]string, error) { return nil, nil }
func (m *DNSManager) setDNS(string, []string) error   { return nil }
