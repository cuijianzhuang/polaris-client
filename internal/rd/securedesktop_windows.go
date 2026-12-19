//go:build windows

package rd

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procOpenInputDesktop          = user32.NewProc("OpenInputDesktop")
	procGetUserObjectInformationW = user32.NewProc("GetUserObjectInformationW")
	procCloseDesktop              = user32.NewProc("CloseDesktop")
)

const uoiName = 2

// SecureDesktopActive reports whether Windows is showing a
// secure desktop (UAC prompt, login/lock screen, Ctrl+Alt+Del)
// instead of the user's Default desktop. gdigrab in the user
// session captures black there; the controller should be told
// why instead of staring at a frozen frame.
func SecureDesktopActive() bool {
	h, _, _ := procOpenInputDesktop.Call(0, 0, 0x0100) // DESKTOP_READOBJECTS
	if h == 0 {
		return true // cannot even open it: treat as secure
	}
	defer procCloseDesktop.Call(h)
	buf := make([]uint16, 64)
	var needed uint32
	r, _, _ := procGetUserObjectInformationW.Call(h, uoiName,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2),
		uintptr(unsafe.Pointer(&needed)))
	if r == 0 {
		return false
	}
	return windows.UTF16ToString(buf) != "Default"
}
