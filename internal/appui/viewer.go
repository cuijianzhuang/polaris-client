package appui

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/cuijianzhuang/polaris-client/internal/rd"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// rdViewer is one live controller-side viewing session: a media
// session to the host over the mesh tunnel, plus a loopback WebRTC
// bridge that re-publishes the host's H.264 track to the desktop
// app's WebView (which decodes it natively — no transcoding) and
// forwards the page's input events back over the session's input
// channel.
type rdViewer struct {
	sess    *rd.Session
	pc      *webrtc.PeerConnection
	srv     *http.Server
	id      string
	packets atomic.Int64 // host RTP packets forwarded to the page

	statMu    sync.Mutex
	statBytes uint64
	statAt    time.Time
}

// OpenRDViewer dials the media session for an accepted panel
// session and starts the loopback bridge, returning the viewer
// page URL for the app to embed.
func (s *Service) OpenRDViewer(sessionID, hostDeviceID string) (string, error) {
	st, err := store.Load(s.Dir)
	if err != nil || !st.Registered() {
		return "", fmt.Errorf("not enrolled")
	}
	cli, err := s.client()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	inbounds, err := cli.Inbounds(ctx)
	if err != nil {
		return "", err
	}
	if len(inbounds.Inbounds) == 0 {
		return "", fmt.Errorf("no mesh inbounds joined; remote desktop rides the mesh")
	}
	inboundID := inbounds.Inbounds[0].InboundID
	snap, err := cli.Peers(ctx, inboundID, "", 0)
	if err != nil {
		return "", err
	}
	var hostAddr, hostPub string
	for _, p := range snap.Peers {
		if p.DeviceID == hostDeviceID {
			hostAddr = stripCIDR(p.Address)
			hostPub = p.PublicKey
		}
	}
	if hostAddr == "" {
		return "", fmt.Errorf("host has no mesh address on this inbound")
	}
	selfIP := stripCIDR(snap.Self.Address)

	// Bridge peer connection (app side): one local H.264 track fed
	// from the host track, one input data channel from the page.
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return "", err
	}
	localTrack, err := webrtc.NewTrackLocalStaticRTP(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000},
		"video", "polaris-rd")
	if err != nil {
		_ = pc.Close()
		return "", err
	}
	sender, err := pc.AddTrack(localTrack)
	if err != nil {
		_ = pc.Close()
		return "", err
	}
	go func() { // drain bridge RTCP (feedback we do not relay in v1)
		for {
			if _, _, err := sender.ReadRTCP(); err != nil {
				return
			}
		}
	}()

	v := &rdViewer{pc: pc, id: sessionID}
	sess, err := rd.DialSessionWithTrack(ctx,
		fmt.Sprintf("%s:%d", hostAddr, rd.HandshakePort),
		sessionID, st.DeviceID, st.PrivateKey, hostPub, []string{selfIP},
		func(tr *webrtc.TrackRemote) {
			go func() {
				for {
					pkt, _, err := tr.ReadRTP()
					if err != nil {
						return
					}
					// Counted here (the default drain is replaced
					// by this forwarder) so /status can tell
					// "connected, zero frames" from a live picture.
					v.packets.Add(1)
					_ = localTrack.WriteRTP(pkt)
				}
			}()
		})
	if err != nil {
		_ = pc.Close()
		log.Printf("rd: session %s media dial failed: %v", sessionID, err)
		return "", err
	}
	log.Printf("rd: session %s media connected to host %s, viewer bridge starting", sessionID, hostAddr)
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		dc.OnMessage(func(msg webrtc.DataChannelMessage) {
			var ev rd.InputEvent
			if json.Unmarshal(msg.Data, &ev) == nil {
				_ = sess.SendInput(ev)
			}
		})
	})
	_ = cli.RDReportSession(ctx, sessionID, "wg-relay")

	v.sess = sess
	mux := http.NewServeMux()
	// The page polls this until the first frame: host capture
	// errors and a zero packet count turn an infinite black
	// viewer into an explicit message.
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"packets":   v.packets.Load(),
			"hostError": sess.HostError(),
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(viewerPage))
	})
	mux.HandleFunc("/offer", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SDP string `json:"sdp"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: req.SDP}); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		answer, err := pc.CreateAnswer(nil)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := pc.SetLocalDescription(answer); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		<-webrtc.GatheringCompletePromise(pc)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"sdp": pc.LocalDescription().SDP})
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		sess.Close()
		_ = pc.Close()
		return "", err
	}
	v.srv = &http.Server{Handler: mux}
	go func() { _ = v.srv.Serve(ln) }()

	s.mu.Lock()
	old := s.viewer
	s.viewer = v
	s.mu.Unlock()
	if old != nil {
		old.close()
	}
	return "http://" + ln.Addr().String() + "/", nil
}

// RDSessionStats feeds the session status bar: media-path RTT
// (ms, -1 unknown) and inbound bitrate (kbps) derived from
// successive byte counts. Soft-zero when no viewer is live.
func (s *Service) RDSessionStats() map[string]any {
	s.mu.Lock()
	v := s.viewer
	s.mu.Unlock()
	if v == nil || v.sess == nil {
		return map[string]any{"rttMs": -1, "kbps": 0}
	}
	rtt, bytes := v.sess.Stats()
	now := time.Now()
	v.statMu.Lock()
	kbps := 0
	if !v.statAt.IsZero() && bytes >= v.statBytes {
		if dt := now.Sub(v.statAt).Seconds(); dt > 0 {
			kbps = int(float64(bytes-v.statBytes) * 8 / dt / 1000)
		}
	}
	v.statBytes, v.statAt = bytes, now
	v.statMu.Unlock()
	return map[string]any{"rttMs": rtt, "kbps": kbps}
}

// RDHostDisconnect terminates a hosted session from the app's
// being-controlled banner, via the daemon request file.
func (s *Service) RDHostDisconnect(sessionID string) error {
	return store.RequestRDHostDisconnect(s.Dir, sessionID)
}

// CloseRDViewer tears down the live viewer, if any.
func (s *Service) CloseRDViewer() {
	s.mu.Lock()
	v := s.viewer
	s.viewer = nil
	s.mu.Unlock()
	if v != nil {
		v.close()
	}
}

func (v *rdViewer) close() {
	if v.srv != nil {
		_ = v.srv.Close()
	}
	if v.sess != nil {
		v.sess.Close()
	}
	if v.pc != nil {
		_ = v.pc.Close()
	}
}

func stripCIDR(addr string) string {
	if i := strings.Index(addr, "/"); i >= 0 {
		return addr[:i]
	}
	return addr
}
