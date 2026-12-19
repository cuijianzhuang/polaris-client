//go:build linux

package rd

import "testing"

func TestXrandrMonitorParse(t *testing.T) {
	line := " 0: +*DP-1 2560/597x1440/336+0+0  DP-1"
	m := xrandrMonitor.FindStringSubmatch(line)
	if m == nil || m[1] != "*" || m[2] != "2560" || m[3] != "1440" {
		t.Fatalf("bad parse: %v", m)
	}
	line2 := " 1: +HDMI-1 1920/527x1080/296+2560+0  HDMI-1"
	m2 := xrandrMonitor.FindStringSubmatch(line2)
	if m2 == nil || m2[4] != "2560" {
		t.Fatalf("bad parse2: %v", m2)
	}
}
