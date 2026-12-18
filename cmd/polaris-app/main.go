// Command polaris-app is the desktop shell (Wails + system
// webview) for the Polaris client. The UI is the approved
// Apple-aesthetic prototype implemented as HTML/CSS/JS in
// frontend/dist; all logic lives in internal/appui.Service,
// shared state files with the daemon and CLI.
package main

import (
	"embed"
	"log"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"github.com/cuijianzhuang/polaris-client/internal/appui"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

//go:embed all:frontend/dist
var assets embed.FS

var version = "dev"

func main() {
	dir, err := store.DefaultDir(os.Getenv("POLARIS_CLIENT_DIR"))
	if err != nil {
		log.Fatal(err)
	}
	app := NewApp(appui.NewService(dir, version))
	settings := appui.LoadSettings(dir)
	err = wails.Run(&options.App{
		Title:             "Polaris Client",
		Width:             1080,
		Height:            700,
		MinWidth:          900,
		MinHeight:         600,
		HideWindowOnClose: settings.CloseToTray,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup: app.startup,
		Bind: []interface{}{
			app,
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
