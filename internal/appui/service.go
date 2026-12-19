package appui

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/identity"
	"github.com/cuijianzhuang/polaris-client/internal/landisc"
	"github.com/cuijianzhuang/polaris-client/internal/login"
	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/proxy"
	"github.com/cuijianzhuang/polaris-client/internal/rd"
	"github.com/cuijianzhuang/polaris-client/internal/selfupdate"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// Service is the toolkit-free backend of the desktop app (Wails
// binds the App wrapper around it). All state lives in the shared
// client directory, same files the daemon and CLI use.
type Service struct {
	Dir     string
	Version string
	// DefaultPanelURL is the panel address stamped into release
	// builds (main.defaultPanelURL); it prefills the account page
	// when the user has not saved an address yet. A saved address
	// always wins (see PanelURL).
	DefaultPanelURL string

	mu        sync.Mutex
	enroll    string // last enrollment status line
	sessions  map[string]string
	viewer    *rdViewer
	fileMu    sync.Mutex
	fileState fileTransferState
	// portal is the in-flight in-app sign-in (e-mail code step 1
	// keeps its cookie jar for step 2); portalKey is panelURL+email.
	portal    *login.Portal
	portalKey string
}

func NewService(dir, version string) *Service {
	return &Service{Dir: dir, Version: version, sessions: map[string]string{}}
}

// --- snapshot & simple actions ---

func (s *Service) Snapshot() Snapshot {
	snap := LoadSnapshot(s.Dir)
	if snap.PanelURL == "" {
		// The settings page reads the address from the snapshot:
		// fall back to the release-stamped default so a fresh
		// install shows it instead of a dash (PanelURL does the
		// same for the account page).
		snap.PanelURL = s.DefaultPanelURL
	}
	s.mu.Lock()
	snap.EnrollStatus = s.enroll
	s.mu.Unlock()
	return snap
}

// cmd sends a command to the daemon over its socket; when no
// daemon answers it runs the file fallback so the change still
// lands (the daemon picks it up on its next poll).
func (s *Service) cmd(method string, params any, fallback func() error) error {
	if reply, ok := store.SendCommand(s.Dir, method, params); ok {
		if reply.OK {
			return nil
		}
		return fmt.Errorf("%s", reply.Error)
	}
	return fallback()
}

// SetProxyAllowLAN flips the LAN-sharing marker; the daemon
// restarts the proxy with the new listen address.
func (s *Service) SetProxyAllowLAN(v bool) error {
	return s.cmd("proxy.setAllowLAN", map[string]bool{"On": v}, func() error {
		return store.SetProxyAllowLAN(s.Dir, v)
	})
}

func (s *Service) SetSuspended(v bool) {
	_ = s.cmd("proxy.setSuspended", map[string]bool{"On": v}, func() error {
		return store.SetSuspended(s.Dir, v)
	})
}

func (s *Service) SetProxyMode(mode string) error {
	if mode != "system" && mode != "tun" {
		return fmt.Errorf("unknown proxy mode %q", mode)
	}
	return s.cmd("proxy.setMode", map[string]string{"Mode": mode}, func() error {
		return store.SetProxyMode(s.Dir, mode)
	})
}

func (s *Service) SetPreferredInbound(id string) error {
	return s.cmd("mesh.setPreferred", map[string]string{"InboundID": id}, func() error {
		return store.SetPreferredInbound(s.Dir, id)
	})
}

func (s *Service) PanelURL() string {
	st, _ := store.Load(s.Dir)
	return store.ResolvePanelURL("", st.PanelURL, s.DefaultPanelURL)
}

// PortalURL is the user-center address for opening in a browser:
// the panel origin's root is not a page (on the subscription host
// it 404s), the portal lives at /u.
func (s *Service) PortalURL() string {
	u := strings.TrimRight(s.PanelURL(), "/")
	if u == "" || strings.HasSuffix(u, "/u") {
		return u
	}
	return u + "/u"
}

func (s *Service) SavePanelURL(v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		return fmt.Errorf("empty panel address")
	}
	st, _ := store.Load(s.Dir)
	if st == nil {
		st = &store.State{}
	}
	st.PanelURL = v
	return store.Save(s.Dir, st)
}

// --- enrollment ---

func (s *Service) setEnroll(msg string) {
	s.mu.Lock()
	s.enroll = msg
	s.mu.Unlock()
}

func (s *Service) saveEnroll(panelURL string, resp *panel.RegisterResponse, kp identity.KeyPair, psk, name, fp string) error {
	st, _ := store.Load(s.Dir)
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
	if err := store.Save(s.Dir, st); err != nil {
		return err
	}
	// Pull the plan & entitlements right away so the account page
	// shows them without waiting for the daemon's next sync.
	s.refreshMe(panelURL, resp.DeviceToken)
	return nil
}

// refreshMe fetches /wg-client/me with an explicit panel + token
// (used right after enrollment, before the state file is the
// source of truth for a client).
func (s *Service) refreshMe(panelURL, token string) {
	s.fetchMe(panel.New(panelURL, token))
}

// RefreshMe re-fetches the plan & entitlements for the enrolled
// user into me.json. Best-effort: an older panel without the
// endpoint leaves the cached copy untouched.
func (s *Service) RefreshMe() {
	c, err := s.client()
	if err != nil {
		return
	}
	s.fetchMe(c)
}

func (s *Service) fetchMe(c *panel.Client) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	me, err := c.Me(ctx)
	if err != nil || me == nil {
		return
	}
	_ = store.WriteMeInfo(s.Dir, store.MeInfo{
		UserID: me.UserID, Username: me.Username, AccountExpiresAt: me.AccountExpiresAt,
		PlanName: me.Plan.Name, PlanNext: me.Plan.Next, PlanStatus: me.Plan.Status,
		PlanUploadBytes: me.Plan.UploadBytes, PlanDownloadBytes: me.Plan.DownloadBytes,
		PlanTotalBytes: me.Plan.TotalBytes, PlanExpiresAt: me.Plan.ExpiresAt, PlanSpeedNote: me.Plan.SpeedNote,
		RemoteDesktop: me.Entitlements.RemoteDesktop, RemoteDesktopMaxSessions: me.Entitlements.RemoteDesktopMaxSessions,
		FetchedAt: time.Now().Unix(),
	})
}

// EnrollBrowser runs the browser authorization flow (blocks until
// approval or timeout); call it from a goroutine in the UI layer.
func (s *Service) EnrollBrowser(panelURL, name string) {
	s.setEnroll("已打开浏览器，等待授权…")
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
			err = s.saveEnroll(panelURL, resp, kp, psk, name, fp)
		}
	}
	if err != nil {
		s.setEnroll("登录失败：" + err.Error())
		return
	}
	s.setEnroll("登录成功")
}

// directExchange finishes an in-app sign-in: the portal session
// approves this device and the returned code is exchanged for a
// device token, exactly like the browser flow's second half.
func (s *Service) directExchange(ctx context.Context, portal *login.Portal, panelURL, name string) error {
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
		code, err = portal.AuthorizeConfirm(ctx, name, runtime.GOOS, kp.PublicKey)
	}
	if err != nil {
		return err
	}
	resp, err := panel.New(panelURL, "").AuthExchange(ctx, panel.RegisterRequest{
		Code: code, PublicKey: kp.PublicKey, PresharedKey: psk, DeviceName: name, Platform: runtime.GOOS,
	})
	if err != nil {
		return err
	}
	return s.saveEnroll(panelURL, resp, kp, psk, name, fp)
}

// EnrollDirectPassword signs in with the user-center account
// password, in-app (no browser round trip).
func (s *Service) EnrollDirectPassword(panelURL, name, username, password string) {
	s.setEnroll("登录中…")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	portal := login.NewPortal(panelURL)
	err := portal.PasswordLogin(ctx, username, password)
	if err == nil {
		err = s.directExchange(ctx, portal, panelURL, name)
	}
	if err != nil {
		s.setEnroll("登录失败：" + err.Error())
		return
	}
	s.setEnroll("登录成功")
}

// EnrollDirectEmailSend is step 1 of the in-app e-mail sign-in: it
// asks the panel to mail a code and keeps the portal (cookie jar)
// for step 2.
func (s *Service) EnrollDirectEmailSend(panelURL, email string) {
	s.setEnroll("发送验证码中…")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	portal := login.NewPortal(panelURL)
	if err := portal.EmailCode(ctx, email); err != nil {
		s.setEnroll("发送失败：" + err.Error())
		return
	}
	s.mu.Lock()
	s.portal, s.portalKey = portal, panelURL+"\n"+email
	s.mu.Unlock()
	s.setEnroll("验证码已发送，请输入邮箱收到的 6 位验证码")
}

// EnrollDirectEmailLogin is step 2: verify the code in the same
// portal session, then approve + exchange.
func (s *Service) EnrollDirectEmailLogin(panelURL, name, email, code string) {
	s.setEnroll("登录中…")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s.mu.Lock()
	portal := s.portal
	if portal == nil || s.portalKey != panelURL+"\n"+email {
		portal = login.NewPortal(panelURL)
	}
	s.mu.Unlock()
	err := portal.EmailVerify(ctx, email, code)
	if err == nil {
		err = s.directExchange(ctx, portal, panelURL, name)
	}
	if err != nil {
		s.setEnroll("登录失败：" + err.Error())
		return
	}
	s.mu.Lock()
	s.portal, s.portalKey = nil, ""
	s.mu.Unlock()
	s.setEnroll("登录成功")
}

// EnrollCode registers with a one-time registration code.
func (s *Service) EnrollCode(panelURL, name, code string) {
	s.setEnroll("登记中…")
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
			err = s.saveEnroll(panelURL, resp, kp, psk, name, fp)
		}
	}
	if err != nil {
		s.setEnroll("登记失败：" + err.Error())
		return
	}
	s.setEnroll("登记成功")
}

func (s *Service) Logout() error {
	st, _ := store.Load(s.Dir)
	if st != nil && st.DeviceToken != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		_ = panel.New(st.PanelURL, st.DeviceToken).Logout(ctx)
		cancel()
	}
	store.RemoveMeInfo(s.Dir)
	return store.RemoveState(s.Dir)
}

// --- remote desktop ---

func (s *Service) RDConfig() rd.Config {
	cfg, _ := rd.LoadConfig(s.Dir)
	return cfg
}

// SetRDPermissions flips the per-session host permissions
// (input/clipboard); the daemon picks them up within its 15 s
// supervision cycle, including mid-session.
func (s *Service) SetRDPermissions(input, clipboard, file bool) error {
	cfg, _ := rd.LoadConfig(s.Dir)
	cfg.AllowInput = &input
	cfg.AllowClipboard = &clipboard
	cfg.AllowFile = &file
	return s.cmd("rd.setConfig", cfg, func() error {
		return rd.SaveConfig(s.Dir, cfg)
	})
}

func (s *Service) SetRDConfig(allow bool, mode string) error {
	cfg, _ := rd.LoadConfig(s.Dir)
	cfg.AllowHost = allow
	if mode != "" {
		cfg.ConsentMode = mode
	}
	return s.cmd("rd.setConfig", cfg, func() error {
		return rd.SaveConfig(s.Dir, cfg)
	})
}

// RDPanelSettings reads the panel's view of this device's RD
// state (allowHost as the panel believes it, whether an access
// password is set, temp-code expiry).
func (s *Service) RDPanelSettings() (*panel.RDSettings, error) {
	var out *panel.RDSettings
	err := s.panelCall(func(cli *panel.Client) error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var err error
		out, err = cli.RDSettings(ctx)
		return err
	})
	return out, err
}

// SetRDAccessPassword sets the unattended password on the panel
// (the panel stores only a hash; nothing is kept locally).
func (s *Service) SetRDAccessPassword(pw string) error {
	if len(pw) < 4 {
		return fmt.Errorf("密码至少 4 位")
	}
	return s.panelCall(func(cli *panel.Client) error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := cli.UpdateRDSettings(ctx, panel.RDSettingsUpdate{AccessPassword: &pw})
		return err
	})
}

// SetRDTempCode generates a fresh 6-digit temporary code on the
// panel (10 minutes) and returns it for display.
func (s *Service) SetRDTempCode() (string, error) {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	code := fmt.Sprintf("%06d", (int(b[0])<<16|int(b[1])<<8|int(b[2]))%1000000)
	minutes := 10
	err := s.panelCall(func(cli *panel.Client) error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := cli.UpdateRDSettings(ctx, panel.RDSettingsUpdate{TempCode: &code, TempCodeMinutes: &minutes})
		return err
	})
	if err != nil {
		return "", err
	}
	return code, nil
}

// OpenRDSettingsPane opens the macOS System Settings privacy
// pane for a missing TCC grant ("screen" | "accessibility").
// The grant target is the daemon binary (snapshot.rdPermSubject),
// not this app; the UI says so next to the buttons.
func (s *Service) OpenRDSettingsPane(pane string) error {
	var u string
	switch pane {
	case "screen":
		u = "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture"
	case "accessibility":
		u = "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"
	default:
		return fmt.Errorf("unknown settings pane %q", pane)
	}
	return openURL(u)
}

func (s *Service) Pending() []string { return PendingSessions(s.Dir) }

func (s *Service) RespondPending(sessionID string, accept bool) error {
	v := "reject"
	if accept {
		v = "accept"
	}
	return os.WriteFile(rd.DecisionPath(s.Dir, sessionID), []byte(v), 0o600)
}

func (s *Service) client() (*panel.Client, error) {
	cli, _, err := s.clientWithToken()
	return cli, err
}

func (s *Service) clientWithToken() (*panel.Client, string, error) {
	st, err := store.Load(s.Dir)
	if err != nil || st.DeviceToken == "" {
		return nil, "", fmt.Errorf("尚未登录：请先在账户页登录本设备")
	}
	// Same panel-address resolution as the daemon: the stored
	// address alone can point at a stale host after a migration
	// the env override already knows about.
	return panel.New(store.EffectivePanelURL(st), st.DeviceToken), st.DeviceToken, nil
}

// friendlyPanelErr turns panel auth failures into an actionable
// Chinese message. A bare "device token rejected" toast (field
// failure 2026-12-20, Mac controller) tells the user nothing
// about the fix: the token was rotated/revoked (re-login mints a
// new one and revokes the old), so sign in again on this device.
func friendlyPanelErr(err error) error {
	switch {
	case errors.Is(err, panel.ErrUnauthorized):
		return fmt.Errorf("设备令牌已被面板拒绝（可能已重新登录或令牌被吊销）：请在账户页退出后重新登录本设备，再重试")
	case errors.Is(err, panel.ErrRevoked):
		return fmt.Errorf("本设备已被面板吊销：请在账户页重新登录本设备，再重试")
	default:
		return err
	}
}

// panelCall runs fn with a fresh panel client. On a token
// rejection it reloads the state file once and retries when the
// on-disk token changed under us (re-login in another window /
// daemon rotation racing this call) — the app reads state per
// call, but a rotation between load and request still 401s.
// A rejection that survives the retry becomes friendlyPanelErr.
func (s *Service) panelCall(fn func(cli *panel.Client) error) error {
	cli, token, err := s.clientWithToken()
	if err != nil {
		return err
	}
	err = fn(cli)
	if errors.Is(err, panel.ErrUnauthorized) || errors.Is(err, panel.ErrRevoked) {
		if cli2, token2, err2 := s.clientWithToken(); err2 == nil && token2 != token {
			log.Printf("rd: device token rotated on disk; retrying panel call with the fresh login")
			err = fn(cli2)
		}
	}
	return friendlyPanelErr(err)
}

// --- OpenVPN profiles (multi-inbound selection) ---

// OVPNProfiles lists the stored OpenVPN profiles and the one the
// daemon will connect with. The legacy single profile migrates to
// the name "default" on first read.
func (s *Service) OVPNProfiles() (names []string, selected string) {
	store.MigrateLegacyOVPNProfile(s.Dir)
	names = store.ListOVPNProfiles(s.Dir)
	if names == nil {
		names = []string{}
	}
	return names, store.SelectedOVPNProfile(s.Dir)
}

// OVPNSelect switches the active OpenVPN profile; the daemon
// notices within seconds and reconnects with the new one.
func (s *Service) OVPNSelect(name string) error {
	store.MigrateLegacyOVPNProfile(s.Dir)
	return store.SetSelectedOVPNProfile(s.Dir, name)
}

// OVPNSave imports a profile from pasted .ovpn content and selects
// it. The sanity check mirrors the CLI's: a client profile carries
// a remote or client directive.
func (s *Service) OVPNSave(name, content string) error {
	if !strings.Contains(content, "remote ") && !strings.Contains(content, "client") {
		return fmt.Errorf("内容不像 OpenVPN 客户端配置（缺少 remote/client 指令）")
	}
	if err := store.SaveOVPNProfile(s.Dir, strings.TrimSpace(name), []byte(content)); err != nil {
		return err
	}
	return store.SetSelectedOVPNProfile(s.Dir, strings.TrimSpace(name))
}

// OVPNDelete removes one stored profile.
func (s *Service) OVPNDelete(name string) error {
	return store.DeleteOVPNProfile(s.Dir, name)
}

// --- Proxy node selection & split rules ---

func (s *Service) clashEndpoint() string {
	if ps, ok := store.ReadProxyStatus(s.Dir); ok && ps.ClashAPI != "" {
		return ps.ClashAPI
	}
	return proxy.DefaultClashAPI
}

// ProxyGroups lists the running sing-box's selector groups for
// the node picker. An error means the proxy is not running (or
// its config exposes no Clash API).
func (s *Service) ProxyGroups() ([]proxy.ClashGroup, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	return proxy.FetchGroups(ctx, s.clashEndpoint())
}

// ProxySelect switches one selector group to the named node.
func (s *Service) ProxySelect(group, name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	return proxy.SelectNode(ctx, s.clashEndpoint(), group, name)
}

// ProxyDelay probes one node's latency via the Clash API.
func (s *Service) ProxyDelay(name string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return proxy.NodeDelay(ctx, s.clashEndpoint(), name)
}

// ProxyRules returns the local split-routing rules.
func (s *Service) ProxyRules() []store.ProxyRule {
	rules := store.ReadProxyRules(s.Dir)
	if rules == nil {
		rules = []store.ProxyRule{}
	}
	return rules
}

var proxyRuleTypes = map[string]bool{
	"domain": true, "domain-suffix": true, "domain-keyword": true, "ip-cidr": true,
}

// ProxyRuleAdd validates and appends one split rule. The daemon
// restarts the proxy cycle on the file change, so the rule takes
// effect within seconds.
func (s *Service) ProxyRuleAdd(typ, value, action string) error {
	value = strings.TrimSpace(value)
	if !proxyRuleTypes[typ] {
		return fmt.Errorf("未知规则类型 %q", typ)
	}
	if action != "proxy" && action != "direct" && action != "block" {
		return fmt.Errorf("未知动作 %q", action)
	}
	if value == "" || len(value) > 253 || strings.ContainsAny(value, " \t") {
		return fmt.Errorf("规则值不合法")
	}
	if typ == "ip-cidr" {
		if _, _, err := net.ParseCIDR(value); err != nil && net.ParseIP(value) == nil {
			return fmt.Errorf("%q 不是合法的 IP 或 CIDR", value)
		}
	}
	rules := store.ReadProxyRules(s.Dir)
	for _, r := range rules {
		if r.Type == typ && r.Value == value && r.Action == action {
			return fmt.Errorf("这条规则已存在")
		}
	}
	rules = append(rules, store.ProxyRule{Type: typ, Value: value, Action: action})
	if err := store.WriteProxyRules(s.Dir, rules); err != nil {
		return err
	}
	_, _ = store.SendCommand(s.Dir, "proxy.rulesChanged", nil)
	return nil
}

// ProxyRuleDelete removes the rule matching the triple.
func (s *Service) ProxyRuleDelete(typ, value, action string) error {
	rules := store.ReadProxyRules(s.Dir)
	out := rules[:0]
	found := false
	for _, r := range rules {
		if r.Type == typ && r.Value == value && r.Action == action {
			found = true
			continue
		}
		out = append(out, r)
	}
	if !found {
		return fmt.Errorf("规则不存在")
	}
	if err := store.WriteProxyRules(s.Dir, out); err != nil {
		return err
	}
	_, _ = store.SendCommand(s.Dir, "proxy.rulesChanged", nil)
	return nil
}

func (s *Service) RDHosts() ([]panel.RDHost, error) {
	var hosts []panel.RDHost
	panelErr := s.panelCall(func(cli *panel.Client) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var err error
		hosts, err = cli.RDHosts(ctx)
		return err
	})
	hosts = mergeLANHosts(hosts, s.lanPeers())
	recent := store.ReadRDRecent(s.Dir)
	for i := range hosts {
		hosts[i].LastConnectedAt = recent[hosts[i].DeviceID]
	}
	if len(hosts) == 0 && panelErr != nil {
		return nil, panelErr
	}
	return hosts, nil
}

// lanPeers reads the daemon's LAN discovery table, keeping only
// entries heard within the discovery freshness window.
func (s *Service) lanPeers() []store.LANPeer {
	peers, ok := store.ReadLANPeers(s.Dir)
	if !ok {
		return nil
	}
	cutoff := time.Now().Add(-landisc.Freshness).Unix()
	out := peers[:0]
	for _, p := range peers {
		if p.LastSeen >= cutoff {
			out = append(out, p)
		}
	}
	return out
}

// mergeLANHosts folds LAN discovery into the panel's host list: a
// panel host heard on the LAN just now is online and flagged; a
// device heard ONLY on the LAN (the panel call failed, or it is
// not in the entitled host list) is appended so it can still be
// found and connected by its device ID. Panel data wins every
// field it provides.
func mergeLANHosts(hosts []panel.RDHost, peers []store.LANPeer) []panel.RDHost {
	if len(peers) == 0 {
		return hosts
	}
	byID := map[string]int{}
	for i, h := range hosts {
		byID[h.DeviceID] = i
	}
	for _, p := range peers {
		if i, ok := byID[p.DeviceID]; ok {
			hosts[i].Online = true
			hosts[i].LAN = true
			hosts[i].LANAddr = p.Addr
			continue
		}
		hosts = append(hosts, panel.RDHost{
			UserID: p.UserID, Username: p.Username,
			DeviceID: p.DeviceID, DeviceName: p.DeviceName,
			Online: true, LAN: true, LANAddr: p.Addr,
		})
	}
	return hosts
}

// RDConnect creates a session and tracks its status from the panel
// inbox in the background; RDSessionStatus reads the latest state.
// RDConnect starts a session with a known host. credential, when
// given, is the host's unattended password OR temporary code —
// the app offers one field for both, so the value is sent in
// both slots; the panel validates only the one matching the
// host's consent mode and ignores the other.
func (s *Service) RDConnect(hostUserID, hostDeviceID, credential string) (string, error) {
	var sess *panel.RDSessionView
	var cli *panel.Client
	err := s.panelCall(func(c *panel.Client) error {
		cli = c
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var err error
		sess, err = c.RDCreateSession(ctx, panel.RDCreateSessionRequest{
			HostUserID: hostUserID, HostDeviceID: hostDeviceID,
			AccessPassword: credential, TempCode: credential,
		})
		return err
	})
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.sessions[sess.ID] = sess.Status
	s.mu.Unlock()
	store.RecordRDRecent(s.Dir, hostDeviceID)
	go s.watchSession(cli, sess.ID)
	return sess.ID, nil
}

// rdTerminalStatus reports whether a panel session status ends
// the session. "timeout" (consent window closed) and
// "terminated" are terminal too — missing them left the
// controller polling a dead session forever.
func rdTerminalStatus(status string) bool {
	switch status {
	case "rejected", "ended", "expired", "timeout", "terminated":
		return true
	}
	return false
}

func (s *Service) watchSession(cli *panel.Client, id string) {
	// Keep watching past "accepted"/"active": returning there
	// froze the controller's view at active, so a host-side
	// timeout/end never reached the UI and the viewer sat black
	// on "正在建立画面" while the panel had closed the session.
	deadline := time.Now().Add(12 * time.Hour)
	since := ""
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		inbox, err := cli.RDInbox(ctx, since, 10)
		cancel()
		if err != nil {
			if errors.Is(err, panel.ErrUnauthorized) || errors.Is(err, panel.ErrRevoked) {
				// Token rotated under the watcher: rebuild the
				// client from disk once; if the fresh token is
				// also rejected, surface it as a terminal
				// status instead of polling a dead session.
				if cli2, err2 := s.client(); err2 == nil {
					cli = cli2
					continue
				}
				log.Printf("rd: session %s watch: %v", id, friendlyPanelErr(err))
				s.mu.Lock()
				s.sessions[id] = "unauthorized"
				s.mu.Unlock()
				return
			}
			time.Sleep(2 * time.Second)
			continue
		}
		since = inbox.Version
		for _, ev := range inbox.Events {
			if ev.Type == "session_update" && ev.Session.ID == id {
				s.mu.Lock()
				s.sessions[id] = ev.Session.Status
				s.mu.Unlock()
				if rdTerminalStatus(ev.Session.Status) {
					return
				}
			}
		}
	}
}

// RDConnectByID starts a session against a device ID whose
// owner this client does not know (another user's device): the
// panel resolves the account from the ID alone.
func (s *Service) RDConnectByID(deviceID, credential string) (string, error) {
	var sess *panel.RDSessionView
	var cli *panel.Client
	err := s.panelCall(func(c *panel.Client) error {
		cli = c
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var err error
		sess, err = c.RDConnectByID(ctx, panel.RDConnectByIDRequest{
			DeviceID: deviceID, AccessPassword: credential, TempCode: credential,
		})
		return err
	})
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.sessions[sess.ID] = sess.Status
	s.mu.Unlock()
	store.RecordRDRecent(s.Dir, deviceID)
	go s.watchSession(cli, sess.ID)
	return sess.ID, nil
}

func (s *Service) RDSessionStatus(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[id]
}

func (s *Service) RDEnd(id string) {
	cli, err := s.client()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = cli.RDEndSession(ctx, id, "closed from app")
}

// --- updates ---

// CheckUpdate asks the panel's client-update feed for a newer
// release of the client binaries (same feed the daemon watches).
func (s *Service) CheckUpdate() (string, error) {
	cli, _ := s.client()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	feed, err := selfupdate.ResolveFeed(ctx, cli)
	if err != nil {
		return "", err
	}
	if feed == nil || feed.Version == "" {
		return "检查不了更新（更新源暂无信息）", nil
	}
	if selfupdate.Available(s.Version, feed) != nil {
		return "有新版本 " + feed.Version + " — 到设置页点「立即更新」即可在应用内升级", nil
	}
	return "已是最新版本", nil
}

// UpdateInfo reports structured update availability for the
// settings page (current version, latest version, if any).
func (s *Service) UpdateInfo() map[string]any {
	out := map[string]any{"current": s.Version, "latest": "", "available": false}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cli, _ := s.client()
	feed, err := selfupdate.ResolveFeed(ctx, cli)
	if err != nil || feed == nil || feed.Version == "" {
		return out
	}
	out["latest"] = feed.Version
	out["available"] = selfupdate.Available(s.Version, feed) != nil
	return out
}

// RequestUpdate drops an update request for the daemon, which
// performs the privileged install and reports via UpdateStatus.
func (s *Service) RequestUpdate() error {
	exe, _ := os.Executable()
	_ = store.WriteUpdateStatus(s.Dir, store.UpdateStatus{State: "requested", At: time.Now().Unix()})
	req := store.UpdateRequest{AppPath: exe, At: time.Now().Unix()}
	return s.cmd("update.request", req, func() error {
		return store.WriteUpdateRequest(s.Dir, req)
	})
}

// UpdateStatus reads the daemon's update progress report.
func (s *Service) UpdateStatus() map[string]any {
	st, ok := store.ReadUpdateStatus(s.Dir)
	if !ok {
		return map[string]any{"state": "idle"}
	}
	return map[string]any{"state": st.State, "version": st.Version, "detail": st.Detail}
}
