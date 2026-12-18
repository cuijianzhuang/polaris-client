// Command polaris-tray is the system-tray companion of the
// desktop app (Wails v2 has no tray API). It shares the client's
// state directory: shows mesh status, toggles the suspend marker,
// surfaces pending remote-desktop requests, and brings the main
// window forward (via the app-activate file) or launches it.
package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/energye/systray"

	"github.com/cuijianzhuang/polaris-client/internal/appui"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

var version = "dev"

var (
	dir string
	svc *appui.Service
)

func iconBytes() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	blue := color.RGBA{0, 113, 227, 255}
	white := color.RGBA{255, 255, 255, 255}
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			dx, dy := x-32, y-32
			if dx*dx+dy*dy <= 30*30 {
				img.Set(x, y, blue)
			}
		}
	}
	for i := -3; i <= 3; i++ {
		img.Set(32+i, 32, white)
		img.Set(32, 32+i, white)
		img.Set(32+i, 32+1, white)
		img.Set(32+1, 32+i, white)
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func openApp() {
	appui.RequestActivate(dir)
	go func() {
		time.Sleep(1200 * time.Millisecond)
		if _, err := os.Stat(appui.ActivatePath(dir)); err != nil {
			return // the running app consumed it
		}
		self, err := os.Executable()
		if err != nil {
			return
		}
		name := "polaris-app"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		bin := filepath.Join(filepath.Dir(self), name)
		if _, err := os.Stat(bin); err != nil {
			return
		}
		_ = exec.Command(bin).Start()
	}()
}

func rebuild() {
	snap := svc.Snapshot()
	systray.ResetMenu()
	status := "未登录"
	if snap.Enrolled {
		status = "未连接"
		for _, m := range snap.Mesh {
			if m.Up {
				status = fmt.Sprintf("已连接 · %s", m.Tag)
				break
			}
		}
		if snap.Suspended {
			status = "已暂停"
		}
	}
	miStatus := systray.AddMenuItem("Polaris — "+status, "")
	miStatus.Click(func() { openApp() })
	miOpen := systray.AddMenuItem("打开主窗口", "")
	miOpen.Click(func() { openApp() })
	if pend := appui.PendingSessions(dir); len(pend) > 0 {
		miPend := systray.AddMenuItem(fmt.Sprintf("远控请求 (%d)", len(pend)), "点击打开主窗口处理")
		miPend.Click(func() { openApp() })
	}
	systray.AddSeparator()
	label := "暂停全部"
	if snap.Suspended {
		label = "恢复运行"
	}
	miSus := systray.AddMenuItem(label, "")
	miSus.Click(func() {
		svc.SetSuspended(!snap.Suspended)
		rebuild()
	})
	systray.AddSeparator()
	miQuit := systray.AddMenuItem("退出托盘", "")
	miQuit.Click(func() { systray.Quit() })
}

func onReady() {
	systray.SetIcon(iconBytes())
	systray.SetTooltip("Polaris Client")
	rebuild()
	go func() {
		for {
			time.Sleep(5 * time.Second)
			rebuild()
		}
	}()
}

func main() {
	d, err := store.DefaultDir(os.Getenv("POLARIS_CLIENT_DIR"))
	if err != nil {
		return
	}
	dir = d
	svc = appui.NewService(dir, version)
	systray.Run(onReady, func() {})
}
