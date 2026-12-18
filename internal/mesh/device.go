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
