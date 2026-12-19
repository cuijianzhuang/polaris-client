//go:build windows

package rd

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows input injection via SendInput (design R1: the host is
// Windows-first). Mouse coordinates in InputEvent are absolute
// pixels on the primary display; key events are taps — the
// protocol's key message carries Down only, so every key event
// is applied as a full press+release (combos included). A
// "clipboard" event sets the host clipboard text, which pairs
// with a ctrl+v key event to type arbitrary text.

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procSendInput        = user32.NewProc("SendInput")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	procOpenClipboard    = user32.NewProc("OpenClipboard")
	procCloseClipboard   = user32.NewProc("CloseClipboard")
	procEmptyClipboard   = user32.NewProc("EmptyClipboard")
	procSetClipboardData = user32.NewProc("SetClipboardData")
	procGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
	procGlobalLock       = kernel32.NewProc("GlobalLock")
	procGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
	procGlobalFree       = kernel32.NewProc("GlobalFree")
)

const (
	inputMouse    = 0
	inputKeyboard = 1

	mouseMove        = 0x0001
	mouseLeftDown    = 0x0002
	mouseLeftUp      = 0x0004
	mouseRightDown   = 0x0008
	mouseRightUp     = 0x0010
	mouseMiddleDown  = 0x0020
	mouseMiddleUp    = 0x0040
	mouseAbsolute    = 0x8000
	mouseVirtualDesk = 0x4000

	keyUp      = 0x0002
	keyUnicode = 0x0004

	smCxScreen = 0
	smCyScreen = 1

	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCxVirtualScreen = 78
	smCyVirtualScreen = 79

	cfUnicodeText = 13
	gmemMoveable  = 0x0002
)

type mouseInput struct {
	Dx, Dy    int32
	MouseData uint32
	Flags     uint32
	Time      uint32
	_         uint32
	ExtraInfo uintptr
}

type keybdInput struct {
	Vk        uint16
	Scan      uint16
	Flags     uint32
	Time      uint32
	_         uint32
	ExtraInfo uintptr
}

// input mirrors INPUT: the union is mouseInput-sized, with
// keybdInput overlaid when Type is inputKeyboard.
type input struct {
	Type uint32
	_    uint32
	mi   mouseInput
}

func sendInputs(list []input) {
	if len(list) == 0 {
		return
	}
	procSendInput.Call(
		uintptr(len(list)),
		uintptr(unsafe.Pointer(&list[0])),
		uintptr(unsafe.Sizeof(input{})),
	)
}

func keyInput(vk uint16, scan uint16, flags uint32) input {
	in := input{Type: inputKeyboard}
	ki := (*keybdInput)(unsafe.Pointer(&in.mi))
	ki.Vk, ki.Scan, ki.Flags = vk, scan, flags
	return in
}

type winInjector struct {
	logf func(format string, args ...any)
}

func osInjector(logf func(format string, args ...any)) Injector {
	return &winInjector{logf: logf}
}

func (w *winInjector) Apply(ev InputEvent) {
	switch ev.Type {
	case "mouse":
		w.mouse(ev)
	case "key":
		strokes, err := parseKey(ev.Key)
		if err != nil {
			w.log("rd inject key %q: %v", ev.Key, err)
			return
		}
		for _, st := range strokes {
			w.stroke(st)
		}
	case "clipboard":
		if err := setClipboardText(ev.Text); err != nil {
			w.log("rd inject clipboard: %v", err)
		}
	}
}

func (w *winInjector) log(format string, args ...any) {
	if w.logf != nil {
		w.logf(format, args...)
	}
}

func (w *winInjector) mouse(ev InputEvent) {
	// Global virtual-desktop coordinates (multi-monitor): the
	// host adds the captured display's origin before injecting.
	vx, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	vy, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	vw, _, _ := procGetSystemMetrics.Call(smCxVirtualScreen)
	vh, _, _ := procGetSystemMetrics.Call(smCyVirtualScreen)
	if vw <= 1 || vh <= 1 {
		return
	}
	nx := int32((int64(ev.X) - int64(int32(vx))) * 65535 / (int64(vw) - 1))
	ny := int32((int64(ev.Y) - int64(int32(vy))) * 65535 / (int64(vh) - 1))
	flags := uint32(mouseMove | mouseAbsolute | mouseVirtualDesk)
	list := []input{{Type: inputMouse, mi: mouseInput{Dx: nx, Dy: ny, Flags: flags}}}
	if ev.Button != "" {
		var down, up uint32
		switch ev.Button {
		case "right":
			down, up = mouseRightDown, mouseRightUp
		case "middle":
			down, up = mouseMiddleDown, mouseMiddleUp
		default:
			down, up = mouseLeftDown, mouseLeftUp
		}
		flag := up
		if ev.Down {
			flag = down
		}
		list = append(list, input{Type: inputMouse, mi: mouseInput{Dx: nx, Dy: ny, Flags: flag | mouseAbsolute | mouseVirtualDesk}})
	}
	sendInputs(list)
}

func (w *winInjector) stroke(st keyStroke) {
	var mods []uint16
	if st.Ctrl {
		mods = append(mods, 0x11)
	}
	if st.Alt {
		mods = append(mods, 0x12)
	}
	if st.Shift {
		mods = append(mods, 0x10)
	}
	if st.Win {
		mods = append(mods, 0x5B)
	}
	var list []input
	for _, m := range mods {
		list = append(list, keyInput(m, 0, 0))
	}
	if st.Rune != 0 {
		list = append(list,
			keyInput(0, uint16(st.Rune), keyUnicode),
			keyInput(0, uint16(st.Rune), keyUnicode|keyUp))
	} else {
		list = append(list,
			keyInput(st.VK, 0, 0),
			keyInput(st.VK, 0, keyUp))
	}
	for i := len(mods) - 1; i >= 0; i-- {
		list = append(list, keyInput(mods[i], 0, keyUp))
	}
	sendInputs(list)
}

// setClipboardText replaces the clipboard with text
// (CF_UNICODETEXT). Clipboard calls must run on one OS thread.
func setClipboardText(text string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, err := procOpenClipboard.Call(0); ok == 0 {
		return err
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	utf16, err := windows.UTF16FromString(text)
	if err != nil {
		return err
	}
	h, _, err := procGlobalAlloc.Call(gmemMoveable, uintptr(len(utf16)*2))
	if h == 0 {
		return err
	}
	p, _, err := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return err
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(p)), len(utf16))
	copy(dst, utf16)
	procGlobalUnlock.Call(h)
	if ok, _, err := procSetClipboardData.Call(cfUnicodeText, h); ok == 0 {
		procGlobalFree.Call(h)
		return err
	}
	return nil // the system owns the handle now
}
