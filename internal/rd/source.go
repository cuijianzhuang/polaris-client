package rd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// VideoSource produces H.264 access units (Annex-B, one unit per
// frame) for a hosted session. Start blocks until ctx ends or
// the source fails.
type VideoSource interface {
	Start(ctx context.Context, emit func(au []byte)) error
}

// NewScreenSource returns the host screen source for this OS, or
// nil when the platform has none yet (the host then falls back
// to the placeholder source). Capture is ffmpeg-backed, like the
// other external binaries the client supervises: Windows uses
// gdigrab, Linux x11grab, macOS avfoundation with the screen
// device index probed per machine (capture needs the user's
// Screen Recording grant, without which ffmpeg fails loudly).
func NewScreenSource(dir string, logf func(format string, args ...any)) VideoSource {
	switch runtime.GOOS {
	case "windows", "linux", "darwin":
		return &FFmpegSource{Dir: dir, Logf: logf}
	}
	if logf != nil {
		logf("rd: no screen source on %s yet; sessions carry the placeholder video", runtime.GOOS)
	}
	return nil
}

// FindFFmpeg locates ffmpeg: the client's bin/ first (where the
// pinned download lands), then PATH, then the package-manager
// locations a minimal-PATH service process would miss (the same
// list the sing-box finder probes).
func FindFFmpeg(dir string) (string, error) {
	name := "ffmpeg"
	if runtime.GOOS == "windows" {
		name = "ffmpeg.exe"
	}
	cand := filepath.Join(dir, "bin", name)
	if _, err := os.Stat(cand); err == nil {
		return cand, nil
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p, nil
	}
	var dirs []string
	switch runtime.GOOS {
	case "darwin":
		dirs = []string{"/opt/homebrew/bin", "/usr/local/bin", "/opt/local/bin"}
	case "windows":
		dirs = []string{`C:\Program Files\ffmpeg\bin`}
	default:
		dirs = []string{"/usr/local/bin", "/usr/local/sbin", "/snap/bin"}
	}
	for _, d := range dirs {
		cand := filepath.Join(d, name)
		if _, err := os.Stat(cand); err == nil {
			return cand, nil
		}
	}
	return "", fmt.Errorf("ffmpeg not found: install ffmpeg or place %s in %s", name, filepath.Join(dir, "bin"))
}

// pickEncoder chooses the best H.264 encoder the ffmpeg build
// offers: hardware first (design: hard-encode preferred), then
// libx264. encoders is the output of `ffmpeg -encoders`.
func pickEncoder(encoders string) string {
	for _, enc := range []string{"h264_nvenc", "h264_qsv", "h264_amf", "h264_videotoolbox", "libx264"} {
		if strings.Contains(encoders, " "+enc+" ") || strings.Contains(encoders, " "+enc+"\n") {
			return enc
		}
	}
	return "libx264"
}

func encoderArgs(enc string) []string {
	switch enc {
	case "h264_nvenc":
		return []string{"-preset", "p1", "-tune", "ll", "-b:v", "6M", "-maxrate", "6M", "-bufsize", "12M"}
	case "h264_qsv":
		return []string{"-preset", "veryfast", "-b:v", "6M", "-maxrate", "6M", "-bufsize", "12M"}
	case "h264_amf":
		return []string{"-usage", "ultralowlatency", "-b:v", "6M", "-maxrate", "6M", "-bufsize", "12M"}
	case "h264_videotoolbox":
		// libx264's -preset/-tune are not videotoolbox options;
		// realtime is its low-latency switch. Without -b:v it
		// picks a very low default rate.
		return []string{"-realtime", "1", "-b:v", "6M", "-maxrate", "6M", "-bufsize", "12M"}
	case "libx264":
		return []string{"-preset", "ultrafast", "-tune", "zerolatency"}
	default:
		return nil
	}
}

// inputArgs builds the capture input for this OS. macOS must
// probe which avfoundation index is the screen.
func (s *FFmpegSource) inputArgs(ctx context.Context, bin string) ([]string, error) {
	switch runtime.GOOS {
	case "windows":
		return []string{"-f", "gdigrab", "-framerate", "30", "-i", "desktop"}, nil
	case "linux":
		disp := os.Getenv("DISPLAY")
		if disp == "" {
			disp = ":0"
		}
		return []string{"-f", "x11grab", "-framerate", "30", "-i", disp}, nil
	case "darwin":
		pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		out, _ := exec.CommandContext(pctx, bin, "-hide_banner", "-f", "avfoundation", "-list_devices", "true", "-i", "").CombinedOutput()
		cancel()
		idx, err := parseAVFoundationScreen(string(out))
		if err != nil {
			// Keep the device list: "no capture screen" alone
			// cannot distinguish no-permission (empty list),
			// camera-only, or an ffmpeg without avfoundation.
			return nil, fmt.Errorf("%w; avfoundation devices: %s", err, tailLines(string(out), 6))
		}
		s.logf("rd: avfoundation capture screen index %d", idx)
		return []string{"-f", "avfoundation", "-framerate", "30", "-capture_cursor", "1", "-i", fmt.Sprintf("%d:none", idx)}, nil
	}
	return nil, fmt.Errorf("no screen capture on %s", runtime.GOOS)
}

// parseAVFoundationScreen finds the device index of the first
// "Capture screen N" in `ffmpeg -list_devices` output.
func parseAVFoundationScreen(out string) (int, error) {
	for _, line := range strings.Split(out, "\n") {
		i := strings.Index(line, "] Capture screen")
		if i < 0 {
			continue
		}
		open := strings.LastIndex(line[:i], "[")
		if open < 0 {
			continue
		}
		var idx int
		if _, err := fmt.Sscanf(line[open+1:i], "%d", &idx); err == nil {
			return idx, nil
		}
	}
	return 0, fmt.Errorf("no capture screen in avfoundation device list")
}

// FFmpegSource captures the host desktop with ffmpeg and emits
// access units. One instance serves one session.
type FFmpegSource struct {
	Dir  string
	Logf func(format string, args ...any)
}

func (s *FFmpegSource) Start(ctx context.Context, emit func(au []byte)) error {
	bin, err := FindFFmpeg(s.Dir)
	if err != nil {
		// No capture kernel yet: fetch the pinned build so the
		// first session has a picture instead of a black viewer.
		s.logf("rd: ffmpeg missing, downloading pinned v%s…", FFmpegVersion)
		bin, err = EnsureFFmpeg(ctx, s.Dir)
		if err != nil {
			return err
		}
		s.logf("rd: ffmpeg ready at %s", bin)
	}
	input, err := s.inputArgs(ctx, bin)
	if err != nil {
		return err
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	out, _ := exec.CommandContext(probeCtx, bin, "-hide_banner", "-encoders").Output()
	cancel()
	enc := pickEncoder(string(out))
	args := []string{"-hide_banner", "-loglevel", "error"}
	args = append(args, input...)
	args = append(args, "-an", "-vf", "scale=w='min(1920,iw)':h=-2", "-c:v", enc)
	args = append(args, encoderArgs(enc)...)
	args = append(args, "-pix_fmt", "yuv420p", "-g", "30", "-bf", "0", "-f", "h264", "pipe:1")
	s.logf("rd: screen capture via ffmpeg (%s): %s %s", enc, bin, strings.Join(args, " "))
	// First-frame watchdog: avfoundation without the Screen
	// Recording grant (or outside the GUI session) can leave
	// ffmpeg running forever producing nothing — no error, no
	// frames, a black viewer with only the generic hint. Kill
	// it so the failure returns (with stderr) and reaches the
	// controller as a concrete reason.
	runCtx, stopRun := context.WithCancel(ctx)
	defer stopRun()
	cmd := exec.CommandContext(runCtx, bin, args...)
	// Keep ffmpeg's stderr tail: without it a permission or
	// device failure reads as a bare "exit status 1" in the log
	// and the controller just sees black.
	stderr := &tailBuffer{max: 2048}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sp := &h264Splitter{}
	buf := make([]byte, 32*1024)
	frames := 0
	firstFrame := make(chan struct{})
	var firstOnce sync.Once
	go func() {
		select {
		case <-firstFrame:
		case <-time.After(10 * time.Second):
			s.logf("rd: ffmpeg produced no frame in 10s; killing it (screen-recording permission / GUI session?)")
			stopRun()
		case <-ctx.Done():
		}
	}()
	for {
		n, rerr := stdout.Read(buf)
		if n > 0 {
			for _, au := range sp.Feed(buf[:n]) {
				if frames == 0 {
					s.logf("rd: first capture frame (%d bytes)", len(au))
					firstOnce.Do(func() { close(firstFrame) })
				}
				frames++
				emit(au)
			}
		}
		if rerr != nil {
			break
		}
	}
	for _, au := range sp.Flush() {
		emit(au)
	}
	werr := cmd.Wait()
	if ctx.Err() != nil {
		return nil // stopped on purpose
	}
	tail := strings.TrimSpace(stderr.String())
	if frames == 0 {
		hint := "ffmpeg 未产生任何画面帧"
		if runtime.GOOS == "darwin" {
			hint += "（多为缺屏幕录制权限，或抓屏进程不在用户 GUI 会话）"
		}
		if tail != "" {
			return fmt.Errorf("%s: %s", hint, tail)
		}
		return fmt.Errorf("%s", hint)
	}
	if werr != nil {
		if tail != "" {
			return fmt.Errorf("ffmpeg capture: %w: %s", werr, tail)
		}
		return fmt.Errorf("ffmpeg capture: %w", werr)
	}
	if tail != "" {
		return fmt.Errorf("ffmpeg capture ended: %s", tail)
	}
	return fmt.Errorf("ffmpeg capture ended")
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf.Write(p)
	if t.buf.Len() > t.max {
		b := t.buf.Bytes()
		t.buf.Reset()
		t.buf.Write(b[len(b)-t.max:])
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buf.String()
}

func (s *FFmpegSource) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

// tailLines keeps the last n non-empty lines, joined for an
// error message.
func tailLines(s string, n int) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	if len(lines) == 0 {
		return "(empty)"
	}
	return strings.Join(lines, " | ")
}
