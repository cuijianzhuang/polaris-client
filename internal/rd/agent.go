package rd

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The user-session host agent: capture and injection must run
// inside the console user's GUI session. On macOS a root
// LaunchDaemon has no WindowServer connection and is not the TCC
// subject the user can meaningfully grant — avfoundation there
// produces no frames (the 2026-12-20 field failure: media
// connected, zero packets, black viewer). On Windows the SYSTEM
// service sits in session 0, where gdigrab captures a blank
// desktop and SendInput never reaches the user. So on both, the
// daemon delegates hosting to this same binary running as
// `rd-agent` in the user session (LaunchAgent on macOS, spawned
// by the service into the console session on Windows); the agent
// owns ffmpeg capture + input injection and streams access units
// back to the daemon over a unix socket in the state dir. Linux
// captures in-process and never starts an agent.
//
// Wire protocol (one connection per session):
//   daemon -> agent: one JSON hello line {"token": "..."}
//   agent -> daemon: frames [type byte][uint32 BE length][payload]
//     'V' H.264 access unit, 'E' capture error text (terminal)
//   daemon -> agent: frames, 'I' InputEvent JSON
// The token lives in rd-agent.token (0600, user-owned): the root
// daemon can read it, other local users cannot, so a stray local
// process cannot drive capture/injection through the socket.

const (
	agentSockName  = "rd-agent.sock"
	agentTokenName = "rd-agent.token"
	maxAgentFrame  = 16 << 20
)

func AgentSocketPath(dir string) string { return filepath.Join(dir, agentSockName) }
func agentTokenPath(dir string) string  { return filepath.Join(dir, agentTokenName) }

// agentToken reads the shared token, creating it on first use.
// The agent (user) normally creates it; the root daemon reading a
// missing token creates it too and chowns nothing — root-owned
// 0600 would lock the agent out, so creation uses 0640 and the
// daemon path pre-creates it via EnsureAgentToken with the console
// user's ownership handled by the installer. In practice the
// agent starts at login, before any session, and creates it.
func agentToken(dir string, create bool) (string, error) {
	if raw, err := os.ReadFile(agentTokenPath(dir)); err == nil {
		if tok := strings.TrimSpace(string(raw)); tok != "" {
			return tok, nil
		}
	}
	if !create {
		return "", fmt.Errorf("rd agent token missing")
	}
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(b[:])
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(agentTokenPath(dir), []byte(tok+"\n"), 0o600); err != nil {
		return "", err
	}
	return tok, nil
}

func writeAgentFrame(w io.Writer, typ byte, payload []byte) error {
	var hdr [5]byte
	hdr[0] = typ
	binary.BigEndian.PutUint32(hdr[1:], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

func readAgentFrame(r io.Reader) (byte, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(hdr[1:])
	if n > maxAgentFrame {
		return 0, nil, fmt.Errorf("agent frame too large: %d", n)
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return hdr[0], payload, nil
}

// AgentOptions wires the agent process: where state lives, how to
// build the real capture source/injector (tests inject fakes), and
// where permission probes are published.
type AgentOptions struct {
	Dir         string
	Logf        func(format string, args ...any)
	NewSource   func() VideoSource
	NewInjector func() Injector
	// OnPermissions is called on start and every 15 s with this
	// process's TCC probe (the agent is the grant subject now).
	OnPermissions func(supported, screen, access bool, subject string)
}

func (o *AgentOptions) logf(format string, args ...any) {
	if o.Logf != nil {
		o.Logf(format, args...)
	}
}

// RunAgent serves host sessions until ctx ends. It is the
// `polaris-client rd-agent` entry point, run by the per-user
// LaunchAgent on macOS.
func RunAgent(ctx context.Context, opts AgentOptions) error {
	if opts.NewSource == nil {
		opts.NewSource = func() VideoSource { return NewScreenSource(opts.Dir, opts.Logf) }
	}
	if opts.NewInjector == nil {
		opts.NewInjector = func() Injector { return NewInjector(opts.Logf) }
	}
	token, err := agentToken(opts.Dir, true)
	if err != nil {
		return err
	}
	sock := AgentSocketPath(opts.Dir)
	_ = os.Remove(sock) // stale socket from a crashed agent
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return fmt.Errorf("rd agent listen: %w", err)
	}
	defer ln.Close()
	defer os.Remove(sock)
	_ = os.Chmod(sock, 0o600)
	opts.logf("rd: host agent ready (user session, socket %s)", sock)

	if opts.OnPermissions != nil {
		probe := func() {
			supported, screen, access := ProbePermissions()
			subject, _ := os.Executable()
			opts.OnPermissions(supported, screen, access, subject)
		}
		probe()
		go func() {
			t := time.NewTicker(15 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					probe()
				}
			}
		}()
	}

	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go serveAgentConn(ctx, conn, token, opts)
	}
}

func serveAgentConn(ctx context.Context, conn net.Conn, token string, opts AgentOptions) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReader(conn)
	line, err := br.ReadString('\n')
	if err != nil {
		return
	}
	var hello struct {
		Token string `json:"token"`
		Probe bool   `json:"probe,omitempty"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(line)), &hello) != nil ||
		subtle.ConstantTimeCompare([]byte(hello.Token), []byte(token)) != 1 {
		opts.logf("rd: host agent refused a connection with a bad token")
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	if hello.Probe {
		_ = writeAgentFrame(conn, 'P', []byte("ok"))
		return
	}
	opts.logf("rd: host agent session started (capture+inject in user session)")

	sessCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	injector := opts.NewInjector()
	src := opts.NewSource()
	go func() { // input + quality events daemon -> agent
		for {
			typ, payload, err := readAgentFrame(br)
			if err != nil {
				cancel()
				return
			}
			switch typ {
			case 'I':
				var ev InputEvent
				if json.Unmarshal(payload, &ev) == nil && injector != nil {
					injector.Apply(ev)
				}
			case 'D': // display id
				if dc, ok := src.(DisplayController); ok {
					dc.SetDisplay(string(payload))
				}
			case 'Q': // quality tier name, or "keyframe"
				if qc, ok := src.(QualityController); ok {
					if string(payload) == "keyframe" {
						qc.RequestKeyframe()
					} else {
						qc.SetQuality(string(payload))
					}
				}
			}
		}
	}()

	var wmu sync.Mutex
	emit := func(au []byte) {
		wmu.Lock()
		_ = writeAgentFrame(conn, 'V', au)
		wmu.Unlock()
	}
	// Secure-desktop state is only observable inside the user
	// session: the daemon (SYSTEM, session 0) cannot open the
	// input desktop at all, which read as "always secure".
	go func() {
		active := SecureDesktopActive()
		send := func() {
			v := "0"
			if active {
				v = "1"
			}
			wmu.Lock()
			_ = writeAgentFrame(conn, 'S', []byte(v))
			wmu.Unlock()
		}
		send()
		for {
			select {
			case <-sessCtx.Done():
				return
			case <-time.After(2 * time.Second):
			}
			if now := SecureDesktopActive(); now != active {
				active = now
				send()
			}
		}
	}()
	if src == nil {
		wmu.Lock()
		_ = writeAgentFrame(conn, 'E', []byte("本机没有可用的抓屏源"))
		wmu.Unlock()
		return
	}
	if dc, ok := src.(DisplayController); ok {
		if list := dc.Displays(); len(list) > 0 {
			raw, _ := json.Marshal(list)
			wmu.Lock()
			_ = writeAgentFrame(conn, 'D', raw)
			wmu.Unlock()
		}
	}
	if err := src.Start(sessCtx, emit); err != nil && sessCtx.Err() == nil {
		opts.logf("rd: host agent capture failed: %v", err)
		wmu.Lock()
		_ = writeAgentFrame(conn, 'E', []byte(err.Error()))
		wmu.Unlock()
	}
	opts.logf("rd: host agent session ended")
}

// AgentReachable reports whether a host agent answers on the
// socket (used by the daemon's self-heal before bootstrapping
// the LaunchAgent again).
func AgentReachable(dir string) bool {
	token, err := agentToken(dir, false)
	if err != nil {
		return false
	}
	conn, err := net.DialTimeout("unix", AgentSocketPath(dir), 2*time.Second)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	raw, _ := json.Marshal(map[string]any{"token": token, "probe": true})
	if _, err := conn.Write(append(raw, '\n')); err != nil {
		return false
	}
	typ, _, err := readAgentFrame(conn)
	return err == nil && typ == 'P'
}

// agentHost is the daemon-side pair: a VideoSource and Injector
// sharing one agent connection per session.
type agentHost struct {
	dir  string
	logf func(format string, args ...any)

	mu          sync.Mutex
	conn        net.Conn
	pendingTier string
	displays    []Display
	secureDesk  bool
	wmu         sync.Mutex
}

// NewAgentHost builds the paired source/injector for one hosted
// session. The connection is dialed lazily on Start; input events
// arriving before that are dropped (the viewer cannot send any
// before the picture path exists anyway).
func NewAgentHost(dir string, logf func(format string, args ...any)) (VideoSource, Injector) {
	h := &agentHost{dir: dir, logf: logf}
	return h, h
}

// SetQuality forwards the tier to the agent ('Q' frame); before
// the session connection exists it is remembered and sent on
// connect, so an early auto-adapt step is not lost.
func (h *agentHost) SetQuality(tier string) {
	h.mu.Lock()
	h.pendingTier = tier
	conn := h.conn
	h.mu.Unlock()
	if conn == nil {
		return
	}
	h.wmu.Lock()
	_ = writeAgentFrame(conn, 'Q', []byte(tier))
	h.wmu.Unlock()
}

// SecureDesktop reports the agent's latest secure-desktop state
// ('S' frames); false until the agent says otherwise.
func (h *agentHost) SecureDesktop() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.secureDesk
}

func (h *agentHost) Displays() []Display {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Display(nil), h.displays...)
}

func (h *agentHost) SetDisplay(id string) {
	h.mu.Lock()
	conn := h.conn
	h.mu.Unlock()
	if conn == nil {
		return
	}
	h.wmu.Lock()
	_ = writeAgentFrame(conn, 'D', []byte(id))
	h.wmu.Unlock()
}

func (h *agentHost) RequestKeyframe() {
	h.mu.Lock()
	conn := h.conn
	h.mu.Unlock()
	if conn == nil {
		return
	}
	h.wmu.Lock()
	_ = writeAgentFrame(conn, 'Q', []byte("keyframe"))
	h.wmu.Unlock()
}

func (h *agentHost) Apply(ev InputEvent) {
	h.mu.Lock()
	conn := h.conn
	h.mu.Unlock()
	if conn == nil {
		return
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	h.wmu.Lock()
	_ = writeAgentFrame(conn, 'I', raw)
	h.wmu.Unlock()
}

func (h *agentHost) Start(ctx context.Context, emit func(au []byte)) error {
	token, err := agentToken(h.dir, false)
	if err != nil {
		return fmt.Errorf("被控宿主（用户会话 LaunchAgent）未就绪：令牌缺失，请重新登录 macOS 或重装客户端后重试")
	}
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(ctx, "unix", AgentSocketPath(h.dir))
	if err != nil {
		return fmt.Errorf("被控宿主（用户会话 LaunchAgent）未运行：%v（请确认已登录 macOS 桌面，daemon 会自动拉起；仍不行请重装客户端）", err)
	}
	defer conn.Close()
	h.mu.Lock()
	h.conn = conn
	pending := h.pendingTier
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.conn = nil
		h.mu.Unlock()
	}()
	raw, _ := json.Marshal(map[string]any{"token": token})
	if _, err := conn.Write(append(raw, '\n')); err != nil {
		return fmt.Errorf("连接被控宿主失败：%w", err)
	}
	if pending != "" {
		h.wmu.Lock()
		_ = writeAgentFrame(conn, 'Q', []byte(pending))
		h.wmu.Unlock()
	}
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()
	frames := 0
	for {
		typ, payload, err := readAgentFrame(conn)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if frames == 0 {
				return fmt.Errorf("被控宿主连接中断且未出画面：%w", err)
			}
			return fmt.Errorf("被控宿主连接中断：%w", err)
		}
		switch typ {
		case 'D':
			var list []Display
			if json.Unmarshal(payload, &list) == nil {
				h.mu.Lock()
				h.displays = list
				h.mu.Unlock()
			}
		case 'S':
			h.mu.Lock()
			h.secureDesk = string(payload) == "1"
			h.mu.Unlock()
		case 'V':
			frames++
			emit(payload)
		case 'E':
			return fmt.Errorf("%s", string(payload))
		}
	}
}
