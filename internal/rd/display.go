package rd

import "fmt"

// Display is one host monitor the controller can pick. X/Y are
// the monitor's origin in global desktop coordinates; mouse
// events arrive in captured-frame coordinates and the host adds
// the origin before injecting.
type Display struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Primary bool   `json:"primary,omitempty"`
}

// DisplayController is implemented by sources that can switch
// the captured monitor mid-session (ffmpeg restart, like a
// quality change).
type DisplayController interface {
	SetDisplay(id string)
	Displays() []Display
}

func (s *FFmpegSource) Displays() []Display {
	return ListDisplays(s.Dir)
}

// SetDisplay switches the captured monitor (restarting capture);
// empty or same ID is a no-op.
func (s *FFmpegSource) SetDisplay(id string) {
	if id == "" {
		return
	}
	s.mu.Lock()
	if s.display == id {
		s.mu.Unlock()
		return
	}
	s.display = id
	s.restartPending = true
	cancel := s.cancelRun
	s.mu.Unlock()
	s.logf("rd: capture display -> %s (restarting ffmpeg)", id)
	if cancel != nil {
		cancel()
	}
}

func (s *FFmpegSource) currentDisplay() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.display
}

func findDisplay(list []Display, id string) (Display, bool) {
	for _, d := range list {
		if d.ID == id {
			return d, true
		}
	}
	return Display{}, false
}

func displayName(i int, primary bool) string {
	name := fmt.Sprintf("屏幕 %d", i+1)
	if primary {
		name += "（主）"
	}
	return name
}
