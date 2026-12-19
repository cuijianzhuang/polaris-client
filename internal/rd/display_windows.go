//go:build windows

package rd

import (
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW     = user32.NewProc("GetMonitorInfoW")
)

type winRect struct{ Left, Top, Right, Bottom int32 }

type monitorInfo struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
}

const monitorInfoPrimary = 0x1

// ListDisplays enumerates monitors via EnumDisplayMonitors.
// IDs are enumeration indexes; gdigrab captures a monitor by
// offset+size into the virtual desktop.
func ListDisplays(dir string) []Display {
	var list []Display
	cb := syscall.NewCallback(func(hmon, hdc, rect, data uintptr) uintptr {
		var mi monitorInfo
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		r, _, _ := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi)))
		if r != 0 {
			primary := mi.DwFlags&monitorInfoPrimary != 0
			list = append(list, Display{
				ID:      strconv.Itoa(len(list)),
				Name:    displayName(len(list), primary),
				Width:   int(mi.RcMonitor.Right - mi.RcMonitor.Left),
				Height:  int(mi.RcMonitor.Bottom - mi.RcMonitor.Top),
				X:       int(mi.RcMonitor.Left),
				Y:       int(mi.RcMonitor.Top),
				Primary: primary,
			})
		}
		return 1
	})
	procEnumDisplayMonitors.Call(0, 0, cb, 0)
	_ = windows.ERROR_SUCCESS
	return list
}
