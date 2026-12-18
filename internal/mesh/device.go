package mesh

import "fmt"

// Applier owns one live WireGuard interface and converges it onto
// rendered configs. Implementations are platform-specific; where the
// data plane is unavailable the constructor returns an error that
// says so plainly instead of pretending to be connected.
type Applier interface {
	Apply(cfg *TunnelConfig) error
	Close() error
}

// NewApplier creates the platform applier for one interface.
func NewApplier(cfg *TunnelConfig) (Applier, error) {
	a, err := newPlatformApplier(cfg)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, fmt.Errorf("wireguard data plane is not available on this platform yet (C1 ships a Linux runtime; this build renders configs only)")
	}
	return a, nil
}

// routeCIDRs extracts the allowed_ip networks from the UAPI config.
func routeCIDRs(cfg *TunnelConfig) []string {
	var out []string
	for _, line := range splitLines(cfg.UAPI) {
		if len(line) > 11 && line[:11] == "allowed_ip=" {
			out = append(out, line[11:])
		}
	}
	return out
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return out
}
