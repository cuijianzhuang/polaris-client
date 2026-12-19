package internal

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cuijianzhuang/polaris-client/internal/identity"
	"github.com/cuijianzhuang/polaris-client/internal/mesh"
	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// fakePanel implements the C0 control-plane shapes for tests.
type fakePanel struct {
	token string
}

func (f *fakePanel) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/wg-client/register", func(w http.ResponseWriter, r *http.Request) {
		var req panel.RegisterRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Code != "CODE1" {
			http.Error(w, `{"error":"bad code"}`, http.StatusBadRequest)
			return
		}
		fp, _ := identity.Fingerprint(req.PublicKey)
		_ = json.NewEncoder(w).Encode(panel.RegisterResponse{
			DeviceToken: "tok-123", UserID: "u1", Username: "cui",
			DeviceID: "dev1", PublicKey: req.PublicKey, Fingerprint: fp,
		})
	})
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer tok-123" {
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("/api/v1/wg-client/auth-exchange", func(w http.ResponseWriter, r *http.Request) {
		var req panel.RegisterRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Code != "AUTH1" {
			http.Error(w, `{"error":"invalid or expired code"}`, http.StatusBadRequest)
			return
		}
		fp, _ := identity.Fingerprint(req.PublicKey)
		_ = json.NewEncoder(w).Encode(panel.RegisterResponse{
			DeviceToken: "tok-123", UserID: "u1", Username: "cui",
			DeviceID: "dev1", PublicKey: req.PublicKey, Fingerprint: fp,
		})
	})
	mux.HandleFunc("/api/v1/wg-client/subscription", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-123" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"outbounds":[{"type":"direct","tag":"direct"}]}`))
	})
	hub := panel.Hub{ServerPublicKey: mustKey(), Host: "203.0.113.7", Port: 51820, Pool: "10.12.0.0/24", MTU: 1280, ClientToClient: true}
	self := panel.Self{Address: "10.12.0.2", PublicKey: mustKey(), DeviceName: "pc"}
	mux.HandleFunc("/api/v1/wg-client/inbounds", auth(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(panel.InboundsResponse{
			UserID: "u1", DeviceID: "dev1",
			Inbounds: []panel.Inbound{{InboundID: "ib1", Tag: "wg-tokyo", Hub: hub, Self: self}},
		})
	}))
	mux.HandleFunc("/api/v1/wg-client/peers", auth(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(panel.PeersSnapshot{
			InboundID: "ib1", Tag: "wg-tokyo", Hub: hub, Self: self, Version: "vhash3", Changed: true,
			Peers: []panel.Peer{
				{DeviceID: "dev2", Address: "10.12.0.3", PublicKey: mustKey(), Subnets: []string{"192.168.1.0/24"}},
				{DeviceID: "dev3", Address: "10.12.0.4", PublicKey: mustKey(), Subnets: []string{"192.168.1.0/24", "10.9.0.0/24"}},
			},
		})
	}))
	return mux
}

func mustKey() string {
	kp, err := identity.GenerateKeyPair()
	if err != nil {
		panic(err)
	}
	return kp.PublicKey
}

func TestRegisterFlowAndState(t *testing.T) {
	srv := httptest.NewServer((&fakePanel{}).handler())
	defer srv.Close()

	kp, err := identity.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	psk, err := identity.GeneratePSK()
	if err != nil {
		t.Fatal(err)
	}
	cli := panel.New(srv.URL, "")
	resp, err := cli.Register(context.Background(), panel.RegisterRequest{
		Code: "CODE1", PublicKey: kp.PublicKey, PresharedKey: psk, DeviceName: "pc", Platform: "linux",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if resp.DeviceToken != "tok-123" || resp.DeviceID != "dev1" {
		t.Fatalf("unexpected register response: %+v", resp)
	}
	fp, _ := identity.Fingerprint(kp.PublicKey)
	if resp.Fingerprint != fp {
		t.Fatalf("fingerprint mismatch: %s vs %s", resp.Fingerprint, fp)
	}

	dir := t.TempDir()
	st := &store.State{PanelURL: srv.URL, DeviceToken: resp.DeviceToken, PrivateKey: kp.PrivateKey, PublicKey: kp.PublicKey, PSK: psk, Fingerprint: fp}
	if err := store.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("state file mode = %o, want 600", info.Mode().Perm())
		}
	}
	back, err := store.Load(dir)
	if err != nil || back.DeviceToken != "tok-123" {
		t.Fatalf("reload state: %+v err=%v", back, err)
	}

	authed := panel.New(srv.URL, resp.DeviceToken)
	in, err := authed.Inbounds(context.Background())
	if err != nil || len(in.Inbounds) != 1 {
		t.Fatalf("inbounds: %+v err=%v", in, err)
	}
	snap, err := authed.Peers(context.Background(), "ib1", "", 0)
	if err != nil || snap.Version != "vhash3" || len(snap.Peers) != 2 {
		t.Fatalf("peers: %+v err=%v", snap, err)
	}

	cfg, err := mesh.Render(0, snap, kp.PrivateKey, psk)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	for _, want := range []string{"listen_port=51820", "persistent_keepalive_interval=25", "endpoint=203.0.113.7:51820", "allowed_ip=10.12.0.0/24", "allowed_ip=192.168.1.0/24", "allowed_ip=10.9.0.0/24"} {
		if !strings.Contains(cfg.UAPI, want) {
			t.Errorf("UAPI missing %q:\n%s", want, cfg.UAPI)
		}
	}
	// duplicate subnet across peers must appear once
	if strings.Count(cfg.UAPI, "allowed_ip=192.168.1.0/24") != 1 {
		t.Errorf("subnet not deduplicated:\n%s", cfg.UAPI)
	}
	if cfg.Address != "10.12.0.2/32" {
		t.Errorf("address = %s", cfg.Address)
	}
}

func TestFullTunnelRender(t *testing.T) {
	kp, _ := identity.GenerateKeyPair()
	psk, _ := identity.GeneratePSK()
	snap := &panel.PeersSnapshot{
		InboundID: "ib1",
		Hub:       panel.Hub{ServerPublicKey: mustKey(), Host: "198.51.100.2", Port: 51820, Pool: "10.12.0.0/24", FullTunnel: true},
		Self:      panel.Self{Address: "10.12.0.2"},
	}
	cfg, err := mesh.Render(1, snap, kp.PrivateKey, psk)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cfg.UAPI, "allowed_ip=0.0.0.0/0") || strings.Contains(cfg.UAPI, "allowed_ip=10.12.0.0/24") {
		t.Errorf("full tunnel render wrong:\n%s", cfg.UAPI)
	}
	if !strings.Contains(cfg.UAPI, "listen_port=51821") {
		t.Errorf("per-inbound listen port wrong:\n%s", cfg.UAPI)
	}
}
