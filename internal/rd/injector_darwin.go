//go:build darwin

package rd

import (
	"os/exec"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
)

// macOS input injection via CoreGraphics CGEvent, loaded with
// purego (no cgo, so the cross-built binary keeps working).
// Posting events needs the Accessibility permission and screen
// capture needs Screen Recording — both are the user's grant in
// System Settings; without them the OS silently drops events,
// which the host log calls out once.

type cgPoint struct{ X, Y float64 }

var (
	cgOnce  sync.Once
	cgErr   error
	cgMouse func(source uintptr, typ uint32, point cgPoint, button uint32) uintptr
	cgKey   func(source uintptr, keycode uint16, down bool) uintptr
	cgPost  func(tap uint32, event uintptr)
	cgFlags func(event uintptr, flags uint64)
	cgUni   func(event uintptr, length uintptr, chars *uint16)
	cgRel   func(cf uintptr)
)

const (
	cgHIDTap = 0

	evLeftDown  = 1
	evLeftUp    = 2
	evRightDown = 3
	evRightUp   = 4
	evMoved     = 5
	evOtherDown = 25
	evOtherUp   = 26

	btnLeft   = 0
	btnRight  = 1
	btnCenter = 2

	flagCmd   = 0x100000
	flagShift = 0x20000
	flagCtrl  = 0x40000
	flagAlt   = 0x80000
)

func cgLoad() error {
	cgOnce.Do(func() {
		h, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			cgErr = err
			return
		}
		purego.RegisterLibFunc(&cgMouse, h, "CGEventCreateMouseEvent")
		purego.RegisterLibFunc(&cgKey, h, "CGEventCreateKeyboardEvent")
		purego.RegisterLibFunc(&cgPost, h, "CGEventPost")
		purego.RegisterLibFunc(&cgFlags, h, "CGEventSetFlags")
		purego.RegisterLibFunc(&cgUni, h, "CGEventKeyboardSetUnicodeString")
		purego.RegisterLibFunc(&cgRel, h, "CFRelease")
	})
	return cgErr
}

type macInjector struct {
	logf   func(format string, args ...any)
	warned bool
}

func osInjector(logf func(format string, args ...any)) Injector {
	return &macInjector{logf: logf}
}

func (m *macInjector) log(format string, args ...any) {
	if m.logf != nil {
		m.logf(format, args...)
	}
}

func (m *macInjector) Apply(ev InputEvent) {
	if err := cgLoad(); err != nil {
		if !m.warned {
			m.warned = true
			m.log("rd inject: CoreGraphics unavailable (%v); events logged only", err)
		}
		m.log("rd input: %+v", ev)
		return
	}
	switch ev.Type {
	case "mouse":
		m.mouse(ev)
	case "key":
		strokes, err := parseMacKey(ev.Key)
		if err != nil {
			m.log("rd inject key %q: %v", ev.Key, err)
			return
		}
		for _, st := range strokes {
			m.stroke(st)
		}
	case "clipboard":
		cmd := exec.Command("pbcopy")
		cmd.Stdin = strings.NewReader(ev.Text)
		if err := cmd.Run(); err != nil {
			m.log("rd inject clipboard: %v", err)
		}
	}
}

func (m *macInjector) post(ev uintptr) {
	if ev != 0 {
		cgPost(cgHIDTap, ev)
		cgRel(ev)
	}
}

func (m *macInjector) mouse(ev InputEvent) {
	pt := cgPoint{X: float64(ev.X), Y: float64(ev.Y)}
	m.post(cgMouse(0, evMoved, pt, btnLeft))
	if ev.Button == "" {
		return
	}
	var down, up, btn uint32
	switch ev.Button {
	case "right":
		down, up, btn = evRightDown, evRightUp, btnRight
	case "middle":
		down, up, btn = evOtherDown, evOtherUp, btnCenter
	default:
		down, up, btn = evLeftDown, evLeftUp, btnLeft
	}
	typ := up
	if ev.Down {
		typ = down
	}
	m.post(cgMouse(0, typ, pt, btn))
}

func (m *macInjector) stroke(st macStroke) {
	var flags uint64
	if st.Ctrl {
		flags |= flagCtrl
	}
	if st.Alt {
		flags |= flagAlt
	}
	if st.Shift {
		flags |= flagShift
	}
	if st.Win {
		flags |= flagCmd
	}
	press := func(down bool) uintptr {
		ev := cgKey(0, st.Code, down)
		if ev == 0 {
			return 0
		}
		if flags != 0 {
			cgFlags(ev, flags)
		}
		if st.Rune != 0 {
			u := []uint16{uint16(st.Rune)}
			cgUni(ev, 1, &u[0])
		}
		return ev
	}
	m.post(press(true))
	m.post(press(false))
}
