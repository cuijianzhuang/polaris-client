//go:build gui

package appui

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/cuijianzhuang/polaris-client/internal/identity"
	"github.com/cuijianzhuang/polaris-client/internal/login"
	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/rd"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

func (u *ui) client() *panel.Client {
	st, err := store.Load(u.dir)
	if err != nil || st == nil || st.DeviceToken == "" {
		return nil
	}
	return panel.New(store.EffectivePanelURL(st), st.DeviceToken)
}

func (u *ui) buildRDTab() fyne.CanvasObject {
	cfg, _ := rd.LoadConfig(u.dir)
	allowChk := widget.NewCheck("允许本机被远程控制", nil)
	allowChk.SetChecked(cfg.AllowHost)
	consentSel := widget.NewSelect([]string{"confirm", "password", "tempcode"}, nil)
	consentSel.SetSelected(cfg.ConsentMode)
	saveBtn := widget.NewButton("保存远控设置（重启 daemon 生效）", func() {
		c := rd.Config{AllowHost: allowChk.Checked, ConsentMode: consentSel.Selected}
		if err := rd.SaveConfig(u.dir, c); err != nil {
			dialog.ShowError(err, u.win)
			return
		}
		dialog.ShowInformation("远程桌面", "已保存。被控端还需在套餐/直授里有远控权益，密码/验证码档的凭据用 CLI 设置（rd config 配套项）。", u.win)
	})
	u.rdInfo = widget.NewLabel("待确认的控制请求：")
	u.pendBox = container.NewVBox()
	u.hostsBox = container.NewVBox(widget.NewLabel("可控设备加载中…"))
	return container.NewVScroll(container.NewVBox(
		sectionHeader("被控设置"), allowChk, consentSel, saveBtn, widget.NewSeparator(),
		sectionHeader("待确认请求"), u.rdInfo, u.pendBox, widget.NewSeparator(),
		sectionHeader("可控设备（点连接发起）"), u.hostsBox,
	))
}

// refreshPending repaints the consent-request list from the
// daemon's pending files.
func (u *ui) refreshPending() {
	if u.pendBox == nil {
		return
	}
	ids := PendingSessions(u.dir)
	u.pendBox.Objects = nil
	if len(ids) == 0 {
		u.pendBox.Add(widget.NewLabel("无"))
	}
	for _, id := range ids {
		id := id
		row := container.NewHBox(
			widget.NewLabel("会话 "+id),
			widget.NewButton("接受", func() {
				_ = rd.WriteDecision(u.dir, id, true)
				u.refresh()
			}),
			widget.NewButton("拒绝", func() {
				_ = rd.WriteDecision(u.dir, id, false)
				u.refresh()
			}),
		)
		u.pendBox.Add(row)
	}
	u.pendBox.Refresh()
}

// refreshHosts reloads the controllable-device list (panel call).
func (u *ui) refreshHosts() {
	if u.hostsBox == nil {
		return
	}
	cli := u.client()
	if cli == nil {
		fyne.Do(func() {
			u.hostsBox.Objects = []fyne.CanvasObject{widget.NewLabel("尚未登记")}
			u.hostsBox.Refresh()
		})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	hosts, err := cli.RDHosts(ctx)
	cancel()
	if err != nil {
		return
	}
	fyne.Do(func() {
		u.hostsBox.Objects = nil
		if len(hosts) == 0 {
			u.hostsBox.Add(widget.NewLabel("无（对方需开启「允许被控」且双方有远控权益）"))
		}
		for _, h := range hosts {
			h := h
			label := fmt.Sprintf("%s（%s）%s", h.DeviceName, h.Username, map[bool]string{true: " · 在线", false: ""}[h.Online])
			btn := widget.NewButton(label, func() { u.connectRD(h) })
			if !h.Online {
				btn.Disable()
			}
			u.hostsBox.Add(btn)
		}
		u.hostsBox.Refresh()
	})
}

// connectRD runs the full controller flow in a session window.
func (u *ui) connectRD(h panel.RDHost) {
	cli := u.client()
	if cli == nil {
		return
	}
	st, _ := store.Load(u.dir)
	win := u.app.NewWindow("远程桌面 — " + h.DeviceName)
	status := widget.NewLabel("正在请求同意…")
	clipEntry := widget.NewEntry()
	clipEntry.SetPlaceHolder("要发送到对方剪贴板的内容")
	keyEntry := widget.NewEntry()
	keyEntry.SetPlaceHolder("键名，如 Enter / F5")
	mouseX, mouseY := widget.NewEntry(), widget.NewEntry()
	mouseX.SetText("100")
	mouseY.SetText("100")
	content := container.NewVBox(
		status,
		widget.NewForm(
			widget.NewFormItem("剪贴板", container.NewBorder(nil, nil, nil, widget.NewButton("发送", func() {
				if cur := currentSession(); cur != nil {
					_ = cur.SendInput(rd.InputEvent{Type: "clipboard", Text: clipEntry.Text})
				}
			}), clipEntry)),
			widget.NewFormItem("按键", container.NewBorder(nil, nil, nil, widget.NewButton("发送", func() {
				if cur := currentSession(); cur != nil {
					_ = cur.SendInput(rd.InputEvent{Type: "key", Key: keyEntry.Text, Down: true})
				}
			}), keyEntry)),
			widget.NewFormItem("鼠标", container.NewBorder(nil, nil, nil, widget.NewButton("移动", func() {
				var x, y int
				fmt.Sscanf(mouseX.Text, "%d", &x)
				fmt.Sscanf(mouseY.Text, "%d", &y)
				if cur := currentSession(); cur != nil {
					_ = cur.SendInput(rd.InputEvent{Type: "mouse", X: x, Y: y})
				}
			}), container.NewGridWithColumns(2, mouseX, mouseY))),
		),
		widget.NewLabel("注：当前版本为传输层——对方屏幕画面（抓屏编码）与真实键鼠注入在真机批次补齐；此处发送的事件会到达对方客户端并记录。"),
	)
	win.SetContent(content)
	win.Resize(fyne.NewSize(560, 380))
	win.Show()

	go func() {
		ctx := context.Background()
		inbounds, err := cli.Inbounds(ctx)
		if err != nil || len(inbounds.Inbounds) == 0 {
			fyne.Do(func() { status.SetText("失败：未加入组网入站") })
			return
		}
		inboundID := inbounds.Inbounds[0].InboundID
		sess, err := cli.RDCreateSession(ctx, panel.RDCreateSessionRequest{
			HostUserID: h.UserID, HostDeviceID: h.DeviceID, InboundID: inboundID,
		})
		if err != nil {
			fyne.Do(func() { status.SetText("发起失败：" + err.Error()) })
			return
		}
		deadline := time.Now().Add(40 * time.Second)
		accepted := false
		for time.Now().Before(deadline) && !accepted {
			resp, err := cli.RDInbox(ctx, "", 5)
			if err != nil {
				break
			}
			for _, ev := range resp.Events {
				if ev.Session.ID == sess.ID {
					switch ev.Session.Status {
					case "accepted":
						accepted = true
					case "rejected", "timeout", "terminated":
						fyne.Do(func() { status.SetText("对方未接受（" + ev.Session.Status + "）") })
						return
					}
				}
			}
		}
		if !accepted {
			fyne.Do(func() { status.SetText("等待同意超时") })
			return
		}
		snap, err := cli.Peers(ctx, inboundID, 0, 0)
		if err != nil {
			fyne.Do(func() { status.SetText("失败：取对端地址出错") })
			return
		}
		var hostAddr, hostPub string
		for _, p := range snap.Peers {
			if p.DeviceID == h.DeviceID {
				hostAddr = strings.Split(p.Address, "/")[0]
				hostPub = p.PublicKey
			}
		}
		if hostAddr == "" {
			fyne.Do(func() { status.SetText("失败：对方无组网地址") })
			return
		}
		selfIP := strings.Split(snap.Self.Address, "/")[0]
		fyne.Do(func() { status.SetText("已同意，正在建立加密连接…") })
		rtc, err := rd.DialSession(ctx, fmt.Sprintf("%s:%d", hostAddr, rd.HandshakePort), sess.ID, st.DeviceID, st.PrivateKey, hostPub, []string{selfIP})
		if err != nil {
			fyne.Do(func() { status.SetText("连接失败：" + err.Error()) })
			return
		}
		setCurrentSession(rtc)
		_ = cli.RDReportSession(ctx, sess.ID, "wg-relay")
		fyne.Do(func() { status.SetText("已连接（会话 " + sess.ID + "）") })
		win.SetOnClosed(func() {
			_ = cli.RDEndSession(context.Background(), sess.ID, "controller window closed")
			rtc.Close()
			setCurrentSession(nil)
		})
	}()
}

var (
	curMu  = make(chan struct{}, 1)
	curSes *rd.Session
)

func setCurrentSession(s *rd.Session) {
	curMu <- struct{}{}
	curSes = s
	<-curMu
}
func currentSession() *rd.Session {
	curMu <- struct{}{}
	s := curSes
	<-curMu
	return s
}

func (u *ui) buildAccountTab() fyne.CanvasObject {
	st, _ := store.Load(u.dir)
	panelEntry := widget.NewEntry()
	panelEntry.SetPlaceHolder("面板地址，如 https://polaris.example.com")
	if st != nil {
		panelEntry.SetText(st.PanelURL)
	}
	nameEntry := widget.NewEntry()
	nameEntry.SetPlaceHolder("设备名（留空 = 主机名）")
	codeEntry := widget.NewEntry()
	codeEntry.SetPlaceHolder("登记码（没有浏览器时用）")
	status := widget.NewLabel("")

	savePanel := widget.NewButton("保存面板地址", func() {
		cur, _ := store.Load(u.dir)
		if cur == nil {
			cur = &store.State{}
		}
		cur.PanelURL = strings.TrimSpace(panelEntry.Text)
		if err := store.Save(u.dir, cur); err != nil {
			dialog.ShowError(err, u.win)
			return
		}
		u.refresh()
		status.SetText("已保存")
	})
	loginBtn := widget.NewButton("浏览器登录", func() {
		go func() {
			if err := u.enrollBrowser(panelEntry.Text, nameEntry.Text); err != nil {
				fyne.Do(func() { status.SetText("登录失败：" + err.Error()) })
				return
			}
			fyne.Do(func() { status.SetText("登录成功"); u.refresh(); u.refreshHosts() })
		}()
		status.SetText("已打开浏览器，请在面板页确认授权…")
	})
	regBtn := widget.NewButton("用登记码登记", func() {
		go func() {
			if err := u.enrollCode(panelEntry.Text, nameEntry.Text, codeEntry.Text); err != nil {
				fyne.Do(func() { status.SetText("登记失败：" + err.Error()) })
				return
			}
			fyne.Do(func() { status.SetText("登记成功"); u.refresh(); u.refreshHosts() })
		}()
	})
	logoutBtn := widget.NewButton("退出登录（吊销本机令牌）", func() {
		dialog.ShowConfirm("退出登录", "将吊销本设备的面板令牌并清除本地状态，确定？", func(ok bool) {
			if !ok {
				return
			}
			if cli := u.client(); cli != nil {
				_ = cli.Logout(context.Background())
			}
			_ = store.RemoveState(u.dir)
			u.refresh()
			status.SetText("已退出")
		}, u.win)
	})
	return container.NewVScroll(container.NewVBox(
		widget.NewForm(
			widget.NewFormItem("面板地址", panelEntry),
			widget.NewFormItem("设备名", nameEntry),
			widget.NewFormItem("登记码", codeEntry),
		),
		container.NewHBox(savePanel, loginBtn, regBtn),
		logoutBtn,
		status,
		widget.NewLabel("客户端版本："+u.version+"（更新检查用 CLI: polaris-client update）"),
	))
}

// enrollBrowser mirrors the CLI login flow (shared primitives,
// GUI entry point).
func (u *ui) enrollBrowser(panelURL, name string) error {
	st, _ := store.Load(u.dir)
	panelURL = store.ResolvePanelURL(strings.TrimSpace(panelURL), st.PanelURL, "")
	if panelURL == "" {
		return fmt.Errorf("先填面板地址")
	}
	if name == "" {
		name, _ = os.Hostname()
	}
	kp, err := identity.GenerateKeyPair()
	if err != nil {
		return err
	}
	psk, err := identity.GeneratePSK()
	if err != nil {
		return err
	}
	ctx := context.Background()
	code, err := login.Flow(ctx, panelURL, name, runtime.GOOS, kp.PublicKey, 5*time.Minute)
	if err != nil {
		return err
	}
	return u.exchange(panelURL, code, kp, psk, name)
}

func (u *ui) enrollCode(panelURL, name, code string) error {
	st, _ := store.Load(u.dir)
	panelURL = store.ResolvePanelURL(strings.TrimSpace(panelURL), st.PanelURL, "")
	if panelURL == "" {
		return fmt.Errorf("先填面板地址")
	}
	if strings.TrimSpace(code) == "" {
		return fmt.Errorf("填登记码")
	}
	if name == "" {
		name, _ = os.Hostname()
	}
	kp, err := identity.GenerateKeyPair()
	if err != nil {
		return err
	}
	psk, err := identity.GeneratePSK()
	if err != nil {
		return err
	}
	return u.exchange(panelURL, strings.TrimSpace(code), kp, psk, name)
}

func (u *ui) exchange(panelURL, code string, kp identity.KeyPair, psk, name string) error {
	ctx := context.Background()
	cli := panel.New(panelURL, "")
	resp, err := cli.Register(ctx, panel.RegisterRequest{
		Code: code, PublicKey: kp.PublicKey, PresharedKey: psk,
		DeviceName: name, Platform: runtime.GOOS,
	})
	if err != nil {
		// The browser flow exchanges via the auth endpoint; try it
		// when register rejects the code kind.
		resp2, err2 := cli.AuthExchange(ctx, panel.RegisterRequest{
			Code: code, PublicKey: kp.PublicKey, PresharedKey: psk,
			DeviceName: name, Platform: runtime.GOOS,
		})
		if err2 != nil {
			return err
		}
		resp = resp2
	}
	st := &store.State{
		PanelURL: panelURL, DeviceToken: resp.DeviceToken,
		UserID: resp.UserID, Username: resp.Username,
		DeviceID: resp.DeviceID, DeviceName: name,
		PrivateKey: kp.PrivateKey, PublicKey: kp.PublicKey,
		PSK: psk, Fingerprint: resp.Fingerprint,
	}
	return store.Save(u.dir, st)
}
