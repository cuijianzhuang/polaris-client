package appui

import (
	"testing"

	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

func TestMergeLANHosts(t *testing.T) {
	hosts := []panel.RDHost{
		{UserID: "u1", Username: "cui", DeviceID: "aaaa1111", DeviceName: "mac", Online: false},
		{UserID: "u1", Username: "cui", DeviceID: "bbbb2222", DeviceName: "far-away", Online: true},
	}
	peers := []store.LANPeer{
		{DeviceID: "aaaa1111", Addr: "192.168.1.10"}, // panel host heard on LAN
		{DeviceID: "cccc3333", DeviceName: "lan-only", Username: "cui", UserID: "u1", Addr: "192.168.1.11"},
	}
	out := mergeLANHosts(hosts, peers)
	if len(out) != 3 {
		t.Fatalf("want 3 hosts, got %d: %+v", len(out), out)
	}
	if !out[0].Online || !out[0].LAN || out[0].LANAddr != "192.168.1.10" {
		t.Fatalf("panel host not LAN-merged: %+v", out[0])
	}
	if out[1].LAN {
		t.Fatalf("unrelated host gained LAN flag: %+v", out[1])
	}
	lan := out[2]
	if lan.DeviceID != "cccc3333" || !lan.Online || !lan.LAN || lan.UserID != "u1" {
		t.Fatalf("LAN-only host wrong: %+v", lan)
	}
}

func TestMergeLANHostsNoPeers(t *testing.T) {
	hosts := []panel.RDHost{{DeviceID: "aaaa1111"}}
	if out := mergeLANHosts(hosts, nil); len(out) != 1 || out[0].LAN {
		t.Fatalf("no-peer merge changed hosts: %+v", out)
	}
	// Panel down + LAN peers present still yields the LAN devices.
	out := mergeLANHosts(nil, []store.LANPeer{{DeviceID: "dddd4444", Addr: "192.168.1.12"}})
	if len(out) != 1 || !out[0].LAN || !out[0].Online {
		t.Fatalf("LAN-only fallback wrong: %+v", out)
	}
}
