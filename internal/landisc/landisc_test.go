package landisc

import (
	"testing"
	"time"
)

func TestMarshalParseRoundTrip(t *testing.T) {
	a := Announcement{
		DeviceID: "1cef4e90", DeviceName: "home-pc-hasee", Username: "cui",
		UserID: "u1", Fingerprint: "ab12", PublicKey: "cHVibGlj",
		Addrs: []string{"192.168.1.20"},
	}
	data, err := Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.V != 1 || got.DeviceID != a.DeviceID || got.DeviceName != a.DeviceName ||
		got.Fingerprint != a.Fingerprint || len(got.Addrs) != 1 || got.TS == 0 {
		t.Fatalf("round trip wrong: %+v", got)
	}
}

func TestParseRejectsGarbage(t *testing.T) {
	for _, raw := range []string{
		`not json`,
		`{"v":2,"deviceId":"x"}`, // wrong version
		`{"v":1,"deviceId":""}`,  // no device
		`{"v":1,"deviceId":"` + string(make([]byte, 100)) + `"}`, // overlong id (also invalid utf8 in field)
	} {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Fatalf("accepted garbage: %q", raw)
		}
	}
}

func TestObserveAndFreshness(t *testing.T) {
	s := New("self0001")
	now := time.Now()
	data, _ := Marshal(Announcement{DeviceID: "peer0002", DeviceName: "pc", Fingerprint: "fp"})
	if !s.Observe(data, "192.168.1.30", now) {
		t.Fatal("first observe should report a change")
	}
	if s.Observe(data, "192.168.1.30", now.Add(time.Second)) {
		t.Fatal("identical re-observe should not report a change")
	}
	// Own announcements are ignored.
	own, _ := Marshal(Announcement{DeviceID: "self0001"})
	if s.Observe(own, "192.168.1.31", now) {
		t.Fatal("own announcement was not ignored")
	}
	peers := s.Peers(now.Add(10 * time.Second))
	if len(peers) != 1 || peers[0].DeviceID != "peer0002" || peers[0].FromAddr != "192.168.1.30" {
		t.Fatalf("peers wrong: %+v", peers)
	}
	if got := s.Peers(now.Add(Freshness + 2*time.Second)); len(got) != 0 {
		t.Fatalf("stale peer not expired: %+v", got)
	}
}

func TestBroadcastAddrsAlwaysHasLimited(t *testing.T) {
	found := false
	for _, a := range BroadcastAddrs() {
		if a == "255.255.255.255" {
			found = true
		}
	}
	if !found {
		t.Fatal("limited broadcast address missing")
	}
}
