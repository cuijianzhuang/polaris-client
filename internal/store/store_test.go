package store

import (
	"os"
	"testing"
)

func TestWriteMeshStatusReadableByOthers(t *testing.T) {
	dir := t.TempDir()
	st := MeshStatus{InboundID: "ib1", Up: true}
	if err := WriteMeshStatus(dir, st); err != nil {
		t.Fatal(err)
	}
	p := MeshStatusPath(dir, "ib1")
	// Simulate a pre-existing root-owned 0600 file (the upgrade
	// case): rewriting must relax the mode, not just create right.
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteMeshStatus(dir, st); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o644 {
		t.Fatalf("mesh status mode = %v, want 0644 (the app reads it as another user)", fi.Mode().Perm())
	}
}
