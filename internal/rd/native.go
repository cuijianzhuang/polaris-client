package rd

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Native capture (docs/native-capture.md): OS-native frame
// capture (DXGI on Windows, ScreenCaptureKit planned on macOS)
// feeding the existing ffmpeg encoder over a rawvideo pipe.
// Any native failure falls back to the ffmpeg capture source
// inside the same session.

type rawCapture interface {
	Size() (w, h int)
	// Next returns one BGRA frame (w*h*4). unchanged=true means
	// the picture did not change; the caller reuses the last
	// frame to keep the encoder's constant frame rate fed.
	Next(ctx context.Context) (frame []byte, unchanged bool, err error)
	Close()
}

func (s *NativeSource) SecureDesktop() bool { return SecureDesktopActive() }

type NativeSource struct {
	Dir  string
	Logf func(format string, args ...any)

	mu             sync.Mutex
	tier           string
	display        string
	restartPending bool
	cancelRun      context.CancelFunc
	fallback       *FFmpegSource // set while delegated
}

func (s *NativeSource) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

func (s *NativeSource) Displays() []Display { return ListDisplays(s.Dir) }

func (s *NativeSource) SetQuality(tier string) {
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
	cancel, fb := s.cancelRun, s.fallback
	s.mu.Unlock()
	if fb != nil {
		fb.SetQuality(tier)
		return
	}
	if cancel != nil {
		cancel()
	}
}

func (s *NativeSource) RequestKeyframe() {
	s.mu.Lock()
	s.restartPending = true
	cancel, fb := s.cancelRun, s.fallback
	s.mu.Unlock()
	if fb != nil {
		fb.RequestKeyframe()
		return
	}
	if cancel != nil {
		cancel()
	}
}

func (s *NativeSource) SetDisplay(id string) {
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
	cancel, fb := s.cancelRun, s.fallback
	s.mu.Unlock()
	if fb != nil {
		fb.SetDisplay(id)
		return
	}
	if cancel != nil {
		cancel()
	}
}

func (s *NativeSource) Start(ctx context.Context, emit func(au []byte)) error {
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
			if err != nil {
				// Capture-error restart: brief pause so a
				// persistently failing device cannot spin.
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(500 * time.Millisecond):
				}
			}
			continue
		}
		return err
	}
}

func (s *NativeSource) runOnce(ctx context.Context, emit func(au []byte)) error {
	s.mu.Lock()
	tier, display := s.tier, s.display
	s.mu.Unlock()
	tp := paramsForTier(tier)
	dispIdx := 0
	if n, err := strconv.Atoi(display); err == nil {
		dispIdx = n
	}
	cap, err := newRawCapture(dispIdx)
	if err != nil {
		s.logf("rd: native capture unavailable (%v); falling back to ffmpeg capture", err)
		fb := &FFmpegSource{Dir: s.Dir, Logf: s.Logf}
		fb.tier, fb.display = tier, display
		s.mu.Lock()
		s.fallback = fb
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			s.fallback = nil
			s.mu.Unlock()
		}()
		return fb.Start(ctx, emit)
	}
	defer cap.Close()
	w, h := cap.Size()
	bin, err := FindFFmpeg(s.Dir)
	if err != nil {
		bin, err = EnsureFFmpeg(ctx, s.Dir)
		if err != nil {
			return err
		}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	out, _ := exec.CommandContext(probeCtx, bin, "-hide_banner", "-encoders").Output()
	cancel()
	enc := pickEncoder(string(out))
	args := []string{"-hide_banner", "-loglevel", "error",
		"-f", "rawvideo", "-pix_fmt", "bgra",
		"-s", fmt.Sprintf("%dx%d", w, h), "-r", fmt.Sprintf("%d", tp.fps),
		"-i", "pipe:0",
		"-an", "-vf", fmt.Sprintf("scale=w='min(%d,iw)':h=-2", tp.maxWidth),
		"-c:v", enc}
	args = append(args, encoderArgs(enc, tp.bitrate)...)
	args = append(args, "-pix_fmt", "yuv420p", "-g", fmt.Sprintf("%d", tp.fps), "-bf", "0", "-f", "h264", "pipe:1")
	s.logf("rd: native capture %dx%d via ffmpeg encode (%s, tier %s)", w, h, enc, tier)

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
	stderr := &tailBuffer{max: 2048}
	cmd.Stderr = stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// Frame pump: constant-rate raw frames into the encoder;
	// unchanged pictures reuse the last frame.
	pumpErr := make(chan error, 1)
	go func() {
		tick := time.NewTicker(time.Second / time.Duration(tp.fps))
		defer tick.Stop()
		var last []byte
		for {
			select {
			case <-runCtx.Done():
				_ = stdin.Close()
				pumpErr <- nil
				return
			case <-tick.C:
			}
			frame, unchanged, err := cap.Next(runCtx)
			if err != nil {
				_ = stdin.Close()
				pumpErr <- err
				return
			}
			if !unchanged && frame != nil {
				last = frame
			}
			if last == nil {
				continue
			}
			if _, err := stdin.Write(last); err != nil {
				pumpErr <- nil // encoder went away; stdout side reports
				return
			}
		}
	}()
	sp := &h264Splitter{}
	buf := make([]byte, 32*1024)
	frames := 0
	for {
		n, rerr := stdout.Read(buf)
		if n > 0 {
			for _, au := range sp.Feed(buf[:n]) {
				if frames == 0 {
					s.logf("rd: first native capture frame (%d bytes)", len(au))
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
	stopRun()
	_ = cmd.Wait()
	if ctx.Err() != nil {
		return nil
	}
	if err := <-pumpErr; err != nil {
		// Capture died mid-session (access lost, display
		// change): restart the round, which re-probes native
		// and falls back to ffmpeg if it stays broken.
		s.logf("rd: native capture error: %v (restarting capture round)", err)
		s.mu.Lock()
		s.restartPending = true
		s.mu.Unlock()
		return err
	}
	tail := strings.TrimSpace(stderr.String())
	if tail != "" {
		return fmt.Errorf("ffmpeg encode: %s", tail)
	}
	return fmt.Errorf("ffmpeg encode ended")
}
