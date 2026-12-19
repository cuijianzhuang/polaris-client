// polaris-client is the Polaris unified desktop client (design
// polaris-client-plan): one login, three capabilities. This build
// ships the foundation (identity, control-plane sync) and the mesh
// module in relay mode (batch C1). Proxy and remote-desktop modules
// land in later batches.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/console"
	"github.com/cuijianzhuang/polaris-client/internal/daemon"
	"github.com/cuijianzhuang/polaris-client/internal/identity"
	"github.com/cuijianzhuang/polaris-client/internal/landisc"
	"github.com/cuijianzhuang/polaris-client/internal/login"
	"github.com/cuijianzhuang/polaris-client/internal/ovpn"
	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/proxy"
	"github.com/cuijianzhuang/polaris-client/internal/rd"
	"github.com/cuijianzhuang/polaris-client/internal/selfupdate"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// version is stamped by the release workflow (-ldflags -X main.version).
var version = "dev"

// defaultPanelURL is stamped at release time from the GitHub
// repository variable POLARIS_DEFAULT_PANEL_URL (-ldflags -X
// main.defaultPanelURL), so the shipped default panel address
// changes by editing the repo variable and cutting a release —
// never by editing code. Empty when the variable is unset:
// --panel is then required.
var defaultPanelURL string

func main() {
	log.SetFlags(log.LstdFlags)
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "register":
		err = cmdRegister(os.Args[2:])
	case "login":
		err = cmdLogin(os.Args[2:])
	case "status":
		err = cmdStatus(os.Args[2:])
	case "lan":
		err = cmdLAN(os.Args[2:])
	case "daemon":
		err = cmdDaemon(os.Args[2:])
	case "service":
		err = cmdService(os.Args[2:])
	case "connect":
		err = cmdSuspend(os.Args[2:], false)
	case "disconnect":
		err = cmdSuspend(os.Args[2:], true)
	case "reregister":
		err = cmdReregister(os.Args[2:])
	case "logout":
		err = cmdLogout(os.Args[2:])
	case "proxy":
		err = cmdProxy(os.Args[2:])
	case "panel-url":
		err = cmdPanelURL(os.Args[2:])
	case "node":
		err = cmdNode(os.Args[2:])
	case "update":
		err = cmdUpdate(os.Args[2:])
	case "ovpn":
		err = cmdOvpn(os.Args[2:])
	case "ui":
		err = cmdUI(os.Args[2:])
	case "rd":
		err = cmdRD(os.Args[2:])
	case "rd-agent":
		err = cmdRDAgent(os.Args[2:])
	case "version":
		fmt.Printf("polaris-client %s (F0+C1 mesh relay, PX0 proxy)\n", version)
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: polaris-client <command> [flags]

commands:
  register    register this device with a panel registration code
  login       sign in via the panel (not yet available, see output)
  status      show registration state and joined inbounds
  daemon      run the client daemon (sync + tunnels) in the foreground
  service     Windows: install|uninstall|start|stop|status the daemon service
  connect     allow the daemon to bring tunnels up
  disconnect  ask the daemon to tear tunnels down
  reregister  rotate this device's keypair and preshared key
  logout      revoke the device token on the panel and locally
  proxy       proxy module (PX0): set-url <url> | clear-url | status
  panel-url   show or change the stored panel address (server migration)
  update      check the panel feed and install a newer client (--check / --rollback)
  ovpn        OpenVPN access: set-profile <file> | list | use <name> | remove [name] | set-auth | status
  ui          open the local web console (loopback only)
  rd          remote desktop: config | hosts | connect | respond | sessions
  rd-agent    user-session host agent (capture+inject; run by LaunchAgent/service)
  node        node selection: list | use <tag|id> | auto (default: all nodes)
  version     print the build batch`)
}

func dirFlag(fs *flag.FlagSet) *string {
	return fs.String("config-dir", "", "state directory (default: system location)")
}

func loadDir(override string) (string, *store.State, error) {
	dir, err := store.DefaultDir(override)
	if err != nil {
		return "", nil, err
	}
	st, err := store.Load(dir)
	if err != nil {
		return "", nil, err
	}
	return dir, st, nil
}

func cmdRegister(args []string) error {
	fs := flag.NewFlagSet("register", flag.ExitOnError)
	panelURL := fs.String("panel", "", "panel base URL (include any secret admin path prefix); default: stored address, else the build's baked default")
	code := fs.String("code", "", "registration code from the user center or admin")
	name := fs.String("name", "", "device name (default: hostname)")
	dirF := dirFlag(fs)
	_ = fs.Parse(args)
	dir, st, err := loadDir(*dirF)
	if err != nil {
		return err
	}
	*panelURL = store.ResolvePanelURL(*panelURL, st.PanelURL, defaultPanelURL)
	if *panelURL == "" {
		return fmt.Errorf("no panel address: pass --panel, set one with panel-url, or use a build with a baked default")
	}
	if *code == "" {
		return fmt.Errorf("--code is required")
	}
	if *name == "" {
		*name, _ = os.Hostname()
	}
	kp, err := identity.GenerateKeyPair()
	if err != nil {
		return err
	}
	psk, err := identity.GeneratePSK()
	if err != nil {
		return err
	}
	fp, err := identity.Fingerprint(kp.PublicKey)
	if err != nil {
		return err
	}
	cli := panel.New(*panelURL, "")
	resp, err := cli.Register(context.Background(), panel.RegisterRequest{
		Code:         *code,
		PublicKey:    kp.PublicKey,
		PresharedKey: psk,
		DeviceName:   *name,
		Platform:     runtime.GOOS,
	})
	if err != nil {
		return fmt.Errorf("register: %w", err)
	}
	return saveEnrollment(dir, st, *panelURL, resp, kp, psk, *name, fp)
}

// saveEnrollment persists a successful register/auth-exchange.
func saveEnrollment(dir string, st *store.State, panelURL string, resp *panel.RegisterResponse, kp identity.KeyPair, psk, name, fp string) error {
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
	if err := store.Save(dir, st); err != nil {
		return err
	}
	fmt.Printf("registered as %s (user %s), public key fingerprint %s\n", resp.DeviceID, resp.Username, fp)
	fmt.Printf("state saved in %s — run `polaris-client daemon` to connect\n", dir)
	return nil
}

func cmdLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	panelURL := fs.String("panel", "", "panel base URL; default: stored address, else the build's baked default")
	name := fs.String("name", "", "device name (default: hostname)")
	paste := fs.Bool("paste", false, "do not open a browser; print the URL and read the code from stdin")
	timeout := fs.Duration("timeout", 5*time.Minute, "how long to wait for browser approval")
	dirF := dirFlag(fs)
	_ = fs.Parse(args)
	dir, st, err := loadDir(*dirF)
	if err != nil {
		return err
	}
	*panelURL = store.ResolvePanelURL(*panelURL, st.PanelURL, defaultPanelURL)
	if *panelURL == "" {
		return fmt.Errorf("no panel address: pass --panel, set one with panel-url, or use a build with a baked default")
	}
	if *name == "" {
		*name, _ = os.Hostname()
	}
	kp, err := identity.GenerateKeyPair()
	if err != nil {
		return err
	}
	psk, err := identity.GeneratePSK()
	if err != nil {
		return err
	}
	fp, err := identity.Fingerprint(kp.PublicKey)
	if err != nil {
		return err
	}
	ctx := context.Background()
	var code string
	if *paste {
		u := login.AuthorizeURL(*panelURL, *name, runtime.GOOS, kp.PublicKey, "", "")
		fmt.Printf("Open this URL in your browser, approve the device (check fingerprint %s), then paste the authorization code:\n%s\n> ", fp, u)
		if _, err := fmt.Scanln(&code); err != nil || code == "" {
			return fmt.Errorf("read authorization code: %v", err)
		}
	} else {
		fmt.Printf("Opening the panel authorization page — approve the device (check fingerprint %s)…\n", fp)
		code, err = login.Flow(ctx, *panelURL, *name, runtime.GOOS, kp.PublicKey, *timeout)
		if err != nil {
			return err
		}
	}
	cli := panel.New(*panelURL, "")
	resp, err := cli.AuthExchange(ctx, panel.RegisterRequest{
		Code:         code,
		PublicKey:    kp.PublicKey,
		PresharedKey: psk,
		DeviceName:   *name,
		Platform:     runtime.GOOS,
	})
	if err != nil {
		return fmt.Errorf("exchange authorization code: %w", err)
	}
	return saveEnrollment(dir, st, *panelURL, resp, kp, psk, *name, fp)
}

// cmdPanelURL shows or replaces the stored panel address. The
// device token belongs to the panel that issued it: pointing at a
// migrated copy of the same panel keeps working; pointing at a
// different panel needs a fresh login/register there.
func cmdPanelURL(args []string) error {
	fs := flag.NewFlagSet("panel-url", flag.ExitOnError)
	dirF := dirFlag(fs)
	_ = fs.Parse(args)
	dir, st, err := loadDir(*dirF)
	if err != nil {
		return err
	}
	if fs.NArg() == 0 {
		fmt.Printf("stored panel: %s\n", st.PanelURL)
		if eff := store.EffectivePanelURL(st); eff != st.PanelURL {
			fmt.Printf("effective (POLARIS_PANEL_URL override): %s\n", eff)
		}
		return nil
	}
	raw := strings.TrimRight(fs.Arg(0), "/")
	pu, err := url.Parse(raw)
	if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
		return fmt.Errorf("invalid panel URL %q: want http(s)://host[/prefix]", fs.Arg(0))
	}
	st.PanelURL = raw
	if err := store.Save(dir, st); err != nil {
		return err
	}
	fmt.Printf("panel address updated to %s\n", raw)
	if st.DeviceToken != "" {
		fmt.Println("note: the device token was issued by the previous panel; if this is a different panel (not a migration of it), run login/register again.")
	}
	return nil
}

// cmdNode implements node selection for mesh/remote traffic:
// with no preference the daemon runs every joined inbound; a
// pinned node runs alone (the others stay standby). The daemon
// reads the preference file each cycle, so changes apply live.
func cmdNode(args []string) error {
	fs := flag.NewFlagSet("node", flag.ExitOnError)
	dirF := dirFlag(fs)
	_ = fs.Parse(args)
	dir, st, err := loadDir(*dirF)
	if err != nil {
		return err
	}
	if !st.Registered() {
		return fmt.Errorf("not registered")
	}
	sub := "list"
	if fs.NArg() > 0 {
		sub = fs.Arg(0)
	}
	ctx := context.Background()
	cli := panel.New(store.EffectivePanelURL(st), st.DeviceToken)
	switch sub {
	case "auto":
		if err := store.SetPreferredInbound(dir, ""); err != nil {
			return err
		}
		fmt.Println("node selection: automatic (all joined nodes run)")
		return nil
	case "use":
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: polaris-client node use <tag|id>")
		}
		resp, err := cli.Inbounds(ctx)
		if err != nil {
			return err
		}
		for _, in := range resp.Inbounds {
			if in.Tag == fs.Arg(1) || in.InboundID == fs.Arg(1) {
				if err := store.SetPreferredInbound(dir, in.InboundID); err != nil {
					return err
				}
				fmt.Printf("node selected: %s (%s) — mesh/remote traffic uses this node only\n", in.Tag, in.Hub.Host)
				return nil
			}
		}
		return fmt.Errorf("no joined node matches %q (see: polaris-client node list)", fs.Arg(1))
	case "list":
		resp, err := cli.Inbounds(ctx)
		if err != nil {
			return err
		}
		pref := store.PreferredInbound(dir)
		if pref == "" {
			fmt.Println("node selection: automatic (all nodes run)")
		}
		for _, in := range resp.Inbounds {
			mark := "  "
			if pref != "" && pref == in.InboundID {
				mark = "● "
			} else if pref != "" {
				mark = "○ "
			}
			line := fmt.Sprintf("%s%s  hub %s:%d  self %s", mark, in.Tag, in.Hub.Host, in.Hub.Port, in.Self.Address)
			if ms, ok := store.ReadMeshStatus(dir, in.InboundID); ok {
				state := "down"
				if ms.Up {
					state = "up"
				}
				line += fmt.Sprintf("  [%s", state)
				if ms.HubRTTMillis > 0 {
					line += fmt.Sprintf(", hub handshake %dms", ms.HubRTTMillis)
				}
				if ms.LastHandshakeAt > 0 {
					line += fmt.Sprintf(", last handshake %s ago", time.Since(time.Unix(ms.LastHandshakeAt, 0)).Round(time.Second))
				}
				line += fmt.Sprintf(", %d peers, %d direct]", ms.Peers, ms.DirectPeers)
			}
			fmt.Println(line)
		}
		return nil
	}
	return fmt.Errorf("unknown node subcommand %q (list | use <tag|id> | auto)", sub)
}

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	dirF := dirFlag(fs)
	_ = fs.Parse(args)
	dir, st, err := loadDir(*dirF)
	if err != nil {
		return err
	}
	fmt.Printf("state dir: %s\n", dir)
	if !st.Registered() {
		fmt.Println("not registered")
		return nil
	}
	fmt.Printf("panel: %s\nuser: %s\ndevice: %s (%s)\npublic key fingerprint: %s\nsuspended: %v\n",
		st.PanelURL, st.Username, st.DeviceName, st.DeviceID, st.Fingerprint, store.Suspended(dir))
	if eff := store.EffectivePanelURL(st); eff != st.PanelURL {
		fmt.Printf("panel (POLARIS_PANEL_URL override): %s\n", eff)
	}
	if st.SubURL != "" {
		fmt.Printf("proxy subscription: configured (daemon runs sing-box on 127.0.0.1:%d)\n", proxy.LocalPort)
	} else {
		fmt.Println("proxy subscription: not configured (polaris-client proxy set-url <url>)")
	}
	cli := panel.New(store.EffectivePanelURL(st), st.DeviceToken)
	in, err := cli.Inbounds(context.Background())
	if err != nil {
		return fmt.Errorf("query panel: %w", err)
	}
	if in.Revoked {
		fmt.Println("device is REVOKED on the panel")
		return nil
	}
	if len(in.Inbounds) == 0 {
		fmt.Println("inbounds: none available")
	}
	for _, ib := range in.Inbounds {
		fmt.Printf("inbound %s (%s): self %s, hub %s:%d, pool %s, fullTunnel=%v allowDirect=%v\n",
			ib.Tag, ib.InboundID, ib.Self.Address, ib.Hub.Host, ib.Hub.Port, ib.Hub.Pool, ib.Hub.FullTunnel, ib.Hub.AllowDirect)
	}
	return nil
}

func cmdDaemon(args []string) error {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	dirF := dirFlag(fs)
	_ = fs.Parse(args)
	// Under the Windows SCM the same binary serves the service
	// protocol instead of running in the foreground.
	if handled, err := runAsServiceIfNeeded(*dirF); handled {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	runDaemonCore(ctx, *dirF)
	return nil
}

// runDaemonCore waits for an enrollment to exist (a service starts
// at boot, usually before the user has signed in in the app) and
// then supervises the data plane: it rebuilds the daemon when the
// device token rotates (re-login), parks on revocation until a
// fresh login lands, and returns to the enrollment wait on logout.
func runDaemonCore(ctx context.Context, dirOverride string) {
	for ctx.Err() == nil {
		dir, st := waitForEnrollment(ctx, dirOverride)
		if st == nil {
			return // shutting down
		}
		d := daemon.New(dir, st, log.Default())
		d.Version = version
		runCtx, cancel := context.WithCancel(ctx)
		go watchDeviceToken(runCtx, dirOverride, st.DeviceToken, cancel)
		err := d.Run(runCtx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		// The login changed under the running daemon (the app
		// re-logged in, minting a new device token and revoking
		// the one this daemon holds): rebuild with the fresh
		// state instead of failing on the revoked token forever.
		if _, cur, lerr := loadDir(dirOverride); lerr == nil && cur.Registered() && cur.DeviceToken != st.DeviceToken {
			log.Printf("daemon: device token changed; restarting with the new login")
			continue
		}
		if _, cur, lerr := loadDir(dirOverride); lerr != nil || cur == nil || !cur.Registered() {
			log.Printf("daemon: enrollment removed (logout); waiting for a new login")
			continue
		}
		if errors.Is(err, panel.ErrRevoked) {
			// Revoked with no newer login on disk: park until the
			// user logs in again in the app, and say so in the
			// proxy status the app renders.
			log.Printf("daemon: device revoked; waiting for a fresh login in the app")
			_ = store.WriteProxyStatus(dir, store.ProxyStatus{
				Configured: true,
				Error:      "设备令牌已被吊销：请在客户端重新登录，daemon 会自动恢复",
				UpdatedAt:  time.Now().Unix(),
			})
			if !waitForTokenChange(ctx, dirOverride, st.DeviceToken) {
				return
			}
			continue
		}
		if err != nil {
			log.Printf("daemon: %v", err)
		}
		return
	}
}

// waitForEnrollment blocks until an enrolled state exists on disk
// (a service starts long before the user first logs in), or the
// context ends (nil state).
func waitForEnrollment(ctx context.Context, dirOverride string) (string, *store.State) {
	for {
		dir, st, err := loadDir(dirOverride)
		if err == nil && st.Registered() {
			return dir, st
		}
		select {
		case <-ctx.Done():
			return "", nil
		case <-time.After(15 * time.Second):
		}
	}
}

// watchDeviceToken cancels the running daemon when the on-disk
// device token changes (re-login) or disappears (logout), so the
// supervisor can rebuild or park. The daemon itself snapshots its
// state at construction and never re-reads it — before this, a
// re-login left the daemon holding a revoked token until the
// service was restarted by hand (field failure, 2026-12-19).
func watchDeviceToken(ctx context.Context, dirOverride, token string, cancel context.CancelFunc) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_, st, err := loadDir(dirOverride)
			if err != nil || st == nil || !st.Registered() || st.DeviceToken != token {
				cancel()
				return
			}
		}
	}
}

// waitForTokenChange polls until the on-disk token differs from
// the revoked one (and is enrolled again); false on shutdown.
func waitForTokenChange(ctx context.Context, dirOverride, old string) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(10 * time.Second):
		}
		_, st, err := loadDir(dirOverride)
		if err == nil && st != nil && st.Registered() && st.DeviceToken != old {
			return true
		}
	}
}

func cmdSuspend(args []string, on bool) error {
	fs := flag.NewFlagSet("suspend", flag.ExitOnError)
	dirF := dirFlag(fs)
	_ = fs.Parse(args)
	dir, err := store.DefaultDir(*dirF)
	if err != nil {
		return err
	}
	if err := store.SetSuspended(dir, on); err != nil {
		return err
	}
	if on {
		fmt.Println("disconnect requested; a running daemon will tear tunnels down")
	} else {
		fmt.Println("connect requested; a running daemon will bring tunnels up")
	}
	return nil
}

func cmdReregister(args []string) error {
	fs := flag.NewFlagSet("reregister", flag.ExitOnError)
	dirF := dirFlag(fs)
	_ = fs.Parse(args)
	dir, st, err := loadDir(*dirF)
	if err != nil {
		return err
	}
	if !st.Registered() {
		return fmt.Errorf("not registered")
	}
	kp, err := identity.GenerateKeyPair()
	if err != nil {
		return err
	}
	psk, err := identity.GeneratePSK()
	if err != nil {
		return err
	}
	fp, err := identity.Fingerprint(kp.PublicKey)
	if err != nil {
		return err
	}
	cli := panel.New(store.EffectivePanelURL(st), st.DeviceToken)
	if err := cli.Reregister(context.Background(), panel.ReregisterRequest{PublicKey: kp.PublicKey, PresharedKey: psk}); err != nil {
		return fmt.Errorf("reregister: %w", err)
	}
	st.PrivateKey, st.PublicKey, st.PSK, st.Fingerprint = kp.PrivateKey, kp.PublicKey, psk, fp
	if err := store.Save(dir, st); err != nil {
		return err
	}
	fmt.Printf("keys rotated; new public key fingerprint %s (restart the daemon to apply)\n", fp)
	return nil
}

func cmdProxy(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: polaris-client proxy set-url <url> | clear-url | mode [system|tun] | status [--config-dir <dir>]")
	}
	sub := args[0]
	rest := args[1:]
	var url, modeVal string
	if sub == "set-url" {
		if len(rest) < 1 {
			return fmt.Errorf("usage: polaris-client proxy set-url <url> [--config-dir <dir>]")
		}
		url = rest[0]
		rest = rest[1:]
	}
	if sub == "mode" && len(rest) >= 1 {
		modeVal = rest[0]
		rest = rest[1:]
	}
	fs := flag.NewFlagSet("proxy", flag.ExitOnError)
	dirF := dirFlag(fs)
	_ = fs.Parse(rest)
	dir, st, err := loadDir(*dirF)
	if err != nil {
		return err
	}
	switch sub {
	case "set-url":
		st.SubURL = url
		if err := store.Save(dir, st); err != nil {
			return err
		}
		fmt.Println("proxy subscription saved; the daemon will run sing-box with it (system-proxy mode, PX0)")
		return nil
	case "clear-url":
		st.SubURL = ""
		if err := store.Save(dir, st); err != nil {
			return err
		}
		fmt.Println("proxy subscription cleared")
		return nil
	case "mode":
		if modeVal == "" {
			fmt.Printf("proxy mode: %s (switch with: polaris-client proxy mode system|tun)\n", store.ProxyMode(dir))
			return nil
		}
		if err := store.SetProxyMode(dir, modeVal); err != nil {
			return err
		}
		fmt.Printf("proxy mode set to %s; the daemon applies it live\n", modeVal)
		if modeVal == "tun" {
			fmt.Println("note: TUN mode needs the daemon running with admin/root privileges and does not touch the OS system-proxy setting")
		}
		return nil
	case "status":
		fmt.Printf("proxy mode: %s\n", store.ProxyMode(dir))
		if st.SubURL == "" {
			fmt.Println("proxy: not configured")
			return nil
		}
		fmt.Printf("proxy: subscription configured, local mixed inbound 127.0.0.1:%d\n", proxy.LocalPort)
		bin, err := proxy.FindSingBox(dir, "")
		if err != nil {
			fmt.Printf("proxy: %v\n", err)
			return nil
		}
		fmt.Printf("proxy: sing-box at %s\n", bin)
		return nil
	}
	return fmt.Errorf("unknown proxy subcommand %q", sub)
}

func cmdUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	dirF := dirFlag(fs)
	checkOnly := fs.Bool("check", false, "only report whether an update is available")
	rollback := fs.Bool("rollback", false, "restore the previous binary kept from the last update")
	_ = fs.Parse(args)
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if *rollback {
		if err := selfupdate.Rollback(exe); err != nil {
			return err
		}
		fmt.Println("rolled back to the previous binary; restart the daemon to run it")
		return nil
	}
	dir, st, err := loadDir(*dirF)
	if err != nil {
		return err
	}
	_ = dir
	if st.DeviceToken == "" {
		return fmt.Errorf("not enrolled; run register or login first (the update feed needs the device token)")
	}
	client := panel.New(store.EffectivePanelURL(st), st.DeviceToken)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	feed, err := selfupdate.ResolveFeed(ctx, client)
	if err != nil {
		return err
	}
	if feed == nil {
		fmt.Println("the panel has no client release info (distribution off or never synced)")
		return nil
	}
	asset := selfupdate.Available(version, feed)
	if asset == nil {
		fmt.Printf("polaris-client %s is up to date (panel offers %s)\n", version, feed.Version)
		return nil
	}
	fmt.Printf("update available: %s (current %s, %s/%s, %.1f MiB)\n", feed.Version, version, asset.OS, asset.Arch, float64(asset.Size)/(1<<20))
	if *checkOnly {
		return nil
	}
	if err := selfupdate.Apply(ctx, asset, exe); err != nil {
		return err
	}
	fmt.Printf("updated to %s; the previous binary is kept as %s.old — restart the daemon to run the new version\n", feed.Version, exe)
	return nil
}

func cmdOvpn(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: polaris-client ovpn set-profile <file.ovpn> | list | use <name> | remove [name] | set-auth <user> <password> | clear-auth | status [--config-dir <dir>]")
	}
	sub := args[0]
	rest := args[1:]
	var profileFile, authUser, authPass string
	if sub == "set-profile" {
		if len(rest) < 1 {
			return fmt.Errorf("usage: polaris-client ovpn set-profile <file.ovpn>")
		}
		profileFile = rest[0]
		rest = rest[1:]
	}
	if sub == "set-auth" {
		if len(rest) < 2 {
			return fmt.Errorf("usage: polaris-client ovpn set-auth <user> <password>")
		}
		authUser, authPass = rest[0], rest[1]
		rest = rest[2:]
	}
	fs := flag.NewFlagSet("ovpn", flag.ExitOnError)
	dirF := dirFlag(fs)
	_ = fs.Parse(rest)
	dir, _, err := loadDir(*dirF)
	if err != nil {
		return err
	}
	store.MigrateLegacyOVPNProfile(dir)
	authPath := store.OVPNAuthPath(dir)
	switch sub {
	case "set-profile":
		raw, err := os.ReadFile(profileFile)
		if err != nil {
			return err
		}
		if !strings.Contains(string(raw), "remote ") && !strings.Contains(string(raw), "client") {
			return fmt.Errorf("%s does not look like an OpenVPN client profile (no remote/client directive)", profileFile)
		}
		name := strings.TrimSuffix(filepath.Base(profileFile), ".ovpn")
		if !store.ValidOVPNProfileName(name) {
			return fmt.Errorf("cannot derive a profile name from %q; rename the file to letters/digits/-/_/.", profileFile)
		}
		if err := store.SaveOVPNProfile(dir, name, raw); err != nil {
			return err
		}
		if err := store.SetSelectedOVPNProfile(dir, name); err != nil {
			return err
		}
		fmt.Printf("OpenVPN profile %q saved and selected; the daemon will connect with it (external openvpn binary, supervised)\n", name)
		fmt.Println("note: if the inbound requires password+TOTP, the 6-digit code changes every 30s and cannot be automated — use a certificate-only profile for unattended use")
		return nil
	case "list":
		names := store.ListOVPNProfiles(dir)
		if len(names) == 0 {
			fmt.Println("ovpn: no profiles stored")
			return nil
		}
		sel := store.SelectedOVPNProfile(dir)
		for _, n := range names {
			mark := " "
			if n == sel {
				mark = "*"
			}
			fmt.Printf("%s %s\n", mark, n)
		}
		return nil
	case "use":
		if len(rest) < 1 {
			return fmt.Errorf("usage: polaris-client ovpn use <name> (see: ovpn list)")
		}
		if err := store.SetSelectedOVPNProfile(dir, rest[0]); err != nil {
			return err
		}
		fmt.Printf("OpenVPN profile %q selected; the daemon will reconnect with it\n", rest[0])
		return nil
	case "set-auth":
		if err := os.WriteFile(authPath, []byte(authUser+"\n"+authPass+"\n"), 0o600); err != nil {
			return err
		}
		fmt.Println("OpenVPN credentials saved (used via --auth-user-pass)")
		return nil
	case "clear-auth":
		_ = os.Remove(authPath)
		fmt.Println("OpenVPN credentials removed")
		return nil
	case "remove":
		if len(rest) >= 1 {
			if err := store.DeleteOVPNProfile(dir, rest[0]); err != nil {
				return err
			}
			fmt.Printf("OpenVPN profile %q removed\n", rest[0])
			return nil
		}
		for _, n := range store.ListOVPNProfiles(dir) {
			_ = store.DeleteOVPNProfile(dir, n)
		}
		_ = os.Remove(store.OVPNProfilePath(dir))
		_ = os.Remove(authPath)
		fmt.Println("OpenVPN profiles removed; the daemon will disconnect")
		return nil
	case "status":
		if _, ok := store.ActiveOVPNProfilePath(dir); !ok {
			fmt.Println("ovpn: no profile configured")
			return nil
		}
		fmt.Printf("ovpn: profile configured (selected: %s)\n", store.SelectedOVPNProfile(dir))
		if _, err := os.Stat(authPath); err == nil {
			fmt.Println("ovpn: credentials stored")
		}
		bin, err := ovpn.FindOpenVPN(dir)
		if err != nil {
			fmt.Printf("ovpn: %v\n", err)
			return nil
		}
		fmt.Printf("ovpn: openvpn at %s\n", bin)
		return nil
	}
	return fmt.Errorf("unknown ovpn subcommand %q", sub)
}

func cmdUI(args []string) error {
	fs := flag.NewFlagSet("ui", flag.ExitOnError)
	dirF := dirFlag(fs)
	port := fs.Int("port", 8797, "loopback port")
	open := fs.Bool("open", true, "open the console in the system browser")
	_ = fs.Parse(args)
	dir, _, err := loadDir(*dirF)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	url := console.URL(*port)
	fmt.Printf("Polaris console: %s (loopback only; Ctrl-C to stop)\n", url)
	if *open {
		go func() {
			time.Sleep(400 * time.Millisecond)
			_ = login.OpenBrowser(url)
		}()
	}
	s := &console.Server{Dir: dir}
	return s.Serve(ctx, *port)
}

func cmdRD(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: polaris-client rd config [--allow-host] [--consent confirm|password|tempcode] | hosts | connect <deviceId> | respond <sessionId> accept|reject | sessions")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "config":
		fs := flag.NewFlagSet("rd config", flag.ExitOnError)
		dirF := dirFlag(fs)
		allow := fs.Bool("allow-host", false, "allow this device to be controlled")
		consent := fs.String("consent", "", "confirm | password | tempcode")
		_ = fs.Parse(rest)
		dir, _, err := loadDir(*dirF)
		if err != nil {
			return err
		}
		cfg, existed := rd.LoadConfig(dir)
		if !existed && len(rest) == 0 && *consent == "" {
			cfg = rd.Config{AllowHost: false, ConsentMode: "confirm"}
		}
		if fs.NFlag() > 0 {
			cfg.AllowHost = *allow
			if *consent != "" {
				cfg.ConsentMode = *consent
			}
			if err := rd.SaveConfig(dir, cfg); err != nil {
				return err
			}
			fmt.Println("rd config saved; restart the daemon to apply (it reports the posture to the panel)")
		}
		fmt.Printf("rd: allowHost=%v consent=%s\n", cfg.AllowHost, cfg.ConsentMode)
		return nil
	case "respond":
		if len(rest) < 2 {
			return fmt.Errorf("usage: polaris-client rd respond <sessionId> accept|reject")
		}
		fs := flag.NewFlagSet("rd respond", flag.ExitOnError)
		dirF := dirFlag(fs)
		_ = fs.Parse(rest[2:])
		dir, _, err := loadDir(*dirF)
		if err != nil {
			return err
		}
		if err := rd.WriteDecision(dir, rest[0], rest[1] == "accept"); err != nil {
			return err
		}
		fmt.Println("decision recorded; the daemon will relay it to the panel")
		return nil
	}
	// Everything below needs enrollment.
	fs := flag.NewFlagSet("rd", flag.ExitOnError)
	dirF := dirFlag(fs)
	password := fs.String("password", "", "unattended access password")
	tempCode := fs.String("temp-code", "", "temporary access code")
	display := fs.String("display", "", "host display id to start on")
	audio := fs.Bool("audio", false, "ask for session audio")
	_ = fs.Parse(rest)
	dir, st, err := loadDir(*dirF)
	if err != nil {
		return err
	}
	_ = dir
	if st.DeviceToken == "" {
		return fmt.Errorf("not enrolled; run register or login first")
	}
	client := panel.New(store.EffectivePanelURL(st), st.DeviceToken)
	ctx := context.Background()
	switch sub {
	case "hosts":
		hosts, err := client.RDHosts(ctx)
		if err != nil {
			return err
		}
		if len(hosts) == 0 {
			fmt.Println("no controllable hosts (the other device must enable allow-host in its rd config)")
			return nil
		}
		for _, h := range hosts {
			fmt.Printf("%s  %s (%s) online=%v\n", h.DeviceID, h.DeviceName, h.Username, h.Online)
		}
		return nil
	case "sessions":
		resp, err := client.RDInbox(ctx, "", 0)
		if err != nil {
			return err
		}
		for _, ev := range resp.Events {
			fmt.Printf("%s  %s  %s → %s  [%s]\n", ev.Session.ID, ev.Type, ev.Session.ControllerDeviceID, ev.Session.HostDeviceID, ev.Session.Status)
		}
		return nil
	case "connect":
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: polaris-client rd connect <hostDeviceId> [--password .. | --temp-code ..]")
		}
		hostDevice := fs.Arg(0)
		hosts, err := client.RDHosts(ctx)
		if err != nil {
			return err
		}
		var host *panel.RDHost
		for i := range hosts {
			if hosts[i].DeviceID == hostDevice {
				host = &hosts[i]
			}
		}
		if host == nil {
			return fmt.Errorf("host device %s not found (see: polaris-client rd hosts)", hostDevice)
		}
		inbounds, err := client.Inbounds(ctx)
		if err != nil {
			return err
		}
		if len(inbounds.Inbounds) == 0 {
			return fmt.Errorf("no mesh inbounds joined; remote desktop rides the mesh")
		}
		inboundID := inbounds.Inbounds[0].InboundID
		sess, err := client.RDCreateSession(ctx, panel.RDCreateSessionRequest{
			HostUserID: host.UserID, HostDeviceID: host.DeviceID, InboundID: inboundID,
			AccessPassword: *password, TempCode: *tempCode, SelectedDisplayID: *display, AudioEnabled: *audio,
		})
		if err != nil {
			return err
		}
		fmt.Printf("session %s created; waiting for consent…\n", sess.ID)
		deadline := time.Now().Add(40 * time.Second)
		accepted := false
		for time.Now().Before(deadline) && !accepted {
			resp, err := client.RDInbox(ctx, "", 5)
			if err != nil {
				return err
			}
			for _, ev := range resp.Events {
				if ev.Session.ID == sess.ID {
					switch ev.Session.Status {
					case "accepted":
						accepted = true
					case "rejected", "timeout", "terminated":
						return fmt.Errorf("session %s", ev.Session.Status)
					}
				}
			}
		}
		if !accepted {
			return fmt.Errorf("session was not accepted in time")
		}
		snap, err := client.Peers(ctx, inboundID, "", 0)
		if err != nil {
			return err
		}
		var hostAddr, hostPub string
		for _, p := range snap.Peers {
			if p.DeviceID == hostDevice {
				hostAddr = stripCIDR(p.Address)
				hostPub = p.PublicKey
			}
		}
		if hostAddr == "" {
			return fmt.Errorf("host has no mesh address on inbound %s", inboundID)
		}
		selfIP := stripCIDR(snap.Self.Address)
		fmt.Printf("connecting to %s:%d over the tunnel…\n", hostAddr, rd.HandshakePort)
		rtc, err := rd.DialSession(ctx, fmt.Sprintf("%s:%d", hostAddr, rd.HandshakePort), sess.ID, st.DeviceID, st.PrivateKey, hostPub, []string{selfIP})
		if err != nil {
			return err
		}
		defer rtc.Close()
		_ = client.RDReportSession(ctx, sess.ID, "wg-relay")
		fmt.Println("connected. Type: text <clipboard> | key <name|combo> | mouse <x> <y> | click <x> <y> [left|right|middle] | quit")
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			switch {
			case line == "quit":
				_ = client.RDEndSession(ctx, sess.ID, "controller closed")
				return nil
			case strings.HasPrefix(line, "text "):
				_ = rtc.SendInput(rd.InputEvent{Type: "clipboard", Text: strings.TrimPrefix(line, "text ")})
			case strings.HasPrefix(line, "key "):
				_ = rtc.SendInput(rd.InputEvent{Type: "key", Key: strings.TrimPrefix(line, "key "), Down: true})
			case strings.HasPrefix(line, "click "):
				var x, y int
				btn := "left"
				if n, _ := fmt.Sscanf(strings.TrimPrefix(line, "click "), "%d %d %s", &x, &y, &btn); n >= 2 {
					_ = rtc.SendInput(rd.InputEvent{Type: "mouse", X: x, Y: y, Button: btn, Down: true})
					_ = rtc.SendInput(rd.InputEvent{Type: "mouse", X: x, Y: y, Button: btn, Down: false})
				}
			case strings.HasPrefix(line, "mouse "):
				var x, y int
				if _, err := fmt.Sscanf(strings.TrimPrefix(line, "mouse "), "%d %d", &x, &y); err == nil {
					_ = rtc.SendInput(rd.InputEvent{Type: "mouse", X: x, Y: y})
				}
			}
		}
		_ = client.RDEndSession(ctx, sess.ID, "controller closed")
		return nil
	}
	return fmt.Errorf("unknown rd subcommand %q", sub)
}

func stripCIDR(addr string) string {
	if i := strings.Index(addr, "/"); i >= 0 {
		return addr[:i]
	}
	return addr
}

func cmdLogout(args []string) error {
	fs := flag.NewFlagSet("logout", flag.ExitOnError)
	dirF := dirFlag(fs)
	_ = fs.Parse(args)
	dir, st, err := loadDir(*dirF)
	if err != nil {
		return err
	}
	if st.Registered() {
		cli := panel.New(store.EffectivePanelURL(st), st.DeviceToken)
		if err := cli.Logout(context.Background()); err != nil {
			fmt.Fprintf(os.Stderr, "warning: panel logout failed (%v); clearing local token anyway\n", err)
		}
		st.DeviceToken = ""
		if err := store.Save(dir, st); err != nil {
			return err
		}
	}
	fmt.Println("logged out (device token revoked; the key row remains on the panel)")
	return nil
}

// cmdLAN lists the devices LAN discovery currently hears on the
// local network (the daemon maintains lan-peers.json).
func cmdLAN(args []string) error {
	fs := flag.NewFlagSet("lan", flag.ExitOnError)
	dirF := dirFlag(fs)
	_ = fs.Parse(args)
	dir, err := store.DefaultDir(*dirF)
	if err != nil {
		return err
	}
	peers, ok := store.ReadLANPeers(dir)
	if !ok || len(peers) == 0 {
		fmt.Println("no LAN peers discovered (is the daemon running?)")
		return nil
	}
	cutoff := time.Now().Add(-landisc.Freshness).Unix()
	shown := 0
	for _, p := range peers {
		if p.LastSeen < cutoff {
			continue
		}
		fmt.Printf("%s  %s (%s)  %s  seen %s ago\n", p.DeviceID, p.DeviceName, p.Username,
			p.Addr, time.Since(time.Unix(p.LastSeen, 0)).Round(time.Second))
		shown++
	}
	if shown == 0 {
		fmt.Println("no fresh LAN peers")
	}
	return nil
}

// cmdRDAgent runs the user-session host agent: capture and
// injection inside the console user's GUI session, serving the
// daemon over a unix socket (see internal/rd/agent.go). macOS
// starts it via LaunchAgent at login, the Windows service spawns
// it into the console session; on macOS it also publishes its own
// TCC probe for the app's permission guidance — it, not the root
// daemon and not the desktop app, is the grant subject.
func cmdRDAgent(args []string) error {
	fs := flag.NewFlagSet("rd-agent", flag.ExitOnError)
	dirF := dirFlag(fs)
	_ = fs.Parse(args)
	dir, err := store.DefaultDir(*dirF)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	permLogged := ""
	return rd.RunAgent(ctx, rd.AgentOptions{
		Dir:  dir,
		Logf: log.Printf,
		OnPermissions: func(supported, screen, access bool, subject string) {
			if !supported {
				return
			}
			_ = store.WriteRDPermissions(dir, store.RDPermissions{
				Supported: true, ScreenRecording: screen, Accessibility: access,
				Subject: subject, UpdatedAt: time.Now().Unix(),
			})
			state := fmt.Sprintf("%v/%v", screen, access)
			if state != permLogged {
				permLogged = state
				if !screen || !access {
					log.Printf("rd: macOS permissions missing (screenRecording=%v accessibility=%v) for %s — grant in System Settings > Privacy & Security (add this host-agent binary, not the app)", screen, access, subject)
				} else {
					log.Printf("rd: macOS permissions ok (screenRecording + accessibility) for %s", subject)
				}
			}
		},
	})
}
