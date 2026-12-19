//go:build !darwin

package rd

// ProbePermissions: only macOS gates capture/injection behind
// TCC grants. Windows (gdigrab + SendInput from the service)
// needs no equivalent user grant; the handshake listener rides
// the tunnel interface, so no firewall prompt is expected.
func ProbePermissions() (bool, bool, bool) {
	return false, false, false
}
