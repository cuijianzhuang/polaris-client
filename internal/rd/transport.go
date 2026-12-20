package rd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// HandshakePort is where the host listens for session handshakes
// on its tunnel addresses after panel consent.
const HandshakePort = 47920

type handshakeMsg struct {
	SessionID  string `json:"sessionId"`
	FromDevice string `json:"fromDeviceId"`
	Offer      string `json:"offer,omitempty"`
	Answer     string `json:"answer,omitempty"`
	Nonce      string `json:"nonce"`
	Tag        string `json:"tag"`
}

// Session is one live WebRTC connection (either role).
type Session struct {
	PC       *webrtc.PeerConnection
	Input    *webrtc.DataChannel
	FileDC   *webrtc.DataChannel
	fileMu   sync.Mutex
	fileSend *fileSendState
	Packets  atomic.Int64
	OnInput  func(ev InputEvent)
	closed   atomic.Bool

	mu              sync.Mutex
	displays        []Display // host monitors reported by the peer (controller side)
	pendingDisplays []Display // to report on input-channel open (host side)
	hostError       string    // last StatusEvent error from the host (controller side)
	lastStatus      string    // last status we owe the controller (host side)
}

// Displays returns the host monitors reported over the status
// channel (empty until the host answers).
func (s *Session) Displays() []Display {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Display(nil), s.displays...)
}

// HostError returns the capture/host failure the peer reported
// over the data channel, "" when none. The viewer polls this so
// a dead capture source surfaces as text instead of black.
func (s *Session) HostError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hostError
}

func (s *Session) setHostError(msg string) {
	s.mu.Lock()
	s.hostError = msg
	s.mu.Unlock()
}

// sendStatus pushes a StatusEvent to the controller, retrying
// briefly while the data channel finishes opening.
func (s *Session) sendStatus(msg string) {
	// Remember it: capture can fail before the data channel
	// opens (ffmpeg missing, agent down), and a status dropped
	// then leaves the controller with only the generic no-frame
	// hint. wireDataChannel re-sends on open.
	s.mu.Lock()
	s.lastStatus = msg
	s.mu.Unlock()
	go func() {
		for i := 0; i < 30; i++ {
			if s.Input != nil && s.Input.ReadyState() == webrtc.DataChannelStateOpen {
				raw, _ := json.Marshal(StatusEvent{Type: "status", Error: msg})
				if s.Input.SendText(string(raw)) == nil {
					return
				}
			}
			time.Sleep(time.Second)
		}
	}()
}

// sendClear clears a previous status notice on the controller.
func (s *Session) sendClear() {
	s.mu.Lock()
	s.lastStatus = ""
	in := s.Input
	s.mu.Unlock()
	if in == nil || in.ReadyState() != webrtc.DataChannelStateOpen {
		return
	}
	raw, _ := json.Marshal(StatusEvent{Type: "status", Clear: true})
	_ = in.SendText(string(raw))
}

func (s *Session) Close() {
	if s.closed.Swap(true) {
		return
	}
	_ = s.PC.Close()
}

// Stats returns the media path's round-trip time (ms, -1 when
// unknown) and cumulative inbound RTP bytes, for the controller
// status bar. Bitrate is derived by the caller from successive
// byte counts.
func (s *Session) Stats() (rttMs int, bytesReceived uint64) {
	rttMs = -1
	if s.PC == nil {
		return rttMs, 0
	}
	for _, st := range s.PC.GetStats() {
		switch v := st.(type) {
		case webrtc.ICECandidatePairStats:
			if v.State == webrtc.StatsICECandidatePairStateSucceeded && v.CurrentRoundTripTime > 0 {
				rttMs = int(v.CurrentRoundTripTime * 1000)
			}
		case webrtc.InboundRTPStreamStats:
			bytesReceived += v.BytesReceived
		}
	}
	return rttMs, bytesReceived
}

// SendInput pushes one input event (controller side).
func (s *Session) SendInput(ev InputEvent) error {
	if s.Input == nil {
		return fmt.Errorf("no input channel")
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return s.Input.SendText(string(raw))
}

func newPeerConnection(tunnelIPs []string) (*webrtc.PeerConnection, error) {
	se := webrtc.SettingEngine{}
	// No ICE servers are configured, so only host candidates can
	// ever appear (design: no STUN/TURN). NAT1To1 + the IP filter
	// pin those host candidates to the tunnel addresses.
	if len(tunnelIPs) > 0 {
		se.SetNAT1To1IPs(tunnelIPs, webrtc.ICECandidateTypeHost)
		allowed := map[string]bool{}
		for _, s := range tunnelIPs {
			allowed[s] = true
		}
		se.SetIPFilter(func(ip net.IP) bool {
			return ip.IsLoopback() || allowed[ip.String()]
		})
	}
	api := webrtc.NewAPI(webrtc.WithSettingEngine(se))
	return api.NewPeerConnection(webrtc.Configuration{})
}

func waitGathered(ctx context.Context, pc *webrtc.PeerConnection) (string, error) {
	done := webrtc.GatheringCompletePromise(pc)
	select {
	case <-done:
		return pc.LocalDescription().SDP, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (s *Session) wireDataChannel(dc *webrtc.DataChannel) {
	dc.OnOpen(func() {
		s.mu.Lock()
		msg := s.lastStatus
		displays := s.pendingDisplays
		s.mu.Unlock()
		if msg != "" {
			raw, _ := json.Marshal(StatusEvent{Type: "status", Error: msg})
			_ = dc.SendText(string(raw))
		}
		if len(displays) > 1 {
			raw, _ := json.Marshal(StatusEvent{Type: "status", Displays: displays})
			_ = dc.SendText(string(raw))
		}
	})
	dc.OnMessage(func(msg webrtc.DataChannelMessage) {
		var ev InputEvent
		if err := json.Unmarshal(msg.Data, &ev); err == nil && s.OnInput != nil {
			s.OnInput(ev)
		}
	})
}

func (s *Session) waitConnected(ctx context.Context) error {
	done := make(chan struct{})
	var once sync.Once
	s.PC.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateConnected {
			once.Do(func() { close(done) })
		}
	})
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(25 * time.Second):
		return fmt.Errorf("webrtc connect timeout")
	}
}

// --- Controller side ---------------------------------------------

// DialSession performs the signed handshake to the host's tunnel
// address and returns a connected session.
func DialSession(ctx context.Context, hostAddr, sessionID, ourDeviceID, ourPrivateB64, hostPublicB64 string, tunnelIPs []string) (*Session, error) {
	return DialSessionWithTrack(ctx, hostAddr, sessionID, ourDeviceID, ourPrivateB64, hostPublicB64, tunnelIPs, nil)
}

// DialSessionWithTrack is DialSession with a hook for the host's
// video track: onTrack (when set) takes over reading the track —
// the in-app viewer's forwarder does — instead of the default
// drain-and-count.
func DialSessionWithTrack(ctx context.Context, hostAddr, sessionID, ourDeviceID, ourPrivateB64, hostPublicB64 string, tunnelIPs []string, onTrack func(*webrtc.TrackRemote)) (*Session, error) {
	pc, err := newPeerConnection(tunnelIPs)
	if err != nil {
		return nil, err
	}
	sess := &Session{PC: pc}
	dc, err := pc.CreateDataChannel("input", nil)
	if err != nil {
		return nil, err
	}
	sess.Input = dc
	if fdc, err := pc.CreateDataChannel("file", nil); err == nil {
		sess.FileDC = fdc
		sess.wireFileSender()
	}
	dc.OnMessage(func(msg webrtc.DataChannelMessage) {
		var st StatusEvent
		if json.Unmarshal(msg.Data, &st) == nil && st.Type == "status" {
			if len(st.Displays) > 0 {
				sess.mu.Lock()
				sess.displays = st.Displays
				sess.mu.Unlock()
			}
			if st.Clear {
				sess.setHostError("")
			} else if st.Error != "" {
				sess.setHostError(st.Error)
			}
		}
	})
	// A video transceiver so the host's screen track has a home.
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		return nil, err
	}
	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if onTrack != nil {
			onTrack(track)
			return
		}
		for {
			if _, _, err := track.ReadRTP(); err != nil {
				return
			}
			sess.Packets.Add(1)
		}
	})
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return nil, err
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		return nil, err
	}
	sdp, err := waitGathered(ctx, pc)
	if err != nil {
		return nil, err
	}
	shared, err := SharedSecret(ourPrivateB64, hostPublicB64)
	if err != nil {
		return nil, err
	}
	nonce := fmt.Sprintf("%d", time.Now().UnixNano())
	msg := handshakeMsg{SessionID: sessionID, FromDevice: ourDeviceID, Offer: sdp, Nonce: nonce, Tag: HandshakeTag(shared, sessionID, sdp, nonce)}
	answer, err := exchange(ctx, hostAddr, msg)
	if err != nil {
		return nil, err
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		return nil, err
	}
	if err := sess.waitConnected(ctx); err != nil {
		return nil, err
	}
	return sess, nil
}

func exchange(ctx context.Context, hostAddr string, msg handshakeMsg) (string, error) {
	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", hostAddr)
	if err != nil {
		return "", fmt.Errorf("dial host handshake: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	raw, _ := json.Marshal(msg)
	if _, err := conn.Write(append(raw, '\n')); err != nil {
		return "", err
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("read handshake answer: %w", err)
	}
	var resp handshakeMsg
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &resp); err != nil {
		return "", err
	}
	if resp.Answer == "" {
		return "", fmt.Errorf("host refused the handshake")
	}
	return resp.Answer, nil
}

// --- Host side -----------------------------------------------------

// HostServer answers handshakes for accepted sessions.
// LookupPeer resolves (sessionID) → the controller's identity
// public key (base64) and whether that session may proceed.
type HostServer struct {
	OurPrivateB64 string
	OurDeviceID   string
	LookupPeer    func(sessionID string) (controllerDeviceID, controllerPublicB64 string, ok bool)
	Injector      Injector
	Source        VideoSource // nil = placeholder video (tests, unsupported hosts)
	// NewHost, when set, builds a fresh paired source+injector
	// per session (macOS: one user-session agent connection).
	// It takes precedence over Source/Injector.
	NewHost   func() (VideoSource, Injector)
	TunnelIPs []string
	// Permissions, when set, gates input/clipboard per event
	// (read live so toggling mid-session takes effect).
	Permissions func() (input, clipboard, file bool)
	// FileDir receives transferred files (state dir downloads/).
	FileDir string
	// OnFileReceived fires after a complete file lands.
	OnFileReceived func(path string, size int64)
	Logf           func(format string, args ...any)
	OnSession      func(sessionID string, sess *Session)
}

// Serve accepts handshakes until ctx ends.
func (h *HostServer) Serve(ctx context.Context, ln net.Listener) {
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go h.handle(ctx, conn)
	}
}

// Listen binds the handshake port.
func (h *HostServer) Listen() (net.Listener, error) {
	return net.Listen("tcp", fmt.Sprintf(":%d", HandshakePort))
}

func (h *HostServer) handle(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return
	}
	var msg handshakeMsg
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &msg); err != nil {
		return
	}
	ctrlDevice, ctrlPub, ok := h.LookupPeer(msg.SessionID)
	if !ok || ctrlDevice != msg.FromDevice {
		h.logf("rd: handshake for unknown/unaccepted session %s refused", msg.SessionID)
		return
	}
	shared, err := SharedSecret(h.OurPrivateB64, ctrlPub)
	if err != nil || !VerifyTag(shared, msg.SessionID, msg.Offer, msg.Nonce, msg.Tag) {
		h.logf("rd: handshake authentication failed for session %s", msg.SessionID)
		return
	}
	pc, err := newPeerConnection(h.TunnelIPs)
	if err != nil {
		return
	}
	source, injector := h.Source, h.Injector
	if h.NewHost != nil {
		source, injector = h.NewHost()
	}
	qc, _ := source.(QualityController)
	dc2, _ := source.(DisplayController)
	qos := newQoSState()
	var dispMu sync.Mutex
	dispX, dispY := 0, 0
	var blockedOnce sync.Once
	sess := &Session{PC: pc}
	sess.OnInput = func(ev InputEvent) {
		switch ev.Type {
		case "quality":
			qos.setMode(ev.Tier, qc, h.logf)
			return
		case "keyframe":
			if qc != nil {
				qc.RequestKeyframe()
			}
			return
		case "display":
			if dc2 != nil {
				dc2.SetDisplay(ev.DisplayID)
				if d, ok := findDisplay(dc2.Displays(), ev.DisplayID); ok {
					dispMu.Lock()
					dispX, dispY = d.X, d.Y
					dispMu.Unlock()
				}
			}
			return
		}
		if ev.Type == "mouse" {
			dispMu.Lock()
			ev.X += dispX
			ev.Y += dispY
			dispMu.Unlock()
		}
		if h.Permissions != nil {
			input, clipboard, _ := h.Permissions()
			blocked := (ev.Type == "clipboard" && !clipboard) ||
				((ev.Type == "mouse" || ev.Type == "key") && !input)
			if blocked {
				blockedOnce.Do(func() {
					h.logf("rd: blocked %s event (host permission off)", ev.Type)
					sess.sendStatus("对方已禁用" + map[string]string{
						"clipboard": "剪贴板同步", "mouse": "键鼠控制", "key": "键鼠控制",
					}[ev.Type] + "，仅可观看画面")
				})
				return
			}
		}
		if injector != nil {
			injector.Apply(ev)
		}
	}
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		switch dc.Label() {
		case "input":
			sess.Input = dc
			sess.wireDataChannel(dc)
			if dc2 != nil {
				sess.mu.Lock()
				sess.pendingDisplays = dc2.Displays()
				sess.mu.Unlock()
			}
		case "file":
			sess.FileDC = dc
			h.wireFileReceiver(dc)
		}
	})
	// Video: a real capture source when the host has one
	// (sample track), else the placeholder source, which sends
	// one tiny RTP packet per second so the transport path is
	// exercised end to end.
	var sampleTrack *webrtc.TrackLocalStaticSample
	var rtpTrack *webrtc.TrackLocalStaticRTP
	if source != nil {
		sampleTrack, err = webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264}, "screen", "polaris-rd")
		if err != nil {
			return
		}
		if _, err := pc.AddTrack(sampleTrack); err != nil {
			return
		}
	} else {
		rtpTrack, err = webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264}, "screen", "polaris-rd")
		if err != nil {
			return
		}
		if _, err := pc.AddTrack(rtpTrack); err != nil {
			return
		}
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: msg.Offer}); err != nil {
		return
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return
	}
	if err := pc.SetLocalDescription(answer); err != nil {
		return
	}
	sdp, err := waitGathered(ctx, pc)
	if err != nil {
		return
	}
	resp, _ := json.Marshal(handshakeMsg{SessionID: msg.SessionID, Answer: sdp, Nonce: msg.Nonce})
	if _, err := conn.Write(append(resp, '\n')); err != nil {
		return
	}
	if err := sess.waitConnected(ctx); err != nil {
		h.logf("rd: session %s did not connect: %v", msg.SessionID, err)
		return
	}
	if sampleTrack != nil {
		if qc != nil {
			go qos.adapt(ctx, sess, qc, h.logf)
		}
		// Secure-desktop notice (Windows UAC/login): capture
		// goes black there; tell the controller why, and clear
		// the notice when the Default desktop returns.
		go func() {
			active := false
			for {
				select {
				case <-ctx.Done():
					return
				case <-time.After(2 * time.Second):
				}
				now := false
				if sd, ok := dc2.(interface{ SecureDesktop() bool }); ok && dc2 != nil {
					now = sd.SecureDesktop()
				}
				if now == active {
					continue
				}
				active = now
				if now {
					sess.sendStatus("对方处于安全桌面（UAC 提示/登录界面），画面暂停，操作完成后自动恢复")
				} else {
					sess.sendClear()
				}
			}
		}()
		if dc2 != nil {
			// The agent reports its monitors after capture
			// starts, possibly after the input channel opened;
			// poll briefly and (re)send the list when it lands.
			go func() {
				for i := 0; i < 15; i++ {
					if list := dc2.Displays(); len(list) > 1 {
						sess.mu.Lock()
						sess.pendingDisplays = list
						in := sess.Input
						sess.mu.Unlock()
						if in != nil && in.ReadyState() == webrtc.DataChannelStateOpen {
							raw, _ := json.Marshal(StatusEvent{Type: "status", Displays: list})
							_ = in.SendText(string(raw))
						}
						return
					}
					select {
					case <-ctx.Done():
						return
					case <-time.After(2 * time.Second):
					}
				}
			}()
		}
		srcCtx, stopSource := context.WithCancel(ctx)
		pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
			switch state {
			case webrtc.PeerConnectionStateClosed, webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateDisconnected:
				stopSource()
			}
		})
		go func() {
			last := time.Now()
			if err := source.Start(srcCtx, func(au []byte) {
				now := time.Now()
				d := now.Sub(last)
				last = now
				if d < time.Millisecond || d > time.Second {
					d = 33 * time.Millisecond
				}
				_ = sampleTrack.WriteSample(media.Sample{Data: au, Duration: d})
			}); err != nil {
				h.logf("rd: screen source stopped: %v", err)
				// Tell the controller why its viewer is black;
				// without this the session looks connected and
				// healthy while carrying no picture at all.
				sess.sendStatus("被控端抓屏失败：" + err.Error())
			}
		}()
	} else {
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			seq := uint16(0)
			for range t.C {
				if sess.closed.Load() {
					return
				}
				seq++
				_ = rtpTrack.WriteRTP(&rtp.Packet{
					Header:  rtp.Header{Version: 2, SequenceNumber: seq, Timestamp: uint32(time.Now().Unix())},
					Payload: []byte{0x00, 0x00, 0x00, 0x01, 0x67},
				})
			}
		}()
	}
	if h.OnSession != nil {
		h.OnSession(msg.SessionID, sess)
	}
}

func (h *HostServer) logf(format string, args ...any) {
	if h.Logf != nil {
		h.Logf(format, args...)
	}
}
