//go:build linux

package rd

import (
	"os/exec"
	"regexp"
	"strconv"
)

// xrandr --listmonitors lines:
//
//	0: +*DP-1 2560/597x1440/336+0+0  DP-1
var xrandrMonitor = regexp.MustCompile(`^\s*\d+:\s+\+(\*)?\S+\s+(\d+)/\d+x(\d+)/\d+\+(\d+)\+(\d+)`)

// ListDisplays enumerates X11 monitors via xrandr.
func ListDisplays(dir string) []Display {
	out, err := exec.Command("xrandr", "--listmonitors").Output()
	if err != nil {
		return nil
	}
	var list []Display
	for _, line := range splitLines(string(out)) {
		m := xrandrMonitor.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		w, _ := strconv.Atoi(m[2])
		h, _ := strconv.Atoi(m[3])
		x, _ := strconv.Atoi(m[4])
		y, _ := strconv.Atoi(m[5])
		primary := m[1] == "*"
		list = append(list, Display{
			ID:      strconv.Itoa(len(list)),
			Name:    displayName(len(list), primary),
			Width:   w,
			Height:  h,
			X:       x,
			Y:       y,
			Primary: primary,
		})
	}
	return list
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}
