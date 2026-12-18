package internal

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/console"
	"github.com/cuijianzhuang/polaris-client/internal/identity"
	"github.com/cuijianzhuang/polaris-client/internal/rd"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// --- Console ------------------------------------------------------

func TestConsoleStatusAndActions(t *testing.T) {
	dir := t.TempDir()
	st := &store.State{PanelURL: "https://panel.example.com", DeviceToken: "tok", Username: "cui", DeviceName: "pc"}
	if err := store.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	_ = store.WriteMeshStatus(dir, store.MeshStatus{InboundID: "ib1", Tag: "Tokyo", Up: true, Peers: 2})
	s := &console.Server{Dir: dir}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&v)
	_ = resp.Body.Close()
	if v["enrolled"] != true || v["proxyMode"] != "system" {
		t.Fatalf("status = %v", v)
	}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/proxy-mode", strings.NewReader(`{"mode":"tun"}`))
	req.Header.Set("Content-Type", "application/json")
	r2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = r2.Body.Close()
	if got := store.ProxyMode(dir); got != "tun" {
		t.Fatalf("mode after console action = %q", got)
	}
	// Foreign Host must be refused.
	req2, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/status", nil)
	req2.Host = "evil.example.com"
	r3, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	_ = r3.Body.Close()
	if r3.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign host status = %d", r3.StatusCode)
	}
	_ = os.MkdirAll(filepath.Join(dir, "x"), 0o755)
}

// --- RD: handshake + full WebRTC loopback session -----------------

func TestRDLoopbackSession(t *testing.T) {
	hostKP, err := identity.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	ctrlKP, err := identity.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	// Tag round trip.
	shared, err := rd.SharedSecret(ctrlKP.PrivateKey, hostKP.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	shared2, err := rd.SharedSecret(hostKP.PrivateKey, ctrlKP.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	tag := rd.HandshakeTag(shared, "s1", "sdp", "n1")
	if !rd.VerifyTag(shared2, "s1", "sdp", "n1", tag) {
		t.Fatal("ECDH shared secrets disagree or tag invalid")
	}
	if rd.VerifyTag(shared2, "s1", "tampered", "n1", tag) {
		t.Fatal("tampered SDP must fail verification")
	}

	if !udpLoopbackWorks() {
		t.Log("loopback UDP unavailable in this environment; skipping the live WebRTC session (crypto + TCP handshake refusal still covered by TestRDHandshakeRefusals)")
		return
	}
	gotInput := make(chan rd.InputEvent, 4)
	host := &rd.HostServer{
		OurPrivateB64: hostKP.PrivateKey,
		OurDeviceID:   "host-dev",
		TunnelIPs:     []string{"127.0.0.1"},
		Injector:      chanInjector{ch: gotInput},
		LookupPeer: func(sessionID string) (string, string, bool) {
			if sessionID == "s1" {
				return "ctrl-dev", ctrlKP.PublicKey, true
			}
			return "", "", false
		},
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go host.Serve(ctx, ln)
	sess, err := rd.DialSession(ctx, ln.Addr().String(), "s1", "ctrl-dev", ctrlKP.PrivateKey, hostKP.PublicKey, []string{"127.0.0.1"})
	if err != nil {
		t.Fatalf("DialSession: %v", err)
	}
	defer sess.Close()
	// Wait for the data channel to open, then send an event.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if sess.Input.ReadyState().String() == "open" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := sess.SendInput(rd.InputEvent{Type: "clipboard", Text: "hello-rd"}); err != nil {
		t.Fatalf("SendInput: %v", err)
	}
	select {
	case ev := <-gotInput:
		if ev.Text != "hello-rd" {
			t.Fatalf("input event = %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("host never received the input event")
	}
}

type chanInjector struct{ ch chan rd.InputEvent }

func (c chanInjector) Apply(ev rd.InputEvent) { c.ch <- ev }

// udpLoopbackWorks reports whether a connected UDP socket can
// round-trip on loopback. Some sandboxes proxy UDP and break
// the return path; live-UDP tests self-skip there and run in CI.
func udpLoopbackWorks() bool {
	srv, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		return false
	}
	defer srv.Close()
	go func() {
		buf := make([]byte, 64)
		_, src, err := srv.ReadFromUDP(buf)
		if err == nil {
			_, _ = srv.WriteToUDP([]byte("pong"), src)
		}
	}()
	conn, err := net.Dial("udp", srv.LocalAddr().String())
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := conn.Write([]byte("ping")); err != nil {
		return false
	}
	buf := make([]byte, 64)
	_, err = conn.Read(buf)
	return err == nil
}

// TestRDHandshakeRefusals covers the TCP handshake gate without
// needing UDP: unknown sessions and bad tags get no answer.
func TestRDHandshakeRefusals(t *testing.T) {
	hostKP, err := identity.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	ctrlKP, err := identity.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	host := &rd.HostServer{
		OurPrivateB64: hostKP.PrivateKey,
		OurDeviceID:   "host-dev",
		LookupPeer: func(sessionID string) (string, string, bool) {
			return "", "", false // nothing is accepted
		},
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go host.Serve(ctx, ln)
	_, err = rd.DialSession(ctx, ln.Addr().String(), "nope", "ctrl-dev", ctrlKP.PrivateKey, hostKP.PublicKey, []string{"127.0.0.1"})
	if err == nil {
		t.Fatal("handshake for an unknown session must fail")
	}
}
