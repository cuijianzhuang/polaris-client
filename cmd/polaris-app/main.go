// Command polaris-app is the desktop shell (Wails v3 + system
// webview) for the Polaris client. The UI is the approved
// Apple-aesthetic prototype implemented as HTML/CSS/JS in
// frontend/dist; it talks to Go through a small JSON API served
// by the asset handler (see api.go), and all logic lives in
// internal/appui.Service over the state files shared with the
// daemon and CLI. The system tray is native to the app (v3 API),
// replacing the former companion process.
package main

import (
	"embed"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/cuijianzhuang/polaris-client/internal/appui"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

//go:embed all:frontend/dist
var assets embed.FS

var version = "dev"

// defaultPanelURL is stamped at release time from the GitHub
// repository variable POLARIS_DEFAULT_PANEL_URL (ldflags
// -X main.defaultPanelURL), mirroring the CLI: it is the address
// the account page prefills before the user saves their own.
var defaultPanelURL string

func main() {
	dir, err := store.DefaultDir(os.Getenv("POLARIS_CLIENT_DIR"))
	if err != nil {
		log.Fatal(err)
	}
	svc := appui.NewService(dir, version)
	svc.DefaultPanelURL = defaultPanelURL
	settings := appui.LoadSettings(dir)

	var app *application.App
	api := &apiServer{svc: svc, next: application.AssetFileServerFS(assets)}
	api.pickFile = func() (string, error) {
		if app == nil {
			return "", fmt.Errorf("app not ready")
		}
		return app.Dialog.OpenFile().SetTitle("发送文件到对方设备").PromptForSingleSelection()
	}
	api.openURL = func(url string) {
		if app != nil {
			_ = app.Browser.OpenURL(url)
		}
	}
	app = application.New(application.Options{
		Name:        "Polaris Client",
		Description: "Polaris unified client (mesh + proxy + remote desktop)",
		Assets:      application.AssetOptions{Handler: api},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
	})

	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "Polaris Client",
		Width:            1080,
		Height:           700,
		MinWidth:         900,
		MinHeight:        600,
		URL:              "/",
		BackgroundColour: application.NewRGB(245, 245, 247),
	})
	if settings.CloseToTray {
		win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
			e.Cancel()
			win.Hide()
		})
	}

	setupTray(app, svc, win)

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// setupTray builds the native system tray and keeps its menu in
// sync with the shared client state every five seconds.
func setupTray(app *application.App, svc *appui.Service, win application.Window) {
	tray := app.SystemTray.New()
	tray.SetIcon(appui.TrayIcon())
	tray.SetTooltip("Polaris Client")
	tray.OnClick(func() { win.Show(); win.Focus() })

	var build func() *application.Menu
	build = func() *application.Menu {
		snap := svc.Snapshot()
		menu := application.NewMenu()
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
		menu.Add("Polaris — " + status).OnClick(func(*application.Context) { win.Show(); win.Focus() })
		menu.Add("打开主窗口").OnClick(func(*application.Context) { win.Show(); win.Focus() })
		if pend := appui.PendingSessions(svc.Dir); len(pend) > 0 {
			menu.Add(fmt.Sprintf("远控请求 (%d)", len(pend))).OnClick(func(*application.Context) { win.Show(); win.Focus() })
		}
		menu.AddSeparator()
		label := "暂停全部"
		if snap.Suspended {
			label = "恢复运行"
		}
		menu.Add(label).OnClick(func(*application.Context) {
			svc.SetSuspended(!snap.Suspended)
			tray.SetMenu(build())
		})
		menu.AddSeparator()
		menu.Add("退出").OnClick(func(*application.Context) { app.Quit() })
		return menu
	}
	tray.SetMenu(build())
	go func() {
		for {
			time.Sleep(5 * time.Second)
			tray.SetMenu(build())
		}
	}()
}
