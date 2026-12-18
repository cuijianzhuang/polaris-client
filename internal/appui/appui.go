//go:build gui

package appui

import (
	"fmt"
	"os"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/cuijianzhuang/polaris-client/internal/store"
)

type ui struct {
	dir     string
	version string
	app     fyne.App
	win     fyne.Window

	headline   *widget.Label
	suspendChk *widget.Check
	meshBox    *fyne.Container
	proxyInfo  *widget.Label
	ovpnInfo   *widget.Label
	hostsBox   *fyne.Container
	pendBox    *fyne.Container
	rdInfo     *widget.Label

	snap Snapshot
}

// Run builds and shows the main window and blocks until quit.
func Run(dir, version string) {
	a := app.NewWithID("com.cuijianzhuang.polaris-client")
	u := &ui{dir: dir, version: version, app: a}
	w := a.NewWindow("Polaris Client")
	u.win = w
	w.Resize(fyne.NewSize(920, 640))
	w.SetIcon(theme.ComputerIcon())

	u.headline = widget.NewLabel("…")
	u.suspendChk = widget.NewCheck("暂停全部模块", func(on bool) {
		if on {
			_ = os.WriteFile(store.SuspendedPath(dir), []byte("1"), 0o600)
		} else {
			_ = os.Remove(store.SuspendedPath(dir))
		}
		u.refresh()
	})
	top := container.NewBorder(nil, nil, nil, u.suspendChk, u.headline)

	u.meshBox = container.NewVBox()
	u.proxyInfo = widget.NewLabel("")
	u.ovpnInfo = widget.NewLabel("")
	overview := container.NewVBox(
		sectionHeader("组网 (WireGuard)"), u.meshBox, widget.NewSeparator(),
		sectionHeader("代理 (sing-box)"), u.proxyInfo, widget.NewSeparator(),
		sectionHeader("OpenVPN"), u.ovpnInfo,
	)

	meshTab := u.buildMeshTab()
	proxyTab := u.buildProxyTab()
	rdTab := u.buildRDTab()
	accountTab := u.buildAccountTab()

	tabs := container.NewAppTabs(
		container.NewTabItem("概览", container.NewVScroll(overview)),
		container.NewTabItem("组网", meshTab),
		container.NewTabItem("代理", proxyTab),
		container.NewTabItem("远程桌面", rdTab),
		container.NewTabItem("账户", accountTab),
	)
	w.SetContent(container.NewBorder(top, nil, nil, nil, tabs))

	// Tray: closing the window hides it; the tray menu is the
	// way back, or the way out.
	if desk, ok := a.(desktop.App); ok {
		desk.SetSystemTrayIcon(theme.ComputerIcon())
		desk.SetSystemTrayMenu(fyne.NewMenu("Polaris Client",
			fyne.NewMenuItem("打开主窗口", func() { w.Show(); w.RequestFocus() }),
			fyne.NewMenuItem("暂停/恢复", func() {
				if store.Suspended(dir) {
					_ = os.Remove(store.SuspendedPath(dir))
				} else {
					_ = os.WriteFile(store.SuspendedPath(dir), []byte("1"), 0o600)
				}
				u.refresh()
			}),
			fyne.NewMenuItem("退出", func() { a.Quit() }),
		))
		w.SetCloseIntercept(func() { w.Hide() })
	}

	u.refresh()
	go u.loop()
	w.ShowAndRun()
}

func (u *ui) loop() {
	fast := time.NewTicker(3 * time.Second)
	slow := time.NewTicker(15 * time.Second)
	defer fast.Stop()
	defer slow.Stop()
	for {
		select {
		case <-fast.C:
			u.refresh()
		case <-slow.C:
			u.refreshHosts()
		}
	}
}

// refresh reloads local state and repaints. Panel calls live in
// refreshHosts; this one is local-files only.
func (u *ui) refresh() {
	snap := LoadSnapshot(u.dir)
	u.snap = snap
	fyne.Do(func() {
		if snap.Enrolled {
			u.headline.SetText(fmt.Sprintf("%s · %s · %s", snap.Username, snap.DeviceName, snap.PanelURL))
		} else {
			u.headline.SetText("尚未登记 — 到「账户」页登录或用登记码登记")
		}
		u.suspendChk.SetChecked(snap.Suspended)
		u.meshBox.Objects = nil
		if len(snap.Mesh) == 0 {
			u.meshBox.Add(widget.NewLabel("暂无入站状态（daemon 未运行或尚未加入组网）"))
		}
		for _, m := range snap.Mesh {
			state := "未连接"
			if m.Up {
				state = fmt.Sprintf("已连接 · 对端 %d · 直连 %d · 握手 %s", m.Peers, m.DirectPeers, handshakeAgo(m.LastHandshakeAt))
			}
			u.meshBox.Add(widget.NewLabel(fmt.Sprintf("%s — %s", m.Tag, state)))
		}
		u.meshBox.Refresh()
		mode := "系统代理"
		if snap.ProxyMode == "tun" {
			mode = "TUN"
		}
		sub := "未配置订阅（账户页登录后自动获取，或用 CLI 设置）"
		if snap.ProxySet {
			sub = "订阅已配置"
		}
		u.proxyInfo.SetText(fmt.Sprintf("模式：%s\n%s", mode, sub))
		ovpn := "未配置 profile（用 CLI: polaris-client ovpn set-profile）"
		if snap.OVPN {
			ovpn = "profile 已配置，daemon 监督连接中"
		}
		u.ovpnInfo.SetText(ovpn)
		u.refreshPending()
		if u.win != nil && u.win.Content() != nil {
			u.win.Content().Refresh()
		}
	})
}

func sectionHeader(text string) *widget.Label {
	return widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
}

func handshakeAgo(unix int64) string {
	if unix == 0 {
		return "—"
	}
	d := time.Since(time.Unix(unix, 0))
	if d < 0 {
		d = 0
	}
	return fmt.Sprintf("%ds 前", int(d.Seconds()))
}

func (u *ui) buildMeshTab() fyne.CanvasObject {
	info := widget.NewLabel("节点选择决定组网/远控流量走哪个节点，默认自动（全部节点建隧道）。")
	autoBtn := widget.NewButton("自动（推荐）", func() {
		_ = os.Remove(store.PreferredInboundPath(u.dir))
		u.refresh()
	})
	listBox := container.NewVBox()
	refreshList := func() {
		snap := LoadSnapshot(u.dir)
		fyne.Do(func() {
			listBox.Objects = nil
			for _, m := range snap.Mesh {
				m := m
				label := m.Tag
				if snap.Preferred == m.InboundID {
					label += "（当前选择）"
				}
				btn := widget.NewButton(label, func() {
					_ = store.SetPreferredInbound(u.dir, m.InboundID)
					u.refresh()
				})
				listBox.Add(btn)
			}
			listBox.Refresh()
		})
	}
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		refreshList()
		for range t.C {
			refreshList()
		}
	}()
	return container.NewVScroll(container.NewVBox(info, autoBtn, listBox))
}

func (u *ui) buildProxyTab() fyne.CanvasObject {
	mode := widget.NewRadioGroup([]string{"system", "tun"}, func(s string) {
		if s != "" {
			_ = store.SetProxyMode(u.dir, s)
			u.refresh()
		}
	})
	mode.Selected = store.ProxyMode(u.dir)
	modeLabel := map[string]string{"system": "系统代理模式（PX0）", "tun": "TUN 模式（PX1）"}
	form := widget.NewForm(
		widget.NewFormItem("代理模式", mode),
	)
	note := widget.NewLabel("切换实时生效（daemon 每 3 秒感知）。\n显示名：" + modeLabel[store.ProxyMode(u.dir)])
	return container.NewVBox(form, note)
}
