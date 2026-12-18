package main

import (
	"context"
	"os"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/cuijianzhuang/polaris-client/internal/appui"
	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/rd"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// App is the thin Wails binding surface over appui.Service; method
// names here are the JS API (window.go.main.App.*).
type App struct {
	ctx context.Context
	svc *appui.Service
}

func NewApp(svc *appui.Service) *App { return &App{svc: svc} }

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	// The tray companion asks us to come to the front by touching
	// app-activate in the state dir.
	go func() {
		p := appui.ActivatePath(a.svc.Dir)
		for {
			time.Sleep(time.Second)
			if _, err := os.Stat(p); err == nil {
				_ = os.Remove(p)
				runtime.WindowShow(ctx)
				runtime.WindowUnminimise(ctx)
			}
		}
	}()
}

func (a *App) Snapshot() appui.Snapshot { return a.svc.Snapshot() }

func (a *App) Version() string { return a.svc.Version }

func (a *App) DataDir() string { return a.svc.Dir }

func (a *App) SetSuspended(v bool) { a.svc.SetSuspended(v) }

func (a *App) SetProxyMode(mode string) error { return a.svc.SetProxyMode(mode) }

func (a *App) SetPreferredInbound(id string) error { return a.svc.SetPreferredInbound(id) }

func (a *App) PanelURL() string { return a.svc.PanelURL() }

func (a *App) SavePanelURL(v string) error { return a.svc.SavePanelURL(v) }

func (a *App) EnrollBrowser(panelURL, name string) { go a.svc.EnrollBrowser(panelURL, name) }

func (a *App) EnrollCode(panelURL, name, code string) { go a.svc.EnrollCode(panelURL, name, code) }

func (a *App) Logout() error { return a.svc.Logout() }

func (a *App) RDConfig() rd.Config { return a.svc.RDConfig() }

func (a *App) SetRDConfig(allow bool, mode string) error { return a.svc.SetRDConfig(allow, mode) }

func (a *App) Pending() []string { return a.svc.Pending() }

func (a *App) RespondPending(id string, accept bool) error {
	return a.svc.RespondPending(id, accept)
}

func (a *App) RDHosts() ([]panel.RDHost, error) { return a.svc.RDHosts() }

func (a *App) RDConnect(userID, deviceID string) (string, error) {
	return a.svc.RDConnect(userID, deviceID)
}

func (a *App) RDSessionStatus(id string) string { return a.svc.RDSessionStatus(id) }

func (a *App) RDEnd(id string) { a.svc.RDEnd(id) }

func (a *App) CheckUpdate() (string, error) { return a.svc.CheckUpdate() }

func (a *App) Settings() appui.Settings { return a.svc.Settings() }

func (a *App) SaveSettings(s appui.Settings) error { return a.svc.SaveSettings(s) }

func (a *App) OpenPanel() {
	url := a.svc.PanelURL()
	if url != "" {
		runtime.BrowserOpenURL(a.ctx, url)
	}
}

var _ = store.DefaultDir
