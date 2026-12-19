package landisc

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"
)

func signed(t *testing.T, priv ed25519.PrivateKey, id, name string) []byte {
	t.Helper()
	data, err := MarshalSigned(Announcement{DeviceID: id, DeviceName: name, Username: "cui"}, priv)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSignedAnnouncementPinning(t *testing.T) {
	_, keyA, _ := ed25519.GenerateKey(rand.Reader)
	_, keyB, _ := ed25519.GenerateKey(rand.Reader)
	svc := New("self")
	now := time.Now()

	if !svc.Observe(signed(t, keyA, "d1", "mac"), "192.168.1.2", now) {
		t.Fatal("first signed announcement rejected")
	}
	// Impersonation with a different key while pin is fresh.
	if svc.Observe(signed(t, keyB, "d1", "evil"), "192.168.1.9", now.Add(time.Minute)) {
		t.Fatal("impersonating announcement accepted")
	}
	// Unsigned downgrade for a pinned device.
	raw, _ := Marshal(Announcement{DeviceID: "d1", DeviceName: "evil"})
	if svc.Observe(raw, "192.168.1.9", now.Add(time.Minute)) {
		t.Fatal("unsigned announcement for pinned device accepted")
	}
	// Tampered signature.
	bad := signed(t, keyA, "d2", "win")
	bad[len(bad)-10] ^= 1
	if svc.Observe(bad, "192.168.1.3", now) {
		t.Fatal("tampered announcement accepted")
	}
	// After 24 h unseen, a new key (reinstall) is accepted.
	// Observe reports "changed", so acceptance is checked via
	// the pin moving to the new key.
	later := now.Add(25 * time.Hour)
	svc.Observe(signed(t, keyB, "d1", "mac"), "192.168.1.2", later)
	pin := svc.Pins()["d1"]
	if pin.LastSeen != later.Unix() {
		t.Fatal("reinstall key after pin yield rejected")
	}
	// Unsigned legacy device still discovered.
	raw, _ = Marshal(Announcement{DeviceID: "d3", DeviceName: "old"})
	if !svc.Observe(raw, "192.168.1.4", now) {
		t.Fatal("legacy unsigned announcement rejected")
	}
}
