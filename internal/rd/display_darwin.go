//go:build darwin

package rd

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// ListDisplays enumerates avfoundation capture screens. Sizes
// are unknown from the device list (0 = native); origins are
// unknown too, so mouse injection on secondary macOS displays
// assumes the frame origin — a known v1 limit, the picture
// itself is correct per display.
func ListDisplays(dir string) []Display {
	bin, err := FindFFmpeg(dir)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, bin, "-hide_banner", "-f", "avfoundation",
		"-list_devices", "true", "-i", "").CombinedOutput()
	var list []Display
	for _, line := range strings.Split(string(out), "\n") {
		i := strings.Index(line, "] Capture screen")
		if i < 0 {
			continue
		}
		open := strings.LastIndex(line[:i], "[")
		if open < 0 {
			continue
		}
		idx, err := strconv.Atoi(line[open+1 : i])
		if err != nil {
			continue
		}
		list = append(list, Display{
			ID:      strconv.Itoa(idx),
			Name:    displayName(len(list), len(list) == 0),
			Primary: len(list) == 0,
		})
	}
	return list
}
