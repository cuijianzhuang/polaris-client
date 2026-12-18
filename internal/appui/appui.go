//go:build gui

package appui

import (
	"fmt"
	"image/color"
	"os"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// Run starts the native desktop app (Apple-styled sidebar window +
// tray), sharing the state directory with the daemon. It blocks
// until the app quits.
func Run(dir, version string) error {
	a := app.NewWithID("com.cuijianzhuang.polaris-client")
	a.Settings().SetTheme(newAppleTheme())
	w := a.NewWindow("Polaris Client")
	w.Resize(fyne.NewSize(980, 660))
	u := &ui{dir: dir, version: version, app: a, win: w}
	w.SetContent(u.buildUI())
	w.SetCloseIntercept(func() { w.Hide() })
	if desk, ok := a.(desktop.App); ok {
		desk.SetSystemTrayMenu(fyne.NewMenu("Polaris Client",
			fyne.NewMenuItem("打开主窗口", func() { w.Show() }),
			fyne.NewMenuItem("暂停全部", func() { u.setSuspended(true) }),
			fyne.NewMenuItem("恢复运行", func() { u.setSuspended(false) }),
		))
	}
	go u.loop()
	w.ShowAndRun()
	return nil
}

type ui struct {
	dir     string
	version string
	app     fyne.App
	win     fyne.Window

	pages   *fyne.Container
	nav     []*navItem
	navRD   *navItem
	rdBadge *widget.Label
	userLbl *widget.Label
	devLbl  *widget.Label
	suspSw  *switchWidget

	heroTitle *widget.Label
	heroSub   *widget.Label
	heroStats *widget.Label
	heroDot   *canvas.Circle
	modMesh   *widget.Label
	modProxy  *widget.Label
	modOVPN   *widget.Label
	devBox    *fyne.Container

	meshBox  *fyne.Container
	proxySeg *segmented
	proxyInf *widget.Label

	rdInfo   *widget.Label
	pendBox  *fyne.Container
	hostsBox *fyne.Container
	allowSw  *switchWidget
	consSeg  *segmented
	rdStatus *widget.Label

	acctInfo  *widget.Label
	panelEnt  *widget.Entry
	nameEnt   *widget.Entry
	codeEnt   *widget.Entry
	acctStat  *widget.Label
	sessionMu chan struct{}
}

func (u *ui) buildUI() fyne.CanvasObject {
	u.sessionMu = make(chan struct{}, 1)
	u.sessionMu <- struct{}{}

	// sidebar
	logo := canvas.NewRectangle(colBlue)
	logo.CornerRadius = 8
	logoGlyph := canvas.NewText("✛", colWhite)
	logoGlyph.TextSize = 16
	logoGlyph.TextStyle = fyne.TextStyle{Bold: true}
	logoBox := container.NewGridWrap(fyne.NewSize(30, 30), container.NewStack(logo, container.NewCenter(logoGlyph)))
	brand := container.NewHBox(logoBox,
		container.NewVBox(widget.NewLabelWithStyle("Polaris", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), widget.NewLabel("统一客户端")))
	u.nav = nil
	names := []string{"概览", "组网", "代理", "远程桌面", "账户"}
	for i, n := range names {
		idx := i
		item := newNavItem(n, func() { u.showPage(idx) })
		u.nav = append(u.nav, item)
		if n == "远程桌面" {
			u.navRD = item
		}
	}
	navBox := container.NewVBox()
	for _, it := range u.nav {
		navBox.Add(it)
	}
	u.userLbl = widget.NewLabel("未登录")
	u.devLbl = widget.NewLabel("")
	u.suspSw = newSwitch(store.Suspended(u.dir), func(v bool) { u.setSuspended(v) })
	userCard := cardBox(
		container.NewHBox(u.userLbl),
		u.devLbl,
		container.NewHBox(widget.NewLabel("暂停全部模块"), u.suspSw),
	)
	side := container.NewBorder(
		container.NewVBox(brand, widget.NewSeparator()),
		userCard, nil, nil, navBox)
	sideBg := canvas.NewRectangle(color.NRGBA{R: 0xf0, G: 0xf0, B: 0xf4, A: 0xff})
	sidebar := container.NewStack(sideBg, container.NewPadded(side))
	sidebar.Resize(fyne.NewSize(212, 660))

	u.pages = container.NewStack(
		u.buildOverview(), u.buildMeshPage(), u.buildProxyPage(), u.buildRDTab(), u.buildAccountTab(),
	)
	u.showPage(0)
	u.refresh()
	return container.NewBorder(nil, nil, sidebar, nil, u.pages)
}

func (u *ui) showPage(i int) {
	for j, p := range u.pages.Objects {
		if j == i {
			p.Show()
		} else {
			p.Hide()
		}
	}
	for j, n := range u.nav {
		n.SetActive(j == i)
	}
	u.pages.Refresh()
}

func (u *ui) setSuspended(v bool) {
	if v {
		_ = os.WriteFile(store.SuspendedPath(u.dir), []byte("1"), 0o644)
	} else {
		_ = os.Remove(store.SuspendedPath(u.dir))
	}
	if u.suspSw != nil {
		u.suspSw.SetChecked(v)
	}
}

func pageHead(title, sub string) fyne.CanvasObject {
	t := canvas.NewText(title, colText)
	t.TextSize = 22
	t.TextStyle = fyne.TextStyle{Bold: true}
	s := widget.NewLabel(sub)
	return container.NewVBox(t, s)
}

func (u *ui) buildOverview() fyne.CanvasObject {
	u.heroTitle = widget.NewLabelWithStyle("组网状态", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	u.heroSub = widget.NewLabel("")
	u.heroStats = widget.NewLabel("")
	u.heroDot = canvas.NewCircle(colGrayDot)
	hero := cardBox(
		container.NewHBox(container.NewGridWrap(fyne.NewSize(12, 12), u.heroDot), u.heroTitle),
		u.heroSub, u.heroStats,
	)
	u.modMesh = widget.NewLabel("")
	u.modProxy = widget.NewLabel("")
	u.modOVPN = widget.NewLabel("")
	mods := container.NewGridWithColumns(3,
		cardBox(widget.NewLabelWithStyle("组网", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), u.modMesh),
		cardBox(widget.NewLabelWithStyle("代理", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), u.modProxy),
		cardBox(widget.NewLabelWithStyle("OpenVPN", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), u.modOVPN),
	)
	u.devBox = container.NewVBox()
	body := container.NewVBox(
		pageHead("概览", "三模块状态总览"),
		hero, mods,
		sectionTitle("我的设备"),
		cardBox(u.devBox),
	)
	return container.NewVScroll(container.NewPadded(body))
}

func (u *ui) buildMeshPage() fyne.CanvasObject {
	u.meshBox = container.NewVBox()
	body := container.NewVBox(
		pageHead("组网", "WireGuard 节点与设备"),
		cardBox(u.meshBox),
		widget.NewLabel("节点选择：在某节点上点「切换到此节点」钉住，daemon 下一轮同步生效；自动 = 列表第一个可用节点。"),
	)
	return container.NewVScroll(container.NewPadded(body))
}

func (u *ui) buildProxyPage() fyne.CanvasObject {
	sel := 0
	if store.ProxyMode(u.dir) == "tun" {
		sel = 1
	}
	u.proxySeg = newSegmented([]string{"系统代理", "TUN"}, sel, func(i int) {
		mode := "system"
		if i == 1 {
			mode = "tun"
		}
		_ = store.SetProxyMode(u.dir, mode)
		u.refresh()
	})
	u.proxyInf = widget.NewLabel("")
	body := container.NewVBox(
		pageHead("代理", "sing-box · 模式切换后 daemon 自动重配"),
		cardBox(container.NewHBox(widget.NewLabel("接管模式"), u.proxySeg), u.proxyInf),
		widget.NewLabel("订阅在账户页登录后自动获取；TUN 与组网共存时协调器自动排除组网网段防回环。"),
	)
	return container.NewVScroll(container.NewPadded(body))
}

func (u *ui) loop() {
	tick := time.NewTicker(3 * time.Second)
	hostTick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	defer hostTick.Stop()
	u.refreshHosts()
	for {
		select {
		case <-tick.C:
			u.refresh()
		case <-hostTick.C:
			u.refreshHosts()
		}
	}
}

func (u *ui) refresh() {
	snap := LoadSnapshot(u.dir)
	fyne.Do(func() {
		if snap.Enrolled {
			u.userLbl.SetText(snap.Username)
			u.devLbl.SetText(snap.DeviceName)
		} else {
			u.userLbl.SetText("未登录")
			u.devLbl.SetText("去账户页登录")
		}
		// hero + module cards
		up := 0
		var first *store.MeshStatus
		for i := range snap.Mesh {
			if snap.Mesh[i].Up {
				up++
				if first == nil {
					m := snap.Mesh[i]
					first = &m
				}
			}
		}
		if first != nil {
			u.heroDot.FillColor = colGreen
			u.heroDot.Refresh()
			u.heroTitle.SetText("组网已连接 · " + first.Tag)
			u.heroSub.SetText(fmt.Sprintf("对端 %d · 直连 %d · 握手 %s", first.Peers, first.DirectPeers, handshakeAgo(first.LastHandshakeAt)))
			if first.HubRTTMillis > 0 {
				u.heroStats.SetText(fmt.Sprintf("中转延迟 %d ms", first.HubRTTMillis))
			} else {
				u.heroStats.SetText("")
			}
		} else {
			u.heroDot.FillColor = colGrayDot
			u.heroDot.Refresh()
			u.heroTitle.SetText("组网未连接")
			u.heroSub.SetText("等待 daemon 同步（先启动 polaris-client daemon）")
			u.heroStats.SetText("")
		}
		u.modMesh.SetText(fmt.Sprintf("入站 %d · 已连接 %d", len(snap.Mesh), up))
		mode := "系统代理"
		if snap.ProxyMode == "tun" {
			mode = "TUN"
		}
		if snap.ProxySet {
			u.modProxy.SetText("模式：" + mode + " · 订阅已配置")
		} else {
			u.modProxy.SetText("模式：" + mode + " · 未配置订阅")
		}
		if snap.OVPN {
			u.modOVPN.SetText("profile 已配置，随组网状态自动连接")
		} else {
			u.modOVPN.SetText("未配置 profile（CLI: polaris-client ovpn set-profile）")
		}
		u.proxyInf.SetText("当前模式：" + mode)
		// device rows
		u.devBox.Objects = nil
		if len(snap.Mesh) == 0 {
			u.devBox.Add(widget.NewLabel("暂无组网状态（daemon 未运行或未登录）"))
		}
		for _, m := range snap.Mesh {
			st := "未连接"
			if m.Up {
				st = "已连接"
			}
			u.devBox.Add(widget.NewLabel(fmt.Sprintf("%s — %s · 对端 %d · 直连 %d · 握手 %s", m.Tag, st, m.Peers, m.DirectPeers, handshakeAgo(m.LastHandshakeAt))))
		}
		u.devBox.Refresh()
		// mesh page rows
		u.meshBox.Objects = nil
		pref := store.PreferredInbound(u.dir)
		for _, m := range snap.Mesh {
			mm := m
			label := mm.Tag
			if pref == mm.InboundID {
				label += "（使用中）"
			}
			row := container.NewHBox(widget.NewLabel(label), widget.NewButton("切换到此节点", func() {
				_ = store.SetPreferredInbound(u.dir, mm.InboundID)
				u.refresh()
			}))
			u.meshBox.Add(row)
		}
		if len(snap.Mesh) == 0 {
			u.meshBox.Add(widget.NewLabel("暂无入站"))
		}
		u.meshBox.Refresh()
		u.refreshPending()
		if u.win != nil && u.win.Content() != nil {
			u.win.Content().Refresh()
		}
	})
}

func handshakeAgo(unix int64) string {
	if unix <= 0 {
		return "—"
	}
	d := time.Since(time.Unix(unix, 0))
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%d 秒前", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%d 分钟前", int(d.Minutes()))
	}
	return fmt.Sprintf("%d 小时前", int(d.Hours()))
}

var _ = theme.GridIcon
