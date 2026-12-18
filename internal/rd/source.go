package rd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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
// gdigrab, Linux x11grab. macOS avfoundation needs a per-machine
// device index and a screen-recording grant, so it stays
// unimplemented rather than silently wrong.
func NewScreenSource(dir string, logf func(format string, args ...any)) VideoSource {
	switch runtime.GOOS {
	case "windows", "linux":
		return &FFmpegSource{Dir: dir, Logf: logf}
	}
	if logf != nil {
		logf("rd: no screen source on %s yet; sessions carry the placeholder video", runtime.GOOS)
	}
	return nil
}

// FindFFmpeg locates ffmpeg: the client's bin/ first (where the
// installers may drop it), then PATH.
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
	return "", fmt.Errorf("ffmpeg not found: install ffmpeg or place %s in %s", name, filepath.Join(dir, "bin"))
}

// pickEncoder chooses the best H.264 encoder the ffmpeg build
// offers: hardware first (design: hard-encode preferred), then
// libx264. encoders is the output of `ffmpeg -encoders`.
func pickEncoder(encoders string) string {
	for _, enc := range []string{"h264_nvenc", "h264_qsv", "h264_amf", "libx264"} {
		if strings.Contains(encoders, " "+enc+" ") || strings.Contains(encoders, " "+enc+"\n") {
			return enc
		}
	}
	return "libx264"
}

func encoderArgs(enc string) []string {
	switch enc {
	case "h264_nvenc":
		return []string{"-preset", "p1", "-tune", "ll"}
	case "h264_qsv":
		return []string{"-preset", "veryfast"}
	case "h264_amf":
		return []string{"-usage", "ultralowlatency"}
	default: // libx264
		return []string{"-preset", "ultrafast", "-tune", "zerolatency"}
	}
}

func captureArgs() ([]string, error) {
	switch runtime.GOOS {
	case "windows":
		return []string{"-f", "gdigrab", "-framerate", "30", "-i", "desktop"}, nil
	case "linux":
		disp := os.Getenv("DISPLAY")
		if disp == "" {
			disp = ":0"
		}
		return []string{"-f", "x11grab", "-framerate", "30", "-i", disp}, nil
	}
	return nil, fmt.Errorf("no screen capture on %s", runtime.GOOS)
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
		return err
	}
	input, err := captureArgs()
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
	s.logf("rd: screen capture via ffmpeg (%s)", enc)
	cmd := exec.CommandContext(ctx, bin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sp := &h264Splitter{}
	buf := make([]byte, 32*1024)
	for {
		n, rerr := stdout.Read(buf)
		if n > 0 {
			for _, au := range sp.Feed(buf[:n]) {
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
	if werr != nil {
		return fmt.Errorf("ffmpeg capture: %w", werr)
	}
	return fmt.Errorf("ffmpeg capture ended")
}

func (s *FFmpegSource) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}
