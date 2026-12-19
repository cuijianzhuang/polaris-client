package appui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/ovpn"
	"github.com/cuijianzhuang/polaris-client/internal/proxy"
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
	return out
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
