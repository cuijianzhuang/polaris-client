package internal

import (
	"strings"
	"testing"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/direct"
	"github.com/cuijianzhuang/polaris-client/internal/identity"
	"github.com/cuijianzhuang/polaris-client/internal/mesh"
	"github.com/cuijianzhuang/polaris-client/internal/panel"
)

func directSnap(t *testing.T) (*panel.PeersSnapshot, string, string) {
	t.Helper()
	hubKP := mustKey()
	peerKP, err := identity.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	psk, _ := identity.GeneratePSK()
	peerHex, _ := identity.KeyToHex(peerKP.PublicKey)
	snap := &panel.PeersSnapshot{
		InboundID:   "ib1",
		AllowDirect: true,
		Hub:         panel.Hub{ServerPublicKey: hubKP, Host: "203.0.113.7", Port: 51820, Pool: "10.12.0.0/24", MTU: 1280},
		Self:        panel.Self{Address: "10.12.0.2"},
		Peers: []panel.Peer{{
			DeviceID: "dev2", Address: "10.12.0.3", PublicKey: peerKP.PublicKey,
			Subnets:   []string{"192.168.1.0/24"},
			Endpoints: []panel.EndpointCandidate{{Host: "1.2.3.4", Port: 51820, Kind: "public"}},
			PSK:       psk,
		}},
	}
	return snap, peerHex, psk
}

func TestDirectStateMachineLifecycle(t *testing.T) {
	snap, peerHex, _ := directSnap(t)
	m := direct.NewManager()
	t0 := time.Unix(1_700_000_000, 0)

	// first sight of endpoints: probing, /32 only
	if !m.Update(snap, nil, t0) {
		t.Fatal("first update should change state")
	}
	dec := m.Decision(snap)
	if len(dec) != 1 || len(dec[0].Subnets) != 0 || dec[0].Endpoint != "1.2.3.4:51820" {
		t.Fatalf("probing decision = %+v", dec)
	}

	// handshake appears; not yet stable
	ages := map[string]int64{peerHex: t0.Add(5 * time.Second).Unix()}
	m.Update(snap, ages, t0.Add(5*time.Second))
	if got := m.Decision(snap); len(got) != 1 || len(got[0].Subnets) != 0 {
		t.Fatalf("pre-stable decision = %+v", got)
	}
	// stable for 15s of freshness: promoted, subnets move over
	ages[peerHex] = t0.Add(21 * time.Second).Unix()
	if !m.Update(snap, ages, t0.Add(21*time.Second)) {
		t.Fatal("promotion should change state")
	}
	dec = m.Decision(snap)
	if len(dec) != 1 || len(dec[0].Subnets) != 1 {
		t.Fatalf("direct decision = %+v", dec)
	}

	// render: hub loses the promoted subnet, direct peer carries it
	selfKP, _ := identity.GenerateKeyPair()
	ownPSK, _ := identity.GeneratePSK()
	cfg, err := mesh.RenderDirect(0, snap, selfKP.PrivateKey, ownPSK, dec)
	if err != nil {
		t.Fatal(err)
	}
	hubPart := cfg.UAPI[:strings.Index(cfg.UAPI, "public_key="+mustHex(t, snap.Peers[0].PublicKey))]
	_ = hubPart
	if strings.Count(cfg.UAPI, "allowed_ip=192.168.1.0/24") != 1 {
		t.Fatalf("promoted subnet must appear exactly once (on the direct peer):\n%s", cfg.UAPI)
	}
	if !strings.Contains(cfg.UAPI, "allowed_ip=10.12.0.3/32") {
		t.Fatalf("direct /32 missing:\n%s", cfg.UAPI)
	}

	// handshake goes stale: demote to relay
	stale := map[string]int64{peerHex: t0.Add(21 * time.Second).Unix()}
	if !m.Update(snap, stale, t0.Add(200*time.Second)) {
		t.Fatal("demotion should change state")
	}
	if got := m.Decision(snap); len(got) != 0 {
		t.Fatalf("after demotion decision = %+v", got)
	}
}

func mustHex(t *testing.T, b64 string) string {
	t.Helper()
	h, err := identity.KeyToHex(b64)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestDirectProbeFailureBackoff(t *testing.T) {
	snap, _, _ := directSnap(t)
	m := direct.NewManager()
	t0 := time.Unix(1_700_000_000, 0)
	m.Update(snap, nil, t0) // probing
	// 46s without a handshake: probe round fails -> relay
	if !m.Update(snap, nil, t0.Add(46*time.Second)) {
		t.Fatal("probe failure should change state")
	}
	if got := m.Decision(snap); len(got) != 0 {
		t.Fatalf("failed probe should leave relay only, got %+v", got)
	}
	// still inside the 60s backoff: no re-probe
	if m.Update(snap, nil, t0.Add(60*time.Second)) {
		t.Fatal("backoff should suppress re-probe")
	}
	// after backoff: probing again
	if !m.Update(snap, nil, t0.Add(107*time.Second)) {
		t.Fatal("re-probe after backoff should change state")
	}
	if got := m.Decision(snap); len(got) != 1 {
		t.Fatalf("re-probe decision = %+v", got)
	}
}

func TestDirectIneligiblePeerStaysRelay(t *testing.T) {
	snap, _, _ := directSnap(t)
	snap.Peers[0].PSK = "" // panel withholds PSK when direct is off for the pair
	m := direct.NewManager()
	t0 := time.Unix(1_700_000_000, 0)
	m.Update(snap, nil, t0)
	if got := m.Decision(snap); len(got) != 0 {
		t.Fatalf("ineligible peer must stay relay, got %+v", got)
	}
}

func TestParseHandshakeAges(t *testing.T) {
	dump := "public_key=aaaa\nlast_handshake_time_sec=1700000123\npublic_key=bbbb\nlast_handshake_time_sec=0\n"
	ages := mesh.ParseHandshakeAges(dump)
	if ages["aaaa"] != 1700000123 || ages["bbbb"] != 0 {
		t.Fatalf("ages = %v", ages)
	}
}
