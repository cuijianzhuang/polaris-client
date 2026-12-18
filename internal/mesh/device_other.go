//go:build !linux && !windows && !darwin

package mesh

// The C1 runtime data plane is Linux-only; other platforms render
// configs (status shows them) and report the gap honestly until
// their appliers land. Builds stay green everywhere.
func newPlatformApplier(cfg *TunnelConfig) (Applier, error) {
	return nil, nil
}
