// Package daemon is the client's long-running core (foundation F0):
// it holds the control-plane sync for every joined inbound, renders
// relay-mode tunnels from peer snapshots and keeps endpoint reports
// flowing. Modules (proxy, remote desktop) plug into this foundation
// in later batches; C1 ships the mesh module only.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/direct"
	"github.com/cuijianzhuang/polaris-client/internal/identity"
	"github.com/cuijianzhuang/polaris-client/internal/landisc"
	"github.com/cuijianzhuang/polaris-client/internal/mesh"
	"github.com/cuijianzhuang/polaris-client/internal/natprobe"
	"github.com/cuijianzhuang/polaris-client/internal/ovpn"
	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/proxy"
	"github.com/cuijianzhuang/polaris-client/internal/rd"
	"github.com/cuijianzhuang/polaris-client/internal/selfupdate"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// Daemon wires state, panel client and per-inbound runners together.
type Daemon struct {
	Dir    string
	State  *store.State
	Client *panel.Client
	// Version is the running client's version (set by main); the
	// update watcher compares it against the panel feed.
	Version    string
	log        *log.Logger
	hub        *statusHub
	rdPerms    atomic.Value // [3]bool{input, clipboard, file}, refreshed by runRDHost
	cmdToken   string
	proxyWake  chan struct{}
	meshWake   chan struct{}
	ovpnWake   chan struct{}
	rdWake     chan struct{}
	updateWake chan struct{}
	nat        atomic.Value // string: cone | symmetric | unknown
}

// NATType returns the last NAT classification (STUN probe),
// "unknown" until the first probe lands.
func (d *Daemon) NATType() string {
	if v := d.nat.Load(); v != nil {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return "unknown"
}

func (d *Daemon) probeNAT(ctx context.Context) {
	refresh := func() {
		d.nat.Store(natprobe.Probe(nil, 3*time.Second))
	}
	refresh()
	t := time.NewTicker(30 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			refresh()
		}
	}
}

// New builds a daemon from a state directory.
func New(dir string, st *store.State, logger *log.Logger) *Daemon {
	if logger == nil {
		logger = log.Default()
	}
	return &Daemon{
		Dir:        dir,
		State:      st,
		Client:     panel.New(store.EffectivePanelURL(st), st.DeviceToken),
		log:        logger,
		proxyWake:  make(chan struct{}, 1),
		meshWake:   make(chan struct{}, 1),
		ovpnWake:   make(chan struct{}, 1),
		rdWake:     make(chan struct{}, 1),
		updateWake: make(chan struct{}, 1),
	}
}

// Run blocks until ctx ends or the panel revokes the device.
func (d *Daemon) Run(ctx context.Context) error {
	d.hub = newStatusHub(d.Version)
	d.initCommandToken()
	go ensureFirewallRules(d.log.Printf)
	go d.serveStatusSocket(ctx)
	// Heal a root-owned 0700 bin/ from older builds so the desktop
	// app (running as the user) can see and manage the kernels.
	_ = os.Chmod(filepath.Join(d.Dir, "bin"), 0o755)
	if !d.State.Registered() {
		return fmt.Errorf("not registered: run `polaris-client register` first")
	}
	// The proxy module is independent of mesh entitlement: start it
	// even when this device has no inbounds. A registered device can
	// pull its subscription with the device token; a pasted URL is
	// the fallback.
	if d.State.SubURL != "" || d.State.Registered() {
		go d.runProxy(ctx)
		go d.watchUpdates(ctx)
		go d.watchUpdateRequests(ctx)
		go d.syncMe(ctx)
		go d.syncDNS(ctx)
		go d.runOVPN(ctx)
		go d.probeNAT(ctx)
		go d.runRDHost(ctx)
		go d.runLANDiscovery(ctx)
	}
	inbounds, err := d.Client.Inbounds(ctx)
	if err != nil {
		return fmt.Errorf("list inbounds: %w", err)
	}
	if inbounds.Revoked {
		return panel.ErrRevoked
	}
	if len(inbounds.Inbounds) == 0 {
		d.log.Printf("no mesh inbounds available for this device yet; idling (sync will pick them up after re-register or entitlement change)")
		<-ctx.Done()
		return nil
	}
	var wg sync.WaitGroup
	errCh := make(chan error, len(inbounds.Inbounds))
	for i, in := range inbounds.Inbounds {
		wg.Add(1)
		go func(index int, in panel.Inbound) {
			defer wg.Done()
			if err := d.runInbound(ctx, index, in); err != nil {
				errCh <- err
			}
		}(i, in)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-ctx.Done():
		return nil
	case err := <-errCh:
		return err
	case <-done:
		return nil
	}
}

// runProxy supervises the PX0 proxy module for the daemon's
// lifetime: external sing-box + OS system proxy. Failures are logged
// and never take the mesh module down with them (plan §7 isolation).
func (d *Daemon) runProxy(ctx context.Context) {
	for ctx.Err() == nil {
		if store.Suspended(d.Dir) {
			if !sleepWake(ctx, 3*time.Second, d.proxyWake) {
				return
			}
			continue
		}
		bin, err := proxy.FindSingBox(d.Dir, "")
		if err != nil {
			d.log.Printf("proxy: sing-box not present, downloading pinned v%s…", proxy.SingBoxVersion)
			bin, err = proxy.EnsureSingBox(ctx, d.Dir)
			if err != nil {
				d.log.Printf("proxy module idle: %v", err)
				if !sleepCtx(ctx, 60*time.Second) {
					return
				}
				continue
			}
			d.log.Printf("proxy: sing-box v%s ready at %s", proxy.SingBoxVersion, bin)
		}
		mode := store.ProxyMode(d.Dir)
		lan := store.ProxyAllowLAN(d.Dir)
		rulesStamp := store.ProxyRulesStamp(d.Dir)
		subCtx, cancel := context.WithCancel(ctx)
		if mode == "system" {
			if err := proxy.ApplySysProxy(true); err != nil {
				d.log.Printf("proxy: set system proxy: %v", err)
			}
		} else {
			d.log.Printf("proxy: TUN mode (PX1); system proxy left untouched")
		}
		// Watch for live mode/suspend changes and restart the
		// proxy cycle when they land.
		go func() {
			t := time.NewTicker(3 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-subCtx.Done():
					return
				case <-d.proxyWake:
					cancel()
					return
				case <-t.C:
					if store.ProxyMode(d.Dir) != mode || store.Suspended(d.Dir) || store.ProxyAllowLAN(d.Dir) != lan || store.ProxyRulesStamp(d.Dir) != rulesStamp {
						cancel()
						return
					}
				}
			}
		}()
		clashEP := ""
		r := &proxy.Runner{Bin: bin, ConfigDir: d.Dir, Logf: d.log.Printf,
			Fetch: func(ctx context.Context) ([]byte, error) {
				raw, err := d.fetchSubscription(ctx)
				if err != nil {
					d.reportProxyStatus(func(st *store.ProxyStatus) {
						st.Error = "订阅获取失败：" + err.Error()
					})
				} else {
					d.reportProxyStatus(func(st *store.ProxyStatus) {
						st.Configured = true
						st.Error = ""
					})
				}
				return raw, err
			},
			Mode:     func() string { return store.ProxyMode(d.Dir) },
			AllowLAN: func() bool { return store.ProxyAllowLAN(d.Dir) },
			Rules: func() []proxy.UserRule {
				stored := store.ReadProxyRules(d.Dir)
				out := make([]proxy.UserRule, 0, len(stored))
				for _, r := range stored {
					out = append(out, proxy.UserRule{Type: r.Type, Value: r.Value, Action: r.Action})
				}
				return out
			},
			ClashNotify: func(ep string) { clashEP = ep },
			Exclusions:  d.proxyExclusions,
			Report: func(running bool, mode string, err error) {
				d.reportProxyStatus(func(st *store.ProxyStatus) {
					st.Running = running
					st.Mode = mode
					st.ClashAPI = clashEP
					if running {
						st.Error = ""
					} else if err != nil {
						st.Error = err.Error()
					}
				})
			},
		}
		r.Supervise(subCtx, d.State.SubURL)
		cancel()
		_ = proxy.ApplySysProxy(false)
		if ctx.Err() != nil {
			return
		}
	}
}

// syncDNS keeps the OS resolver pointed at the mesh DNS servers
// (macOS networksetup) while inbounds are joined, and restores
// the previous setting on suspend/shutdown. No-op on platforms
// without OS-level integration.
func (d *Daemon) syncDNS(ctx context.Context) {
	if !mesh.Supported() {
		return
	}
	mgr := mesh.NewDNSManager()
	defer func() { _ = mgr.Restore() }()
	apply := func() {
		if store.Suspended(d.Dir) {
			_ = mgr.Restore()
			return
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		resp, err := d.Client.Inbounds(cctx)
		if err != nil {
			return
		}
		seen := map[string]bool{}
		var union []string
		for _, in := range resp.Inbounds {
			for _, s := range in.Hub.DNS {
				if !seen[s] {
					seen[s] = true
					union = append(union, s)
				}
			}
		}
		if len(union) == 0 {
			_ = mgr.Restore()
			return
		}
		if err := mgr.Apply(union); err != nil {
			d.log.Printf("dns: %v", err)
		}
	}
	apply()
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			apply()
		}
	}
}

// runOVPN supervises the OpenVPN module: active whenever a
// profile is stored and the client is not suspended.
func (d *Daemon) runOVPN(ctx context.Context) {
	loggedMissing := false
	store.MigrateLegacyOVPNProfile(d.Dir)
	for ctx.Err() == nil {
		if store.Suspended(d.Dir) {
			if !sleepCtx(ctx, 3*time.Second) {
				return
			}
			continue
		}
		profile, ok := store.ActiveOVPNProfilePath(d.Dir)
		if !ok {
			if !sleepCtx(ctx, 3*time.Second) {
				return
			}
			continue
		}
		fi, err := os.Stat(profile)
		if err != nil {
			if !sleepCtx(ctx, 3*time.Second) {
				return
			}
			continue
		}
		bin, err := ovpn.FindOpenVPN(d.Dir)
		if err != nil {
			if !loggedMissing {
				d.log.Printf("ovpn module idle: %v", err)
				loggedMissing = true
			}
			if !sleepCtx(ctx, 60*time.Second) {
				return
			}
			continue
		}
		loggedMissing = false
		subCtx, cancel := context.WithCancel(ctx)
		go func() {
			t := time.NewTicker(3 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-subCtx.Done():
					return
				case <-t.C:
					if store.Suspended(d.Dir) {
						cancel()
						return
					}
					// A profile switch (or replacing the active
					// profile's file) restarts openvpn onto the new
					// selection.
					np, nok := store.ActiveOVPNProfilePath(d.Dir)
					if !nok || np != profile {
						cancel()
						return
					}
					if nfi, err := os.Stat(profile); err != nil || !nfi.ModTime().Equal(fi.ModTime()) || nfi.Size() != fi.Size() {
						cancel()
						return
					}
				}
			}
		}()
		r := &ovpn.Runner{Bin: bin, ProfilePath: profile, AuthPath: store.OVPNAuthPath(d.Dir), Logf: d.log.Printf}
		r.Supervise(subCtx)
		cancel()
		if ctx.Err() != nil {
			return
		}

	}
}

// runRDHost supervises the remote-desktop host state: it keeps
// the panel's view of this device (allowHost + consent mode) in
// sync with rd-config.json and runs the host loop while hosting
// is allowed. The config is re-read every 15 s and re-reported
// on change, on failure (retry until it lands) and as a
// 5-minute heartbeat — a single failed report at daemon start
// (a DNS hiccup, say) must not leave the panel believing hosting
// is off while the app shows it on.
func (d *Daemon) runRDHost(ctx context.Context) {
	var mu sync.Mutex
	cfgNow := rd.Config{}
	cfgFn := func() rd.Config {
		mu.Lock()
		defer mu.Unlock()
		return cfgNow
	}
	started := false
	reported := "" // fingerprint of the last successful report
	var lastOK time.Time
	failing := false
	permLogged := ""
	var agentEnsured time.Time
	for ctx.Err() == nil {
		cfg, ok := rd.LoadConfig(d.Dir)
		d.rdPerms.Store([3]bool{cfg.InputAllowed(), cfg.ClipboardAllowed(), cfg.FileAllowed()})
		// macOS: capture/injection live in the user-session
		// host agent (the root daemon has no WindowServer
		// connection), and the agent probes/publishes its own
		// TCC grants. Probing here would report the root
		// daemon's (meaningless) grants and overwrite the
		// agent's. Keep the agent installed+running instead —
		// this also migrates in-app-updated installs, which
		// never re-run the pkg postinstall.
		if (runtime.GOOS == "darwin" || runtime.GOOS == "windows") && cfg.AllowHost && time.Since(agentEnsured) > time.Minute {
			agentEnsured = time.Now()
			if err := rd.EnsureHostAgent(d.Dir, d.log.Printf); err != nil {
				d.log.Printf("rd: host agent ensure: %v", err)
			}
		}
		if supported, screen, access := rd.ProbePermissions(); supported && runtime.GOOS != "darwin" {
			subject, _ := os.Executable()
			perm := store.RDPermissions{
				Supported: true, ScreenRecording: screen, Accessibility: access,
				Subject: subject, UpdatedAt: time.Now().Unix(),
			}
			_ = store.WriteRDPermissions(d.Dir, perm)
			d.hub.publishRDPermissions(perm)
			state := fmt.Sprintf("%v/%v", screen, access)
			if cfg.AllowHost && state != permLogged {
				permLogged = state
				if !screen || !access {
					d.log.Printf("rd: macOS permissions missing (screenRecording=%v accessibility=%v) for %s — grant in System Settings > Privacy & Security (add this daemon binary, not the app)", screen, access, subject)
				} else {
					d.log.Printf("rd: macOS permissions ok (screenRecording + accessibility) for %s", subject)
				}
			}
		}
		mu.Lock()
		cfgNow = cfg
		mu.Unlock()
		key := fmt.Sprintf("%v|%s", cfg.AllowHost, cfg.ConsentMode)
		if (ok || reported != "") && (key != reported || time.Since(lastOK) > 5*time.Minute) {
			if err := d.reportRDSettings(ctx, cfg); err != nil {
				if !failing {
					d.log.Printf("rd: report settings: %v (retrying every 15s)", err)
				}
				failing = true
				// Surface the rejection in the app, not just the
				// log: a 400 here (unattended mode without an
				// access password) otherwise looks like the
				// setting took effect while the panel disagrees.
				rs := store.RDSettingsStatus{Error: err.Error(), UpdatedAt: time.Now().Unix()}
				_ = store.WriteRDSettingsStatus(d.Dir, rs)
				d.hub.publishRDSettings(rs)
			} else {
				if failing {
					d.log.Printf("rd: settings sync recovered (allowHost=%v, consent=%s)", cfg.AllowHost, cfg.ConsentMode)
				}
				failing = false
				reported = key
				lastOK = time.Now()
				rs := store.RDSettingsStatus{UpdatedAt: time.Now().Unix()}
				_ = store.WriteRDSettingsStatus(d.Dir, rs)
				d.hub.publishRDSettings(rs)
			}
		}
		if cfg.AllowHost && !started {
			started = true
			go d.rdHostLoop(ctx, cfgFn)
		}
		if !sleepWake(ctx, 15*time.Second, d.rdWake) {
			return
		}
	}
}

func (d *Daemon) reportRDSettings(ctx context.Context, cfg rd.Config) error {
	allow := cfg.AllowHost
	mode := cfg.ConsentMode
	_, err := d.Client.UpdateRDSettings(ctx, panel.RDSettingsUpdate{
		AllowHost:   &allow,
		ConsentMode: &mode,
		Capabilities: &panel.RDCapabilities{
			Displays:     []panel.RDDisplay{{ID: "main", Primary: true}},
			FileTransfer: true,
			Audio:        false,
		},
	})
	return err
}

// rdHostLoop serves WebRTC handshakes for accepted sessions and
// polls the panel inbox for session requests. cfgFn yields the
// freshest local config so consent decisions track app changes
// without a daemon restart.
func (d *Daemon) rdHostLoop(ctx context.Context, cfgFn func() rd.Config) {
	type acceptedInfo struct {
		controllerDevice string
		controllerPub    string
		selfAddr         string
	}
	accepted := map[string]acceptedInfo{}
	sessions := map[string]*rd.Session{}
	since := map[string]int64{}
	var mu sync.Mutex
	// publish mirrors the live hosted sessions to
	// rd-host-sessions.json for the app's "being controlled"
	// banner. Caller holds mu.
	publish := func() {
		out := make([]store.RDHostSession, 0, len(sessions))
		for id := range sessions {
			out = append(out, store.RDHostSession{
				SessionID:          id,
				ControllerDeviceID: accepted[id].controllerDevice,
				Since:              since[id],
			})
		}
		_ = store.WriteRDHostSessions(d.Dir, out)
		d.hub.publishRDHostSessions(out)
	}
	_ = store.WriteRDHostSessions(d.Dir, nil)
	d.hub.publishRDHostSessions(nil)
	host := &rd.HostServer{
		OurPrivateB64: d.State.PrivateKey,
		OurDeviceID:   d.State.DeviceID,
		Injector:      rd.NewInjector(d.log.Printf),
		Source:        rd.NewScreenSource(d.Dir, d.log.Printf),
		NewHost: func() (rd.VideoSource, rd.Injector) {
			if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
				return rd.NewAgentHost(d.Dir, d.log.Printf)
			}
			return rd.NewScreenSource(d.Dir, d.log.Printf), rd.NewInjector(d.log.Printf)
		},
		Logf: d.log.Printf,
		Permissions: func() (bool, bool, bool) {
			if v := d.rdPerms.Load(); v != nil {
				p := v.([3]bool)
				return p[0], p[1], p[2]
			}
			return true, true, true
		},
		FileDir: filepath.Join(d.Dir, "downloads"),
		OnFileReceived: func(path string, size int64) {
			_ = store.AppendReceivedFile(d.Dir, store.ReceivedFile{
				Path: path, Size: size, At: time.Now().Unix(),
			})
		},
		LookupPeer: func(sessionID string) (string, string, bool) {
			mu.Lock()
			defer mu.Unlock()
			a, ok := accepted[sessionID]
			if !ok {
				return "", "", false
			}
			return a.controllerDevice, a.controllerPub, true
		},
		OnSession: func(sessionID string, sess *rd.Session) {
			mu.Lock()
			sessions[sessionID] = sess
			since[sessionID] = time.Now().Unix()
			publish()
			mu.Unlock()
			d.log.Printf("rd: session %s connected", sessionID)
		},
	}
	ln, err := host.Listen()
	if err != nil {
		d.log.Printf("rd: handshake listen: %v", err)
		return
	}
	go host.Serve(ctx, ln)
	d.log.Printf("rd: host loop active (consent=%s)", cfgFn().ConsentMode)
	// The app's "断开" on the being-controlled banner lands as a
	// request file; the inbox long-poll can block 25 s, so poll
	// separately and terminate promptly.
	go func() {
		for ctx.Err() == nil {
			// Keep the published file fresh while a session is
			// live; the reader treats >2 min as daemon-dead.
			mu.Lock()
			if len(sessions) > 0 {
				publish()
			}
			mu.Unlock()
			for _, id := range store.ListRDHostDisconnects(d.Dir) {
				store.ClearRDHostDisconnect(d.Dir, id)
				mu.Lock()
				sess, ok := sessions[id]
				delete(sessions, id)
				delete(accepted, id)
				delete(since, id)
				publish()
				mu.Unlock()
				if ok {
					sess.Close()
					d.log.Printf("rd: session %s disconnected from app", id)
				}
				ectx, cancel := context.WithTimeout(ctx, 5*time.Second)
				_ = d.Client.RDEndSession(ectx, id, "disconnected by host")
				cancel()
			}
			if !sleepCtx(ctx, 2*time.Second) {
				return
			}
		}
	}()

	var version string
	for ctx.Err() == nil {
		cctx, cancel := context.WithTimeout(ctx, 40*time.Second)
		resp, err := d.Client.RDInbox(cctx, version, 25)
		cancel()
		if err != nil {
			if !sleepCtx(ctx, 5*time.Second) {
				return
			}
			continue
		}
		if resp.Version != "" {
			version = resp.Version
		}
		for _, ev := range resp.Events {
			s := ev.Session
			switch ev.Type {
			case "session_request":
				go d.rdConsent(ctx, cfgFn(), s.ID)
			case "session_update":
				switch s.Status {
				case "accepted":
					mu.Lock()
					_, dup := accepted[s.ID]
					mu.Unlock()
					if !dup {
						info := acceptedInfo{controllerDevice: s.ControllerDeviceID}
						if snap, err := d.Client.Peers(ctx, s.InboundID, "", 0); err == nil {
							info.selfAddr = snap.Self.Address
							for _, p := range snap.Peers {
								if p.DeviceID == s.ControllerDeviceID {
									info.controllerPub = p.PublicKey
								}
							}
						}
						mu.Lock()
						accepted[s.ID] = info
						publish()
						mu.Unlock()
						host.TunnelIPs = []string{stripCIDR(info.selfAddr)}
					}
				case "ended", "rejected", "timeout", "terminated":
					mu.Lock()
					delete(accepted, s.ID)
					delete(since, s.ID)
					sess, ok := sessions[s.ID]
					delete(sessions, s.ID)
					publish()
					mu.Unlock()
					if ok {
						sess.Close()
					}
					_ = os.Remove(rd.PendingPath(d.Dir, s.ID))
				}
			}
		}
	}
}

// rdConsent resolves one pending session per the local consent
// mode. Credential modes were validated by the panel when the
// session was created; confirm mode waits for the user's CLI
// decision (default reject when the panel's 30 s window closes).
func (d *Daemon) rdConsent(ctx context.Context, cfg rd.Config, sessionID string) {
	if !cfg.AllowHost {
		_ = d.Client.RDRespondSession(ctx, sessionID, false)
		return
	}
	if cfg.ConsentMode == "password" || cfg.ConsentMode == "tempcode" {
		if err := d.Client.RDRespondSession(ctx, sessionID, true); err != nil {
			d.log.Printf("rd: auto-accept session %s: %v", sessionID, err)
		}
		return
	}
	raw, _ := json.Marshal(map[string]string{"sessionId": sessionID})
	_ = os.WriteFile(rd.PendingPath(d.Dir, sessionID), raw, 0o600)
	defer os.Remove(rd.PendingPath(d.Dir, sessionID))
	defer os.Remove(rd.DecisionPath(d.Dir, sessionID))
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		if accept, decided := rd.ReadDecision(d.Dir, sessionID); decided {
			if err := d.Client.RDRespondSession(ctx, sessionID, accept); err != nil {
				d.log.Printf("rd: respond session %s: %v", sessionID, err)
			}
			return
		}
		if !sleepCtx(ctx, time.Second) {
			return
		}
	}
	d.log.Printf("rd: session %s consent timed out locally (panel closes it at 30s)", sessionID)
}

func stripCIDR(addr string) string {
	if i := strings.Index(addr, "/"); i >= 0 {
		return addr[:i]
	}
	return addr
}

// syncMe keeps the cached plan & entitlements (me.json) fresh:
// the desktop app renders the account's plan, traffic and
// remote-desktop entitlement from it. Best-effort — an older
// panel without the endpoint just leaves the previous copy.
func (d *Daemon) syncMe(ctx context.Context) {
	fetch := func() {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		me, err := d.Client.Me(cctx)
		if err != nil || me == nil {
			return
		}
		info := store.MeInfo{
			UserID: me.UserID, Username: me.Username, AccountExpiresAt: me.AccountExpiresAt,
			PlanName: me.Plan.Name, PlanNext: me.Plan.Next, PlanStatus: me.Plan.Status,
			PlanUploadBytes: me.Plan.UploadBytes, PlanDownloadBytes: me.Plan.DownloadBytes,
			PlanTotalBytes: me.Plan.TotalBytes, PlanExpiresAt: me.Plan.ExpiresAt, PlanSpeedNote: me.Plan.SpeedNote,
			RemoteDesktop: me.Entitlements.RemoteDesktop, RemoteDesktopMaxSessions: me.Entitlements.RemoteDesktopMaxSessions,
			FetchedAt: time.Now().Unix(),
		}
		_ = store.WriteMeInfo(d.Dir, info)
		d.hub.publishMe(info)
	}
	fetch()
	for {
		if !sleepCtx(ctx, 5*time.Minute) {
			return
		}
		fetch()
	}
}

// watchUpdates polls the panel's client-update feed and logs a
// one-line notice once per newer version. It never installs on
// its own — updating is an explicit `polaris-client update`.
func (d *Daemon) watchUpdates(ctx context.Context) {
	if d.Version == "" || d.Version == "dev" {
		return
	}
	seenPath := filepath.Join(d.Dir, "update-seen")
	check := func() {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		feed, err := d.Client.ClientUpdate(cctx)
		if err != nil || feed == nil {
			return
		}
		if selfupdate.Available(d.Version, feed) == nil {
			return
		}
		if raw, err := os.ReadFile(seenPath); err == nil && strings.TrimSpace(string(raw)) == feed.Version {
			return
		}
		d.log.Printf("update: polaris-client %s is available (running %s) — run: polaris-client update", feed.Version, d.Version)
		_ = os.WriteFile(seenPath, []byte(feed.Version), 0o600)
	}
	if !sleepCtx(ctx, 5*time.Minute) {
		return
	}
	check()
	t := time.NewTicker(6 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			check()
		}
	}
}

// proxyExclusions builds the anti-loop exclusion set for the
// proxy TUN: mesh pools, hub endpoint IPs and panel IPs must
// never be routed into the proxy tunnel (client plan stage B:
// the coordinator keeps tunnel endpoints on the physical path).
func (d *Daemon) proxyExclusions() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	seen := map[string]bool{}
	var out []string
	add := func(cidr string) {
		if cidr != "" && !seen[cidr] {
			seen[cidr] = true
			out = append(out, cidr)
		}
	}
	if resp, err := d.Client.Inbounds(ctx); err == nil {
		for _, in := range resp.Inbounds {
			add(in.Hub.Pool)
			for _, ip := range resolveHostIPs(in.Hub.Host) {
				add(ip)
			}
		}
	}
	if u, err := url.Parse(store.EffectivePanelURL(d.State)); err == nil {
		for _, ip := range resolveHostIPs(u.Hostname()) {
			add(ip)
		}
	}
	return out
}

// resolveHostIPs maps a host (IP literal or DNS name) to /32 or
// /128 CIDRs; unresolvable names yield nothing (the caller logs
// nothing — a missing exclusion is a known, bounded gap).
func resolveHostIPs(host string) []string {
	if ip := net.ParseIP(host); ip != nil {
		if ip.To4() != nil {
			return []string{host + "/32"}
		}
		return []string{host + "/128"}
	}
	ips, err := net.LookupIP(host)
	if err != nil {
		return nil
	}
	var out []string
	for _, ip := range ips {
		if ip.To4() != nil {
			out = append(out, ip.String()+"/32")
		} else {
			out = append(out, ip.String()+"/128")
		}
	}
	return out

}

// fetchSubscription is the proxy module's subscription source: the
// panel's device-token endpoint first, the pasted URL as fallback.
// reportProxyStatus read-modify-writes the proxy status file the
// desktop app reads (0644, see store.WriteProxyStatus).
func (d *Daemon) reportProxyStatus(mutate func(*store.ProxyStatus)) {
	st, _ := store.ReadProxyStatus(d.Dir)
	mutate(&st)
	st.UpdatedAt = time.Now().Unix()
	_ = store.WriteProxyStatus(d.Dir, st)
	d.hub.publishProxy(st)
}

func (d *Daemon) fetchSubscription(ctx context.Context) ([]byte, error) {
	if d.State.Registered() {
		raw, err := d.Client.Subscription(ctx)
		if err == nil {
			return raw, nil
		}
		if errors.Is(err, panel.ErrRevoked) {
			return nil, err
		}
		d.log.Printf("proxy: device-token subscription failed (%v); falling back to the pasted URL", err)
	}
	if d.State.SubURL == "" {
		return nil, fmt.Errorf("no subscription source: register the device or set a subscription URL")
	}
	return proxy.FetchSubscription(ctx, d.State.SubURL)
}

type inboundRunner struct {
	d       *Daemon
	index   int
	inbound panel.Inbound
	applier mesh.Applier
	version string // last peers snapshot fingerprint (opaque)

	mu     sync.Mutex
	snap   *panel.PeersSnapshot
	mgr    *direct.Manager
	hubRTT atomic.Int64 // milliseconds, measured at bring-up; 0 = unknown
}

func (d *Daemon) runInbound(ctx context.Context, index int, in panel.Inbound) error {
	r := &inboundRunner{d: d, index: index, inbound: in, mgr: direct.NewManager()}
	defer func() {
		if r.applier != nil {
			_ = r.applier.Close()
		}
	}()
	go r.reportEndpoints(ctx)
	go r.directTicker(ctx)
	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		snap, err := d.Client.Peers(ctx, in.InboundID, r.version, 25)
		if err != nil {
			if errors.Is(err, panel.ErrRevoked) {
				return panel.ErrRevoked
			}
			if ctx.Err() != nil {
				return nil
			}
			d.log.Printf("inbound %s: sync error: %v (retrying)", in.Tag, err)
			if !sleepCtx(ctx, 5*time.Second) {
				return nil
			}
			continue
		}
		if snap.Revoked {
			return panel.ErrRevoked
		}
		r.version = snap.Version
		if store.Suspended(d.Dir) {
			if r.applier != nil {
				_ = r.applier.Close()
				r.applier = nil
				d.log.Printf("inbound %s: disconnected by user", in.Tag)
			}
			if !sleepCtx(ctx, 2*time.Second) {
				return nil
			}
			continue
		}
		if !store.InboundSelected(in.InboundID, store.PreferredInbound(d.Dir)) {
			if r.applier != nil {
				_ = r.applier.Close()
				r.applier = nil
				d.log.Printf("inbound %s: standby (another node is selected)", in.Tag)
			}
			if !sleepCtx(ctx, 2*time.Second) {
				return nil
			}
			continue
		}
		r.mu.Lock()
		r.snap = snap
		r.mu.Unlock()
		if !snap.Changed && r.applier != nil {
			continue
		}
		if err := r.renderAndApply(ctx, snap); err != nil {
			d.log.Printf("inbound %s: %v", in.Tag, err)
			if !sleepCtx(ctx, 5*time.Second) {
				return nil
			}
			continue
		}
		d.log.Printf("inbound %s: tunnel up (self %s, %d peers, %d direct)", in.Tag, snap.Self.Address, len(snap.Peers), len(r.mgr.Decision(snap)))
	}
}

// renderAndApply renders the snapshot with the direct manager's
// current decision and converges the interface onto it.
func (r *inboundRunner) renderAndApply(ctx context.Context, snap *panel.PeersSnapshot) error {
	// Resolve the hub endpoint here, not inside wireguard: a local
	// resolver that cannot resolve the hub domain would otherwise
	// fail the whole config apply and the tunnel would never come
	// up (mesh.ResolveHostIP falls back to public resolvers and to
	// the last address that worked).
	if ip, source, rerr := mesh.ResolveHostIP(ctx, snap.Hub.Host); rerr == nil && ip != snap.Hub.Host {
		cp := *snap
		cp.Hub.Host = ip
		snap = &cp
		if source == "fallback" || source == "cache" {
			r.d.log.Printf("inbound %s: hub %s resolved via %s to %s", r.inbound.Tag, snap.Hub.Host, source, ip)
		}
	} else if rerr != nil {
		r.d.log.Printf("inbound %s: hub host unresolvable (%v); applying with the name as before", r.inbound.Tag, rerr)
	}
	cfg, err := mesh.RenderDirect(r.index, snap, r.d.State.PrivateKey, r.d.State.PSK, r.mgr.Decision(snap))
	if err != nil {
		return fmt.Errorf("render: %w", err)
	}
	fresh := false
	if r.applier == nil {
		a, err := mesh.NewApplier(cfg)
		if err != nil {
			return fmt.Errorf("data plane unavailable: %w", err)
		}
		r.applier = a
		fresh = true
	}
	start := time.Now()
	if err := r.applier.Apply(cfg); err != nil {
		return fmt.Errorf("apply: %w", err)
	}
	if fresh {
		go r.measureHubRTT(snap, start)
	}
	return nil
}

// measureHubRTT records how long the hub handshake takes after a
// fresh bring-up — the per-node latency the node list shows. It
// only fills an empty value; later re-applies do not re-measure.
func (r *inboundRunner) measureHubRTT(snap *panel.PeersSnapshot, start time.Time) {
	if r.hubRTT.Load() != 0 {
		return
	}
	hubHex, err := identity.KeyToHex(snap.Hub.ServerPublicKey)
	if err != nil {
		return
	}
	for i := 0; i < 30; i++ {
		time.Sleep(200 * time.Millisecond)
		if r.applier == nil {
			return
		}
		ages, err := r.applier.Stats()
		if err != nil {
			continue
		}
		if ages[hubHex] > 0 {
			r.hubRTT.Store(time.Since(start).Milliseconds())
			return
		}
	}
}

// writeStatus publishes the per-inbound live report the CLI's
// node list reads.
func (r *inboundRunner) writeStatus(ages map[string]int64) {
	r.mu.Lock()
	snap := r.snap
	r.mu.Unlock()
	st := store.MeshStatus{
		InboundID: r.inbound.InboundID,
		Tag:       r.inbound.Tag,
		Up:        r.applier != nil,
		UpdatedAt: time.Now().Unix(),
	}
	if snap != nil {
		st.Peers = len(snap.Peers)
		st.DirectPeers = len(r.mgr.Decision(snap))
		if ages != nil {
			if hex, err := identity.KeyToHex(snap.Hub.ServerPublicKey); err == nil {
				st.LastHandshakeAt = ages[hex]
			}
		}
	}
	st.HubRTTMillis = r.hubRTT.Load()
	_ = store.WriteMeshStatus(r.d.Dir, st)
	r.d.hub.publishMesh(st)
}

// directTicker drives the C2 state machine: every 5 s it reads
// handshake ages from the live device, advances the manager, and
// re-applies when the routing decision changed.
func (r *inboundRunner) directTicker(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		var ages map[string]int64
		if r.applier != nil {
			ages, _ = r.applier.Stats()
		}
		r.writeStatus(ages)
		if r.applier == nil || store.Suspended(r.d.Dir) {
			continue
		}
		r.mu.Lock()
		snap := r.snap
		r.mu.Unlock()
		if snap == nil || !snap.AllowDirect {
			continue
		}
		if ages == nil {
			continue
		}
		r.mgr.SetLocalNetworks(direct.LocalNetworks())
		if r.mgr.Update(snap, ages, time.Now()) {
			if err := r.renderAndApply(ctx, snap); err != nil {
				r.d.log.Printf("inbound %s: direct re-apply: %v", r.inbound.Tag, err)
			} else if hard := r.mgr.HardPeers(); len(hard) > 0 {
				r.d.log.Printf("inbound %s: direct-hard peers (relay kept): %v", r.inbound.Tag, hard)
			}
		}
	}
}

// reportEndpoints publishes LAN candidates every 30 s, with the
// NAT classification from the daemon's STUN probe.
func (r *inboundRunner) reportEndpoints(ctx context.Context) {
	report := func() {
		cands := lanCandidates(mesh.ListenPortFor(r.index))
		if len(cands) == 0 {
			return
		}
		err := r.d.Client.ReportEndpoints(ctx, panel.EndpointsRequest{
			InboundID:  r.inbound.InboundID,
			NATType:    r.d.NATType(),
			Candidates: cands,
		})
		if err != nil && ctx.Err() == nil && !errors.Is(err, panel.ErrRevoked) {
			r.d.log.Printf("inbound %s: endpoint report: %v", r.inbound.Tag, err)
		}
	}
	report()
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			report()
		}
	}
}

func lanCandidates(port int) []panel.EndpointCandidate {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []panel.EndpointCandidate
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.To4() == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, panel.EndpointCandidate{Host: ip.String(), Port: port, Kind: "lan"})
			if len(out) >= 8 {
				return out
			}
		}
	}
	return out
}

// sleepWake is sleepCtx that also returns early when a command
// wakes the loop.
func sleepWake(ctx context.Context, d time.Duration, wakeCh chan struct{}) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-wakeCh:
		return true
	case <-t.C:
		return true
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// runLANDiscovery announces this device on the local network and
// records the Polaris clients it hears into lan-peers.json, which
// the desktop app merges into its device list. Discovery is
// independent of the panel: it runs whenever the device is
// enrolled, even while the panel is unreachable.
func (d *Daemon) runLANDiscovery(ctx context.Context) {
	st := d.State
	if st.DeviceID == "" {
		return
	}
	svc := landisc.New(st.DeviceID)
	if key, err := store.LoadOrCreateLANSignKey(d.Dir); err == nil {
		svc.SetSigner(key)
	} else {
		d.log.Printf("lan discovery: sign key: %v (announcing unsigned)", err)
	}
	svc.SetPins(store.ReadLANPins(d.Dir))
	self := landisc.Announcement{
		DeviceID:    st.DeviceID,
		DeviceName:  st.DeviceName,
		Username:    st.Username,
		UserID:      st.UserID,
		Fingerprint: st.Fingerprint,
		PublicKey:   st.PublicKey,
	}
	write := func() {
		now := time.Now()
		heard := svc.Peers(now)
		out := make([]store.LANPeer, 0, len(heard))
		for _, p := range heard {
			out = append(out, store.LANPeer{
				DeviceID: p.DeviceID, DeviceName: p.DeviceName,
				Username: p.Username, UserID: p.UserID,
				Fingerprint: p.Fingerprint, Addr: p.FromAddr,
				LastSeen: p.LastSeen.Unix(),
			})
		}
		_ = store.WriteLANPeers(d.Dir, out)
		d.hub.publishLANPeers(out)
		_ = store.WriteLANPins(d.Dir, svc.Pins())
	}
	if err := svc.Run(ctx, self, write); err != nil && ctx.Err() == nil {
		d.log.Printf("lan discovery: %v", err)
	}
}
