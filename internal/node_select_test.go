package internal

import (
	"testing"

	"github.com/cuijianzhuang/polaris-client/internal/store"
)

func TestPreferredInboundRoundtripAndGate(t *testing.T) {
	dir := t.TempDir()
	if got := store.PreferredInbound(dir); got != "" {
		t.Fatalf("unset preference = %q, want empty", got)
	}
	if !store.InboundSelected("ib1", "") || !store.InboundSelected("ib2", "") {
		t.Fatal("no preference must select every inbound")
	}
	if err := store.SetPreferredInbound(dir, "ib2"); err != nil {
		t.Fatal(err)
	}
	if got := store.PreferredInbound(dir); got != "ib2" {
		t.Fatalf("preference = %q", got)
	}
	if store.InboundSelected("ib1", "ib2") || !store.InboundSelected("ib2", "ib2") {
		t.Fatal("gate must admit only the pinned inbound")
	}
	if err := store.SetPreferredInbound(dir, ""); err != nil {
		t.Fatal(err)
	}
	if got := store.PreferredInbound(dir); got != "" {
		t.Fatalf("cleared preference = %q", got)
	}
}

func TestMeshStatusRoundtrip(t *testing.T) {
	dir := t.TempDir()
	want := store.MeshStatus{InboundID: "ib1", Tag: "wg-tokyo", Up: true, HubRTTMillis: 84, Peers: 3, DirectPeers: 1, UpdatedAt: 1700000000}
	if err := store.WriteMeshStatus(dir, want); err != nil {
		t.Fatal(err)
	}
	got, ok := store.ReadMeshStatus(dir, "ib1")
	if !ok || got != want {
		t.Fatalf("status = %+v, %v", got, ok)
	}
	if _, ok := store.ReadMeshStatus(dir, "missing"); ok {
		t.Fatal("missing status must report not-ok")
	}
}
