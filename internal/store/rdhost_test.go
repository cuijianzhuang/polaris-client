package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRDHostSessionsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if got := ReadRDHostSessions(dir); got != nil {
		t.Fatalf("missing file = %v, want nil", got)
	}
	in := []RDHostSession{{SessionID: "s1", ControllerDeviceID: "d1", Since: 123}}
	if err := WriteRDHostSessions(dir, in); err != nil {
		t.Fatal(err)
	}
	got := ReadRDHostSessions(dir)
	if len(got) != 1 || got[0] != in[0] {
		t.Fatalf("round trip = %+v", got)
	}
	// Stale file (daemon died) reads as none.
	old := time.Now().Add(-3 * time.Minute)
	if err := os.Chtimes(rdHostSessionsPath(dir), old, old); err != nil {
		t.Fatal(err)
	}
	if got := ReadRDHostSessions(dir); got != nil {
		t.Fatalf("stale file = %v, want nil", got)
	}
}

func TestRDHostDisconnectFiles(t *testing.T) {
	dir := t.TempDir()
	if err := RequestRDHostDisconnect(dir, "s1"); err != nil {
		t.Fatal(err)
	}
	if err := RequestRDHostDisconnect(dir, "../evil"); err == nil {
		t.Fatal("path traversal accepted")
	}
	ids := ListRDHostDisconnects(dir)
	if len(ids) != 1 || ids[0] != "s1" {
		t.Fatalf("list = %v", ids)
	}
	ClearRDHostDisconnect(dir, "s1")
	if ids := ListRDHostDisconnects(dir); len(ids) != 0 {
		t.Fatalf("after clear = %v", ids)
	}
	if _, err := os.Stat(filepath.Join(dir, "rd-host-disconnect-s1")); !os.IsNotExist(err) {
		t.Fatal("request file still present")
	}
}

func TestRDRecent(t *testing.T) {
	dir := t.TempDir()
	RecordRDRecent(dir, "d1")
	RecordRDRecent(dir, "")
	m := ReadRDRecent(dir)
	if m["d1"] == 0 || len(m) != 1 {
		t.Fatalf("recent = %v", m)
	}
}
