package appui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/cuijianzhuang/polaris-client/internal/store"
)

func TestLoadSnapshotAndPending(t *testing.T) {
	dir := t.TempDir()
	snap := LoadSnapshot(dir)
	if snap.Enrolled || len(snap.Mesh) != 0 || snap.ProxyMode != "system" {
		t.Fatalf("empty snapshot = %+v", snap)
	}
	st := &store.State{PanelURL: "https://panel.example.com", DeviceToken: "tok", Username: "cui", DeviceName: "pc", SubURL: "https://sub.example.com/x"}
	if err := store.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	_ = store.WriteMeshStatus(dir, store.MeshStatus{InboundID: "ib1", Tag: "Tokyo", Up: true})
	_ = os.WriteFile(filepath.Join(dir, "rd-pending-abc.json"), []byte("{}"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "rd-pending-def.json"), []byte("{}"), 0o600)
	snap = LoadSnapshot(dir)
	if !snap.Enrolled || snap.Username != "cui" || !snap.ProxySet || len(snap.Mesh) != 1 {
		t.Fatalf("snapshot = %+v", snap)
	}
	pend := PendingSessions(dir)
	if len(pend) != 2 || pend[0] != "abc" || pend[1] != "def" {
		t.Fatalf("pending = %v", pend)
	}
}

func TestServicePanelURLDefault(t *testing.T) {
	dir := t.TempDir()
	svc := NewService(dir, "test")
	svc.DefaultPanelURL = "https://sub.example.com"
	if got := svc.PanelURL(); got != "https://sub.example.com" {
		t.Fatalf("fresh install should prefill the stamped default, got %q", got)
	}
	if err := svc.SavePanelURL("https://panel.example.com"); err != nil {
		t.Fatal(err)
	}
	if got := svc.PanelURL(); got != "https://panel.example.com" {
		t.Fatalf("saved address must win over the stamped default, got %q", got)
	}
}

func TestSnapshotPanelURLDefault(t *testing.T) {
	dir := t.TempDir()
	svc := NewService(dir, "test")
	svc.DefaultPanelURL = "https://sub.example.com"
	if got := svc.Snapshot().PanelURL; got != "https://sub.example.com" {
		t.Fatalf("settings page should show the stamped default, got %q", got)
	}
	if err := svc.SavePanelURL("https://panel.example.com"); err != nil {
		t.Fatal(err)
	}
	if got := svc.Snapshot().PanelURL; got != "https://panel.example.com" {
		t.Fatalf("saved address must win in the snapshot too, got %q", got)
	}
}

// The desktop frontend reads camelCase keys (same shape as its
// design mock). Guard the contract: if a Snapshot field loses its
// tag, encoding/json falls back to PascalCase and the app renders
// that field as missing — this exact regression once made an
// enrolled client show 未登录 and a dash for its panel address.
func TestSnapshotJSONContract(t *testing.T) {
	snap := Snapshot{
		Enrolled: true, Username: "cui", DeviceName: "home-pc",
		PanelURL: "https://sub.example.com", ProxyMode: "tun", ProxySet: true,
		Mesh: []store.MeshStatus{{InboundID: "ib1", Tag: "Tokyo", Up: true, Peers: 2, HubRTTMillis: 47, LastHandshakeAt: 123}},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"enrolled", "username", "deviceName", "panelURL", "suspended", "proxyMode", "proxySet", "ovpn", "preferred", "mesh"} {
		if _, ok := v[k]; !ok {
			t.Errorf("snapshot JSON missing key %q (got %s)", k, raw)
		}
	}
	mesh, _ := v["mesh"].([]any)
	if len(mesh) != 1 {
		t.Fatalf("mesh = %v", v["mesh"])
	}
	item, _ := mesh[0].(map[string]any)
	for _, k := range []string{"inboundId", "tag", "up", "peers", "directPeers", "hubRTTMillis", "lastHandshakeAt"} {
		if _, ok := item[k]; !ok {
			t.Errorf("mesh item missing key %q (got %v)", k, item)
		}
	}
}

func TestSnapshotProxySetFromToken(t *testing.T) {
	dir := t.TempDir()
	// Panel-delivered subscription: a device token but no stored
	// subscription URL must still read as "configured".
	st := &store.State{PanelURL: "https://panel.example.com", DeviceToken: "tok", Username: "cui"}
	if err := store.Save(dir, st); err != nil {
		t.Fatal(err)
	}
	v := LoadSnapshot(dir)
	if !v.ProxySet {
		t.Fatal("ProxySet = false for a token-enrolled device")
	}
	// The daemon's report refines the picture with its last error.
	if err := store.WriteProxyStatus(dir, store.ProxyStatus{Configured: true, Running: false, Error: "exit status 1 — FATAL snell"}); err != nil {
		t.Fatal(err)
	}
	v = LoadSnapshot(dir)
	if v.ProxyRunning || v.ProxyError == "" {
		t.Fatalf("proxy status not surfaced: %+v", v)
	}
}
