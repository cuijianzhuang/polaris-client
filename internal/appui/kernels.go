package appui

import (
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
	"runtime/debug"
	"strings"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/ovpn"
	"github.com/cuijianzhuang/polaris-client/internal/proxy"
	"github.com/cuijianzhuang/polaris-client/internal/rd"
)

// KernelInfo is one data-plane kernel's install state, shown on
// the settings page so "which kernel, which version, where from"
// is never a guessing game.
type KernelInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Status  string `json:"status"` // installed | builtin | missing
	Detail  string `json:"detail"`
}

func binVersion(path string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, args...).Output()
	if err != nil {
		return ""
	}
	line := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
	return strings.TrimSpace(line)
}

// Kernels reports the state of the three data-plane kernels:
// sing-box (auto-downloaded, pinned), WireGuard (compiled in) and
// OpenVPN (system binary, detected).
func (s *Service) Kernels() []KernelInfo {
	out := []KernelInfo{}
	// sing-box
	sb := KernelInfo{Name: "sing-box", Version: proxy.SingBoxVersion}
	if p, err := proxy.FindSingBox(s.Dir, ""); err == nil {
		sb.Status = "installed"
		sb.Detail = p
		if v := binVersion(p, "version"); v != "" {
			sb.Detail = v + " · " + p
		}
	} else {
		sb.Status = "missing"
		sb.Detail = "未下载，daemon 启动代理时自动下载官方版本并校验摘要"
	}
	out = append(out, sb)
	// WireGuard (userspace, compiled into the daemon)
	wg := KernelInfo{Name: "WireGuard", Status: "builtin", Detail: "wireguard-go 已编译进 daemon，无需单独安装"}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range bi.Deps {
			if dep.Path == "golang.zx2c4.com/wireguard" {
				wg.Version = strings.TrimPrefix(dep.Version, "v")
				break
			}
		}
	}
	out = append(out, wg)
	// OpenVPN
	ov := KernelInfo{Name: "OpenVPN"}
	if p, err := ovpn.FindOpenVPN(s.Dir); err == nil {
		ov.Status = "installed"
		ov.Detail = p
		if v := binVersion(p, "--version"); v != "" {
			ov.Detail = v + " · " + p
		}
	} else {
		ov.Status = "missing"
		ov.Detail = "未检测到，请安装 OpenVPN 后把二进制放进 PATH 或状态目录的 bin/"
	}
	out = append(out, ov)
	// FFmpeg (remote-desktop capture kernel)
	ff := KernelInfo{Name: "FFmpeg", Version: rd.FFmpegVersion}
	if p, err := rd.FindFFmpeg(s.Dir); err == nil {
		ff.Status = "installed"
		ff.Detail = "远控抓屏 · " + p
		if v := binVersion(p, "-version"); v != "" {
			ff.Detail = v + " · " + p
		}
	} else {
		ff.Status = "missing"
		ff.Detail = "远控抓屏需要；未安装时首次被控会自动下载钉版构建"
	}
	out = append(out, ff)
	return out
}

// InstallFFmpeg provisions the capture kernel: pinned,
// digest-verified static build into bin/ on Windows/Linux;
// Homebrew on macOS (no pinned static build, same route as
// OpenVPN).
func (s *Service) InstallFFmpeg() (string, error) {
	if _, err := rd.FindFFmpeg(s.Dir); err == nil {
		return "", nil
	}
	if runtime.GOOS != "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		_, err := rd.EnsureFFmpeg(ctx, s.Dir)
		return "", err
	}
	brew := ""
	for _, cand := range []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"} {
		if _, err := os.Stat(cand); err == nil {
			brew = cand
			break
		}
	}
	if brew == "" {
		return "", fmt.Errorf("未找到 Homebrew：先装 Homebrew（brew.sh），或手动安装 ffmpeg 后把二进制放进 bin/")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, brew, "install", "ffmpeg").CombinedOutput()
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		tail := ""
		if len(lines) > 0 {
			tail = lines[len(lines)-1]
		}
		return "", fmt.Errorf("brew install ffmpeg 失败：%s", tail)
	}
	if _, err := rd.FindFFmpeg(s.Dir); err != nil {
		return "", fmt.Errorf("安装完成但仍未检测到 ffmpeg，请重启应用再看")
	}
	return "", nil
}

// ResetSingBox removes the downloaded sing-box binary so the
// daemon fetches a fresh, digest-verified copy on its next proxy
// (re)start — the repair action for a corrupt download.
func (s *Service) ResetSingBox() error {
	p, err := proxy.FindSingBox(s.Dir, "")
	if err != nil {
		// Nothing in bin/: also clear any partial download leftovers.
		entries, _ := os.ReadDir(filepath.Join(s.Dir, "bin"))
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "sing-box") {
				_ = os.Remove(filepath.Join(s.Dir, "bin", e.Name()))
			}
		}
		return nil
	}
	return os.Remove(p)
}

// InstallSingBox downloads the pinned, digest-verified sing-box
// into the state dir (the same copy the daemon would fetch on its
// next proxy start) so the settings page's install button works
// before the proxy is ever started.
func (s *Service) InstallSingBox() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	_, err := proxy.EnsureSingBox(ctx, s.Dir)
	return "", err
}

// InstallOpenVPN installs OpenVPN through Homebrew on macOS — the
// one platform with a sane unattended path. Everywhere else (and
// without brew) it explains the manual route instead of guessing.
// Pinned official OpenVPN community Windows installers (2.6 line:
// 2.6.24 ships no Windows installer; hashes computed from the
// swupdate.openvpn.org downloads on 2026-12-19).
var openVPNWindowsMSI = map[string][2]string{
	"amd64": {"https://swupdate.openvpn.org/community/releases/OpenVPN-2.6.23-I002-amd64.msi", "31809e97debe44c12be06ed892c2a43e55b67b31cb852827b7ec8f2d6c0b8dc6"},
	"arm64": {"https://swupdate.openvpn.org/community/releases/OpenVPN-2.6.23-I002-arm64.msi", "1c5e21a537fb920f251de9f842f2582d744901d45a1cc5f1e911eade87b2d63f"},
}

func (s *Service) InstallOpenVPN() (string, error) {
	if _, err := ovpn.FindOpenVPN(s.Dir); err == nil {
		return "", nil
	}
	if runtime.GOOS == "windows" {
		asset, ok := openVPNWindowsMSI[runtime.GOARCH]
		if !ok {
			return "", fmt.Errorf("没有适用于 %s 的 OpenVPN 安装包，请从 openvpn.net 手动安装", runtime.GOARCH)
		}
		path, err := downloadVerified(asset[0], asset[1])
		if err != nil {
			return "", err
		}
		if err := exec.Command("msiexec", "/i", path).Start(); err != nil {
			return "", fmt.Errorf("启动安装程序失败：%w", err)
		}
		return "已打开 OpenVPN 官方安装程序，跟随向导完成安装后回到这里刷新", nil
	}
	if runtime.GOOS != "darwin" {
		return "", fmt.Errorf("请手动安装 OpenVPN 2.6+，或把 openvpn 二进制放进状态目录的 bin/")
	}
	brew := ""
	for _, cand := range []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"} {
		if _, err := os.Stat(cand); err == nil {
			brew = cand
			break
		}
	}
	if brew == "" {
		return "", fmt.Errorf("未找到 Homebrew：先装 Homebrew（brew.sh），或用其他方式安装 OpenVPN 后把二进制放进 bin/")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, brew, "install", "openvpn")
	out, err := cmd.CombinedOutput()
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		tail := ""
		if len(lines) > 0 {
			tail = lines[len(lines)-1]
		}
		return "", fmt.Errorf("brew install openvpn 失败：%s", tail)
	}
	if _, err := ovpn.FindOpenVPN(s.Dir); err != nil {
		return "", fmt.Errorf("安装完成但仍未检测到 openvpn，请重启应用再看")
	}
	return "", nil
}

// InstallWireGuard offers the official WireGuard app (for users
// who import panel-issued .conf profiles with it). The client's
// own mesh engine is compiled in and unaffected either way.
func (s *Service) InstallWireGuard() (string, error) {
	switch runtime.GOOS {
	case "darwin":
		if err := openURL("https://apps.apple.com/app/wireguard/id1451685025"); err != nil {
			return "", err
		}
		return "已打开 App Store 的 WireGuard 页面，点「获取」安装（客户端内置组网引擎不受影响）", nil
	case "windows":
		// The official bootstrapper picks the right MSI and checks
		// its signature itself, so no hash pin applies here.
		path, err := downloadToTemp("https://download.wireguard.com/windows-client/wireguard-installer.exe", "wireguard-installer.exe")
		if err != nil {
			return "", err
		}
		if err := exec.Command(path).Start(); err != nil {
			return "", fmt.Errorf("启动安装程序失败：%w", err)
		}
		return "已启动 WireGuard 官方安装程序（客户端内置组网引擎不受影响）", nil
	default:
		return "", fmt.Errorf("请用发行版包管理器安装 wireguard-tools，或看 wireguard.com/install")
	}
}

func openURL(u string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	return cmd.Start()
}

func downloadToTemp(url, name string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载失败：HTTP %d", resp.StatusCode)
	}
	path := filepath.Join(os.TempDir(), name)
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(f, resp.Body); err != nil {
		return "", err
	}
	return path, nil
}

// downloadVerified downloads a file and checks its SHA-256 before
// returning the local path — the same bar as the sing-box pin.
func downloadVerified(url, wantSHA256 string) (string, error) {
	name := url[strings.LastIndex(url, "/")+1:]
	path, err := downloadToTemp(url, name)
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != wantSHA256 {
		_ = os.Remove(path)
		return "", fmt.Errorf("安装包校验不符（期望 %s…，实际 %s…），已丢弃", wantSHA256[:12], got[:12])
	}
	return path, nil
}
