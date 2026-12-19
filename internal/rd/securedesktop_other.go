//go:build !windows

package rd

func SecureDesktopActive() bool { return false }
