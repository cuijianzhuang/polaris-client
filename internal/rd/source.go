package rd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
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

// QualityController is implemented by sources that can change
// capture quality mid-session (ffmpeg restart with new params —
// a brief picture pause, then a fresh IDR at the new tier).
type QualityController interface {
	SetQuality(tier string)
	RequestKeyframe()
}

// Quality tiers, ordered low→high. "auto" is a controller-side
// mode, not a tier: the host adapts between these by RTT.
const (
	TierSmooth   = "smooth"   // 流畅
	TierBalanced = "balanced" // 均衡
	TierClear    = "clear"    // 清晰
)

var tierOrder = []string{TierSmooth, TierBalanced, TierClear}

type tierParams struct {
	maxWidth int
	fps      int
	bitrate  string
}

func paramsForTier(tier string) tierParams {
	switch tier {
	case TierSmooth:
		return tierParams{maxWidth: 1280, fps: 15, bitrate: "900k"}
	case TierBalanced:
		return tierParams{maxWidth: 1920, fps: 30, bitrate: "3000k"}
	default: // clear, and the pre-QoS fixed behaviour
		return tierParams{maxWidth: 1920, fps: 30, bitrate: "6M"}
	}
}

func validTier(tier string) bool {
	for _, t := range tierOrder {
		if t == tier {
			return true
		}
	}
	return false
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
	case "windows":
		// Native DXGI capture first, ffmpeg gdigrab fallback
		// inside the same session (docs/native-capture.md).
		return &NativeSource{Dir: dir, Logf: logf}
	case "linux", "darwin":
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

func encoderArgs(enc, bitrate string) []string {
	rate := []string{"-b:v", bitrate, "-maxrate", bitrate, "-bufsize", bitrate}
	switch enc {
	case "h264_nvenc":
		return append([]string{"-preset", "p1", "-tune", "ll"}, rate...)
	case "h264_qsv":
		return append([]string{"-preset", "veryfast"}, rate...)
	case "h264_amf":
		return append([]string{"-usage", "ultralowlatency"}, rate...)
	case "h264_videotoolbox":
		// libx264's -preset/-tune are not videotoolbox options;
		// realtime is its low-latency switch. Without -b:v it
		// picks a very low default rate.
		return append([]string{"-realtime", "1"}, rate...)
	case "libx264":
		return append([]string{"-preset", "ultrafast", "-tune", "zerolatency"}, rate...)
	default:
		return nil
	}
}

// inputArgs builds the capture input for this OS. macOS must
// probe which avfoundation index is the screen.
func (s *FFmpegSource) inputArgs(ctx context.Context, bin string, fps int) ([]string, error) {
	fr := fmt.Sprintf("%d", fps)
	switch runtime.GOOS {
	case "windows":
		args := []string{"-f", "gdigrab", "-framerate", fr}
		if d, ok := findDisplay(ListDisplays(s.Dir), s.currentDisplay()); ok && d.Width > 0 {
			args = append(args, "-offset_x", fmt.Sprintf("%d", d.X),
				"-offset_y", fmt.Sprintf("%d", d.Y),
				"-video_size", fmt.Sprintf("%dx%d", d.Width, d.Height))
		}
		return append(args, "-i", "desktop"), nil
	case "linux":
		disp := os.Getenv("DISPLAY")
		if disp == "" {
			disp = ":0"
		}
		args := []string{"-f", "x11grab", "-framerate", fr}
		if d, ok := findDisplay(ListDisplays(s.Dir), s.currentDisplay()); ok && d.Width > 0 {
			args = append(args, "-video_size", fmt.Sprintf("%dx%d", d.Width, d.Height))
			disp = fmt.Sprintf("%s+%d,%d", disp, d.X, d.Y)
		}
		return append(args, "-i", disp), nil
	case "darwin":
		pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		out, _ := exec.CommandContext(pctx, bin, "-hide_banner", "-f", "avfoundation", "-list_devices", "true", "-i", "").CombinedOutput()
		cancel()
		idx, err := parseAVFoundationScreen(string(out))
		if chosen := s.currentDisplay(); chosen != "" {
			if n, cerr := strconv.Atoi(chosen); cerr == nil {
				idx, err = n, nil
			}
		}
		if err != nil {
			// Keep the device list: "no capture screen" alone
			// cannot distinguish no-permission (empty list),
			// camera-only, or an ffmpeg without avfoundation.
			return nil, fmt.Errorf("%w; avfoundation devices: %s", err, tailLines(string(out), 6))
		}
		s.logf("rd: avfoundation capture screen index %d", idx)
		return []string{"-f", "avfoundation", "-framerate", fr, "-capture_cursor", "1", "-i", fmt.Sprintf("%d:none", idx)}, nil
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
// access units. One instance serves one session. Quality changes
// restart ffmpeg with new parameters (brief pause, fresh IDR);
// that is the only lever an external encoder offers, so the
// auto-adapter moves slowly (see transport.go).
// SecureDesktop: in-process capture runs in the session that can
// observe the input desktop directly.
func (s *FFmpegSource) SecureDesktop() bool { return SecureDesktopActive() }

type FFmpegSource struct {
	Dir  string
	Logf func(format string, args ...any)

	mu             sync.Mutex
	tier           string
	display        string
	restartPending bool
	cancelRun      context.CancelFunc
}

// SetQuality switches tier (restarting capture); same-tier and
// unknown tiers are no-ops.
func (s *FFmpegSource) SetQuality(tier string) {
	if !validTier(tier) {
		return
	}
	s.mu.Lock()
	if s.tier == tier {
		s.mu.Unlock()
		return
	}
	s.tier = tier
	s.restartPending = true
	cancel := s.cancelRun
	s.mu.Unlock()
	s.logf("rd: capture quality -> %s (restarting ffmpeg)", tier)
	if cancel != nil {
		cancel()
	}
}

// RequestKeyframe restarts capture at the current tier so the
// decoder gets a fresh IDR (freeze recovery).
func (s *FFmpegSource) RequestKeyframe() {
	s.mu.Lock()
	s.restartPending = true
	cancel := s.cancelRun
	s.mu.Unlock()
	s.logf("rd: keyframe requested (restarting ffmpeg)")
	if cancel != nil {
		cancel()
	}
}

func (s *FFmpegSource) currentTier() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tier == "" {
		return TierClear
	}
	return s.tier
}

func (s *FFmpegSource) Start(ctx context.Context, emit func(au []byte)) error {
	for {
		err := s.runOnce(ctx, emit)
		if ctx.Err() != nil {
			return nil
		}
		s.mu.Lock()
		pending := s.restartPending
		s.restartPending = false
		s.mu.Unlock()
		if pending {
			continue
		}
		return err
	}
}

func (s *FFmpegSource) runOnce(ctx context.Context, emit func(au []byte)) error {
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
	tier := s.currentTier()
	tp := paramsForTier(tier)
	input, err := s.inputArgs(ctx, bin, tp.fps)
	if err != nil {
		return err
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	out, _ := exec.CommandContext(probeCtx, bin, "-hide_banner", "-encoders").Output()
	cancel()
	enc := pickEncoder(string(out))
	args := []string{"-hide_banner", "-loglevel", "error"}
	args = append(args, input...)
	args = append(args, "-an", "-vf", fmt.Sprintf("scale=w='min(%d,iw)':h=-2", tp.maxWidth), "-c:v", enc)
	args = append(args, encoderArgs(enc, tp.bitrate)...)
	args = append(args, "-pix_fmt", "yuv420p", "-g", fmt.Sprintf("%d", tp.fps), "-bf", "0", "-f", "h264", "pipe:1")
	s.logf("rd: screen capture via ffmpeg (%s, tier %s): %s %s", enc, tier, bin, strings.Join(args, " "))
	// First-frame watchdog: avfoundation without the Screen
	// Recording grant (or outside the GUI session) can leave
	// ffmpeg running forever producing nothing — no error, no
	// frames, a black viewer with only the generic hint. Kill
	// it so the failure returns (with stderr) and reaches the
	// controller as a concrete reason.
	runCtx, stopRun := context.WithCancel(ctx)
	defer stopRun()
	s.mu.Lock()
	s.cancelRun = stopRun
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.cancelRun = nil
		s.mu.Unlock()
	}()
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
