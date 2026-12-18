package rd

import (
	"fmt"
	"strings"
	"unicode"
)

// macOS (Carbon) key codes for the same key names the Windows
// table serves. Kept tag-free so the mapping is testable on any
// OS; injector_darwin.go consumes it.

type macStroke struct {
	keyMods
	Code uint16 // CGKeyCode, when Rune == 0
	Rune rune
}

var macNamedKeys = map[string]uint16{
	"enter": 36, "return": 36, "esc": 53, "escape": 53,
	"tab": 48, "space": 49, "backspace": 51, "delete": 117, "del": 117,
	"insert": 114, "home": 115, "end": 119, "pageup": 116, "pagedown": 121,
	"up": 126, "down": 125, "left": 123, "right": 124,
	"capslock": 57, "ctrl": 59, "control": 59, "alt": 58, "shift": 56,
	"win": 55, "meta": 55, "cmd": 55,
}

var macCharKeys = map[rune]uint16{
	'a': 0, 's': 1, 'd': 2, 'f': 3, 'h': 4, 'g': 5, 'z': 6, 'x': 7,
	'c': 8, 'v': 9, 'b': 11, 'q': 12, 'w': 13, 'e': 14, 'r': 15,
	'y': 16, 't': 17, '1': 18, '2': 19, '3': 20, '4': 21, '6': 22,
	'5': 23, '=': 24, '9': 25, '7': 26, '-': 27, '8': 28, '0': 29,
	']': 30, 'o': 31, 'u': 32, '[': 33, 'i': 34, 'p': 35, 'l': 37,
	'j': 38, '\'': 39, 'k': 40, ';': 41, '\\': 42, ',': 43, '/': 44,
	'n': 45, 'm': 46, '.': 47, '`': 50,
}

var macFKeys = map[string]uint16{
	"f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97,
	"f7": 98, "f8": 100, "f9": 101, "f10": 109, "f11": 103, "f12": 111,
}

// parseMacKey mirrors parseKey with macOS key codes.
func parseMacKey(name string) ([]macStroke, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("empty key")
	}
	if strings.Contains(name, "+") {
		mods, last, err := splitCombo(name)
		if err != nil {
			return nil, err
		}
		one, err := singleMacKey(last)
		if err != nil {
			return nil, err
		}
		one.Ctrl = mods.Ctrl || one.Ctrl
		one.Alt = mods.Alt || one.Alt
		one.Shift = mods.Shift || one.Shift
		one.Win = mods.Win || one.Win
		return []macStroke{one}, nil
	}
	if one, err := singleMacKey(name); err == nil {
		return []macStroke{one}, nil
	}
	var out []macStroke
	for _, r := range name {
		out = append(out, macStroke{Rune: r})
	}
	return out, nil
}

func singleMacKey(name string) (macStroke, error) {
	lower := strings.ToLower(name)
	if code, ok := macNamedKeys[lower]; ok {
		return macStroke{Code: code}, nil
	}
	if code, ok := macFKeys[lower]; ok {
		return macStroke{Code: code}, nil
	}
	runes := []rune(name)
	if len(runes) != 1 {
		return macStroke{}, fmt.Errorf("unknown key %q", name)
	}
	r := runes[0]
	if code, ok := macCharKeys[unicode.ToLower(r)]; ok {
		st := macStroke{Code: code}
		if unicode.IsUpper(r) {
			st.Shift = true
		}
		return st, nil
	}
	return macStroke{Rune: r}, nil
}
