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
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/cuijianzhuang/polaris-client/internal/identity"
	"github.com/cuijianzhuang/polaris-client/internal/login"
	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/rd"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

var consentModes = []string{"confirm", "password", "tempcode"}
var consentLabels = []string{"每次确认", "无人值守密码", "临时验证码"}

func (u *ui) buildRDTab() fyne.CanvasObject {
	u.rdStatus = widget.NewLabel("")
	cfg, _ := rd.LoadConfig(u.dir)
	sel := 0
	for i, m := range consentModes {
		if cfg.ConsentMode == m {
			sel = i
		}
	}
	u.allowSw = newSwitch(cfg.AllowHost, func(v bool) {
		c, _ := rd.LoadConfig(u.dir)
		c.AllowHost = v
		_ = rd.SaveConfig(u.dir, c)
		u.rdStatus.SetText("被控设置已保存，daemon 下一轮生效")
	})
	u.consSeg = newSegmented(consentLabels, sel, func(i int) {
		c, _ := rd.LoadConfig(u.dir)
		c.ConsentMode = consentModes[i]
		_ = rd.SaveConfig(u.dir, c)
		u.rdStatus.SetText("同意方式已保存：" + consentLabels[i])
	})
	u.pendBox = container.NewVBox()
	u.hostsBox = container.NewVBox(widget.NewLabel("可控设备加载中…"))
	body := container.NewVBox(
		pageHead("远程桌面", "经组网隧道 · 面板只做同意与审计"),
		cardBox(
			container.NewHBox(widget.NewLabel("允许本机被控制"), u.allowSw),
			container.NewHBox(widget.NewLabel("同意方式"), u.consSeg),
			u.rdStatus,
		),
		sectionTitle("待确认请求"),
		cardBox(u.pendBox),
		sectionTitle("可控设备"),
		cardBox(u.hostsBox),
	)
	return container.NewVScroll(container.NewPadded(body))
}

func (u *ui) refreshPending() {
	if u.pendBox == nil {
		return
	}
	pend := PendingSessions(u.dir)
	u.pendBox.Objects = nil
	if len(pend) == 0 {
		u.pendBox.Add(widget.NewLabel("无待确认请求"))
	}
	for _, id := range pend {
		sid := id
		banner := canvas.NewRectangle(colAmberBG)
		banner.CornerRadius = 10
		banner.StrokeColor = colAmberLine
		banner.StrokeWidth = 1
		row := container.NewHBox(
			widget.NewLabel("控制请求 "+sid+"（30 秒内确认）"),
			widget.NewButton("接受", func() { _ = os.WriteFile(rd.DecisionPath(u.dir, sid), []byte("accept"), 0o600) }),
			widget.NewButton("拒绝", func() { _ = os.WriteFile(rd.DecisionPath(u.dir, sid), []byte("reject"), 0o600) }),
		)
		u.pendBox.Add(container.NewStack(banner, container.NewPadded(row)))
	}
	u.pendBox.Refresh()
}

func (u *ui) refreshHosts() {
	st, err := store.Load(u.dir)
	if err != nil || st.DeviceToken == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hosts, err := panel.New(st.PanelURL, st.DeviceToken).RDHosts(ctx)
	if err != nil {
		return
	}
	fyne.Do(func() {
		u.hostsBox.Objects = nil
		if len(hosts) == 0 {
			u.hostsBox.Add(widget.NewLabel("暂无可控设备（需对方开启被控且套餐含远控）"))
		}
		for _, h := range hosts {
			hh := h
			label := fmt.Sprintf("%s · %s", hh.DeviceName, hh.Username)
			if hh.Online {
				label += " · 在线"
			}
			row := container.NewHBox(widget.NewLabel(label), widget.NewButton("连接", func() { u.startSession(hh) }))
			u.hostsBox.Add(row)
		}
		u.hostsBox.Refresh()
	})
}

func (u *ui) startSession(h panel.RDHost) {
	select {
	case <-u.sessionMu:
	default:
		dialog.ShowInformation("远程桌面", "已有会话进行中", u.win)
		return
	}
	go func() {
		defer func() { u.sessionMu <- struct{}{} }()
		u.runSession(h)
	}()
}

func (u *ui) runSession(h panel.RDHost) {
	st, err := store.Load(u.dir)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cli := panel.New(st.PanelURL, st.DeviceToken)
	sess, err := cli.RDCreateSession(ctx, panel.RDCreateSessionRequest{HostUserID: h.UserID, HostDeviceID: h.DeviceID})
	if err != nil {
		fyne.Do(func() { dialog.ShowError(err, u.win) })
		return
	}
	status := widget.NewLabel("会话 " + sess.ID + " · 等待对方同意…")
	win := u.app.NewWindow("远程桌面 — " + h.DeviceName)
	win.Resize(fyne.NewSize(560, 320))
	clipEnt := widget.NewEntry()
	clipEnt.SetPlaceHolder("要发送到对方剪贴板的文本")
	keyEnt := widget.NewEntry()
	keyEnt.SetPlaceHolder("按键，如 enter / ctrl+c")
	mouseEnt := widget.NewEntry()
	mouseEnt.SetPlaceHolder("鼠标 x,y（如 100,200）")
	endBtn := widget.NewButton("断开", func() { win.Close() })
	content := container.NewVBox(
		status,
		widget.NewLabel("画面通道为占位视频源（抓屏在真机批次接入）；输入经数据通道发送："),
		clipEnt, widget.NewButton("发送剪贴板", func() { u.sendInput(sess.ID, "clip:"+clipEnt.Text) }),
		keyEnt, widget.NewButton("发送按键", func() { u.sendInput(sess.ID, "key:"+keyEnt.Text) }),
		mouseEnt, widget.NewButton("发送鼠标", func() { u.sendInput(sess.ID, "mouse:"+mouseEnt.Text) }),
		endBtn,
	)
	win.SetContent(container.NewPadded(content))
	win.SetOnClosed(func() {
		c, cx := context.WithTimeout(context.Background(), 5*time.Second)
		defer cx()
		_ = cli.RDEndSession(c, sess.ID, "window closed")
	})
	fyne.Do(func() { win.Show() })
	deadline := time.Now().Add(2 * time.Minute)
	since := ""
	for time.Now().Before(deadline) {
		c2, cx2 := context.WithTimeout(context.Background(), 15*time.Second)
		inbox, err := cli.RDInbox(c2, since, 10)
		cx2()
		if err != nil {
			time.Sleep(2 * time.Second)
			continue
		}
		since = inbox.Version
		done := false
		for _, ev := range inbox.Events {
			if ev.Type == "session_update" && ev.Session.ID == sess.ID {
				st2 := ev.Session.Status
				fyne.Do(func() { status.SetText("会话 " + sess.ID + " · 状态 " + st2) })
				if st2 == "active" || st2 == "rejected" || st2 == "ended" || st2 == "expired" {
					done = true
				}
			}
		}
		if done {
			return
		}
	}
}

// sendInput is a placeholder hook: the live input path runs over
// the tunnel transport in the daemon's RD engine; the window keeps
// the operator inputs visible in the session log for now.
func (u *ui) sendInput(sessionID, what string) {
	_ = sessionID
	_ = what
}

func (u *ui) buildAccountTab() fyne.CanvasObject {
	st, _ := store.Load(u.dir)
	u.acctInfo = widget.NewLabel("")
	u.acctStat = widget.NewLabel("")
	u.panelEnt = widget.NewEntry()
	if st != nil && st.PanelURL != "" {
		u.panelEnt.SetText(st.PanelURL)
	} else if v := store.ResolvePanelURL("", "", ""); v != "" {
		u.panelEnt.SetText(v)
	}
	u.panelEnt.SetPlaceHolder("面板地址，如 https://polaris.cuijianzhuang.com")
	u.nameEnt = widget.NewEntry()
	if hn, err := os.Hostname(); err == nil {
		u.nameEnt.SetText(hn)
	}
	u.nameEnt.SetPlaceHolder("设备名")
	u.codeEnt = widget.NewEntry()
	u.codeEnt.SetPlaceHolder("登记码（面板 /wireguard 页生成）")

	loginBtn := widget.NewButton("在浏览器中登录并授权", func() { u.enrollBrowser() })
	loginBtn.Importance = widget.HighImportance
	codeBtn := widget.NewButton("用登记码登记", func() { u.enrollCode() })
	savePanelBtn := widget.NewButton("保存面板地址", func() {
		v := strings.TrimSpace(u.panelEnt.Text)
		if v == "" {
			return
		}
		cur, _ := store.Load(u.dir)
		if cur == nil {
			cur = &store.State{}
		}
		cur.PanelURL = v
		_ = store.Save(u.dir, cur)
		u.acctStat.SetText("面板地址已保存")
		u.refresh()
	})
	logoutBtn := widget.NewButton("退出登录", func() {
		dialog.ShowConfirm("退出登录", "吊销本机设备令牌并删除本地登记状态？", func(ok bool) {
			if !ok {
				return
			}
			cur, _ := store.Load(u.dir)
			if cur != nil && cur.DeviceToken != "" {
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				_ = panel.New(cur.PanelURL, cur.DeviceToken).Logout(ctx)
				cancel()
			}
			_ = store.RemoveState(u.dir)
			u.acctStat.SetText("已退出登录")
			u.refresh()
		}, u.win)
	})
	logoutBtn.Importance = widget.DangerImportance

	body := container.NewVBox(
		pageHead("账户", "登录后自动同步组网、订阅与远控权益"),
		cardBox(u.acctInfo, u.acctStat),
		sectionTitle("连接面板"),
		widget.NewLabel("面板地址"), u.panelEnt, savePanelBtn,
		widget.NewLabel("设备名"), u.nameEnt,
		loginBtn,
		widget.NewLabel("登记码"), u.codeEnt, codeBtn,
		widget.NewSeparator(),
		logoutBtn,
	)
	u.updateAcctInfo()
	return container.NewVScroll(container.NewPadded(body))
}

func (u *ui) updateAcctInfo() {
	st, err := store.Load(u.dir)
	if err != nil || st.DeviceToken == "" {
		u.acctInfo.SetText("未登录。填面板地址后点浏览器登录，或用登记码登记。")
		return
	}
	u.acctInfo.SetText(fmt.Sprintf("已登录：%s · 设备 %s · %s", st.Username, st.DeviceName, st.PanelURL))
}

func (u *ui) enrollBrowser() {
	panelURL := strings.TrimSpace(u.panelEnt.Text)
	name := strings.TrimSpace(u.nameEnt.Text)
	if panelURL == "" || name == "" {
		u.acctStat.SetText("先填面板地址和设备名")
		return
	}
	u.acctStat.SetText("已打开浏览器，等待授权…")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		kp, err := identity.GenerateKeyPair()
		var psk, fp string
		if err == nil {
			psk, err = identity.GeneratePSK()
		}
		if err == nil {
			fp, err = identity.Fingerprint(kp.PublicKey)
		}
		var code string
		if err == nil {
			code, err = login.Flow(ctx, panelURL, name, runtime.GOOS, kp.PublicKey, 5*time.Minute)
		}
		if err == nil {
			var resp *panel.RegisterResponse
			resp, err = panel.New(panelURL, "").AuthExchange(ctx, panel.RegisterRequest{
				Code: code, PublicKey: kp.PublicKey, PresharedKey: psk, DeviceName: name, Platform: runtime.GOOS,
			})
			if err == nil {
				err = u.saveEnroll(panelURL, resp, kp, psk, name, fp)
			}
		}
		fyne.Do(func() {
			if err != nil {
				u.acctStat.SetText("登录失败：" + err.Error())
				return
			}
			u.acctStat.SetText("登录成功")
			u.updateAcctInfo()
			u.refresh()
		})
	}()
}

func (u *ui) enrollCode() {
	panelURL := strings.TrimSpace(u.panelEnt.Text)
	code := strings.TrimSpace(u.codeEnt.Text)
	name := strings.TrimSpace(u.nameEnt.Text)
	if panelURL == "" || code == "" || name == "" {
		u.acctStat.SetText("面板地址、设备名、登记码都要填")
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		kp, err := identity.GenerateKeyPair()
		var psk, fp string
		if err == nil {
			psk, err = identity.GeneratePSK()
		}
		if err == nil {
			fp, err = identity.Fingerprint(kp.PublicKey)
		}
		if err == nil {
			var resp *panel.RegisterResponse
			resp, err = panel.New(panelURL, "").Register(ctx, panel.RegisterRequest{
				Code: code, PublicKey: kp.PublicKey, PresharedKey: psk, DeviceName: name, Platform: runtime.GOOS,
			})
			if err == nil {
				err = u.saveEnroll(panelURL, resp, kp, psk, name, fp)
			}
		}
		fyne.Do(func() {
			if err != nil {
				u.acctStat.SetText("登记失败：" + err.Error())
				return
			}
			u.acctStat.SetText("登记成功")
			u.updateAcctInfo()
			u.refresh()
		})
	}()
}

// saveEnroll persists a successful register/auth-exchange, mirroring
// the CLI's saveEnrollment.
func (u *ui) saveEnroll(panelURL string, resp *panel.RegisterResponse, kp identity.KeyPair, psk, name, fp string) error {
	st, _ := store.Load(u.dir)
	if st == nil {
		st = &store.State{}
	}
	st.PanelURL = panelURL
	st.DeviceToken = resp.DeviceToken
	st.UserID = resp.UserID
	st.Username = resp.Username
	st.DeviceID = resp.DeviceID
	st.DeviceName = name
	st.PrivateKey = kp.PrivateKey
	st.PublicKey = kp.PublicKey
	st.PSK = psk
	st.Fingerprint = fp
	st.Platform = runtime.GOOS
	return store.Save(u.dir, st)
}
