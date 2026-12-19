//go:build !windows

package rd

import "fmt"

// Native capture is Windows-only in P1 (DXGI); macOS
// ScreenCaptureKit is P2 (docs/native-capture.md).
func newRawCapture(display int) (rawCapture, error) {
	return nil, fmt.Errorf("native capture not implemented on this OS")
}
