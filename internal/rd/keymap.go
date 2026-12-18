package rd

import (
	"fmt"
	"strings"
	"unicode"
)

// Key names and combos from the input protocol, resolved to
// platform-neutral strokes. The Windows injector turns these
// into SendInput events; keeping the table here makes it
// testable on any OS.

type keyStroke struct {
	Ctrl, Alt, Shift, Win bool
	VK                    uint16 // virtual-key code, when Rune == 0
	Rune                  rune   // character to type as unicode input
}

var namedKeys = map[string]uint16{
	"enter": 0x0D, "return": 0x0D, "esc": 0x1B, "escape": 0x1B,
	"tab": 0x09, "space": 0x20, "backspace": 0x08, "delete": 0x2E,
	"del": 0x2E, "insert": 0x2D, "home": 0x24, "end": 0x23,
	"pageup": 0x21, "pagedown": 0x22, "up": 0x26, "down": 0x28,
	"left": 0x25, "right": 0x27, "capslock": 0x14, "printscreen": 0x2C,
	"ctrl": 0x11, "control": 0x11, "alt": 0x12, "shift": 0x10,
	"win": 0x5B, "meta": 0x5B, "cmd": 0x5B,
}

var punctKeys = map[rune]uint16{
	'-': 0xBD, '=': 0xBB, ',': 0xBC, '.': 0xBE, '/': 0xBF,
	';': 0xBA, '\'': 0xDE, '[': 0xDB, ']': 0xDD, '\\': 0xDC, '`': 0xC0,
}

// parseKey resolves a key event payload: a named key ("enter"),
// a combo ("ctrl+c", "ctrl+shift+esc"), a single character
// ("a", "A", "5", "/"), or a longer string, which is typed as
// unicode runes.
func parseKey(name string) ([]keyStroke, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("empty key")
	}
	if strings.Contains(name, "+") {
		parts := strings.Split(name, "+")
		var st keyStroke
		for _, p := range parts[:len(parts)-1] {
			switch strings.ToLower(strings.TrimSpace(p)) {
			case "ctrl", "control":
				st.Ctrl = true
			case "alt":
				st.Alt = true
			case "shift":
				st.Shift = true
			case "win", "meta", "cmd":
				st.Win = true
			default:
				return nil, fmt.Errorf("unknown modifier %q", p)
			}
		}
		last := strings.TrimSpace(parts[len(parts)-1])
		one, err := singleKey(last)
		if err != nil {
			return nil, err
		}
		one.Ctrl = st.Ctrl || one.Ctrl
		one.Alt = st.Alt || one.Alt
		one.Shift = st.Shift || one.Shift
		one.Win = st.Win || one.Win
		return []keyStroke{one}, nil
	}
	if one, err := singleKey(name); err == nil {
		return []keyStroke{one}, nil
	}
	// Fall back to typing the string rune by rune.
	var out []keyStroke
	for _, r := range name {
		out = append(out, keyStroke{Rune: r})
	}
	return out, nil
}

func singleKey(name string) (keyStroke, error) {
	if vk, ok := namedKeys[strings.ToLower(name)]; ok {
		return keyStroke{VK: vk}, nil
	}
	if strings.HasPrefix(strings.ToLower(name), "f") && len(name) <= 3 {
		var n int
		if _, err := fmt.Sscanf(strings.ToLower(name), "f%d", &n); err == nil && n >= 1 && n <= 12 {
			return keyStroke{VK: uint16(0x70 + n - 1)}, nil
		}
	}
	runes := []rune(name)
	if len(runes) != 1 {
		return keyStroke{}, fmt.Errorf("unknown key %q", name)
	}
	r := runes[0]
	switch {
	case r >= 'a' && r <= 'z':
		return keyStroke{VK: uint16(unicode.ToUpper(r))}, nil
	case r >= 'A' && r <= 'Z':
		return keyStroke{VK: uint16(r), Shift: true}, nil
	case r >= '0' && r <= '9':
		return keyStroke{VK: uint16(r)}, nil
	}
	if vk, ok := punctKeys[r]; ok {
		return keyStroke{VK: vk}, nil
	}
	return keyStroke{Rune: r}, nil
}
