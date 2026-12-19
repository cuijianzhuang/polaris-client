package rd

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// FFmpegVersion is the pinned capture-kernel build. Remote
// desktop capture is ffmpeg-backed (gdigrab / x11grab /
// avfoundation); without a provisioned binary the host session
// connects but carries no picture, so ffmpeg is managed like the
// other kernels: pinned download, digest-verified, into bin/.
const FFmpegVersion = "8.1.4"

// Pinned BtbN static builds (autobuild-2026-12-18-12-47);
// hashes from that release's official checksums.sha256.
var ffmpegAssets = map[string][2]string{
	"windows/amd64": {"https://github.com/BtbN/FFmpeg-Builds/releases/download/autobuild-2026-12-18-12-47/ffmpeg-n8.1.4-43-gfc652537fd-win64-gpl-8.1.zip", "f7127b252fbcc3459b98633a28f674afd6ba5501ce30e16e3cedb47890dabc30"},
	"windows/arm64": {"https://github.com/BtbN/FFmpeg-Builds/releases/download/autobuild-2026-12-18-12-47/ffmpeg-n8.1.4-43-gfc652537fd-winarm64-gpl-8.1.zip", "d4625601ed67b10d149ed6bb86d82d6ceb616d27ae2830fd6af3e952222d9e83"},
	"linux/amd64":   {"https://github.com/BtbN/FFmpeg-Builds/releases/download/autobuild-2026-12-18-12-47/ffmpeg-n8.1.4-43-gfc652537fd-linux64-gpl-8.1.tar.xz", "268c09feb9b8ce794f5d4321a8623de1859f8ab1547a0bdeb70673a080654c6a"},
	"linux/arm64":   {"https://github.com/BtbN/FFmpeg-Builds/releases/download/autobuild-2026-12-18-12-47/ffmpeg-n8.1.4-43-gfc652537fd-linuxarm64-gpl-8.1.tar.xz", "f36fede0cdd6c5cd08db0f30fa1c833bf188fa15ee8d1b2da3572de0af6c432c"},
}

// EnsureFFmpeg returns a usable ffmpeg path, downloading the
// pinned build into <dir>/bin when none is found. macOS has no
// pinned static build here (the app installs via Homebrew as the
// user; the daemon must not), so it returns guidance instead.
func EnsureFFmpeg(ctx context.Context, dir string) (string, error) {
	if p, err := FindFFmpeg(dir); err == nil {
		return p, nil
	}
	asset, ok := ffmpegAssets[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		if runtime.GOOS == "darwin" {
			return "", fmt.Errorf("ffmpeg 未安装：请在客户端设置页一键安装（Homebrew），或手动 brew install ffmpeg")
		}
		return "", fmt.Errorf("没有适用于 %s/%s 的 ffmpeg 钉版构建，请手动安装 ffmpeg", runtime.GOOS, runtime.GOARCH)
	}
	archive, err := downloadVerified(ctx, asset[0], asset[1])
	if err != nil {
		return "", err
	}
	defer os.Remove(archive)
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", err
	}
	_ = os.Chmod(binDir, 0o755)
	name := "ffmpeg"
	if runtime.GOOS == "windows" {
		name = "ffmpeg.exe"
	}
	dst := filepath.Join(binDir, name)
	if strings.HasSuffix(asset[0], ".zip") {
		err = extractZipMember(archive, "bin/"+name, dst)
	} else {
		err = extractTarMember(ctx, archive, "bin/"+name, dst)
	}
	if err != nil {
		return "", err
	}
	if err := os.Chmod(dst, 0o755); err != nil {
		return "", err
	}
	return dst, nil
}

func downloadVerified(ctx context.Context, url, wantSHA string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "polaris-client")
	cli := &http.Client{Timeout: 10 * time.Minute}
	resp, err := cli.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载 ffmpeg: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("下载 ffmpeg: %s", resp.Status)
	}
	f, err := os.CreateTemp("", "ffmpeg-*")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 512<<20)); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", fmt.Errorf("下载 ffmpeg: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != wantSHA {
		os.Remove(f.Name())
		return "", fmt.Errorf("ffmpeg 摘要校验失败（期望 %s，实际 %s）", wantSHA[:12], got[:12])
	}
	return f.Name(), nil
}

// extractZipMember pulls the first zip entry whose path ends with
// suffix (the BtbN layout is <build>/bin/ffmpeg.exe).
func extractZipMember(archive, suffix, dst string) error {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, f := range r.File {
		if !strings.HasSuffix(filepath.ToSlash(f.Name), "/"+suffix) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		defer rc.Close()
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, io.LimitReader(rc, 512<<20)); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	}
	return fmt.Errorf("ffmpeg 包里没找到 %s", suffix)
}

// extractTarMember unpacks a .tar.xz via the system tar (Go's
// stdlib has no xz) and copies out the member ending with suffix.
func extractTarMember(ctx context.Context, archive, suffix, dst string) error {
	tmp, err := os.MkdirTemp("", "ffmpeg-extract-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	tarBin := "tar"
	for _, cand := range []string{"/usr/bin/tar", "/bin/tar"} {
		if _, err := os.Stat(cand); err == nil {
			tarBin = cand
			break
		}
	}
	// Extract only the ffmpeg member: the full build tree is
	// several hundred MB of docs and sibling binaries.
	cmd := exec.CommandContext(ctx, tarBin, "-xJf", archive, "-C", tmp, "--wildcards", "*/"+suffix)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 500 {
			msg = msg[len(msg)-500:]
		}
		return fmt.Errorf("解压 ffmpeg: %v: %s", err, msg)
	}
	var found string
	_ = filepath.Walk(tmp, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(filepath.ToSlash(p), "/"+suffix) {
			found = p
		}
		return nil
	})
	if found == "" {
		return fmt.Errorf("ffmpeg 包里没找到 %s", suffix)
	}
	in, err := os.Open(found)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
