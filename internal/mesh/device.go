package mesh

import "fmt"

// Applier owns one live WireGuard interface and converges it onto
// rendered configs. Implementations are platform-specific; where the
// data plane is unavailable the constructor returns an error that
// says so plainly instead of pretending to be connected.
type Applier interface {
	Apply(cfg *TunnelConfig) error
	Close() error
	// Stats returns last-handshake unix seconds per peer, keyed by
	// hex public key (0 = never handshaked). Used by the C2 direct
	// state machine.
	Stats() (map[string]int64, error)
}

// ParseHandshakeAges extracts last_handshake_time_sec values from
// a wireguard UAPI get dump, keyed by the peer's hex public key.
func ParseHandshakeAges(dump string) map[string]int64 {
	out := map[string]int64{}
	var cur string
	for _, line := range splitLines(dump) {
		switch {
		case len(line) > 11 && line[:11] == "public_key=":
			cur = line[11:]
			if _, ok := out[cur]; !ok {
				out[cur] = 0
			}
		case len(line) > 23 && line[:23] == "last_handshake_time_sec" && cur != "":
			var v int64
			for _, ch := range line[24:] {
				if ch >= '0' && ch <= '9' {
					v = v*10 + int64(ch-'0')
				}
			}
			out[cur] = v
		}
	}
	return out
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
