package store

import (
	"os"
	"testing"
)

func TestOVPNMultiProfile(t *testing.T) {
	dir := t.TempDir()
	if _, ok := ActiveOVPNProfilePath(dir); ok {
		t.Fatal("no profiles, but an active path resolved")
	}
	if err := SaveOVPNProfile(dir, "tokyo", []byte("client\nremote a 1\n")); err != nil {
		t.Fatal(err)
	}
	if err := SaveOVPNProfile(dir, "hk", []byte("client\nremote b 1\n")); err != nil {
		t.Fatal(err)
	}
	if err := SaveOVPNProfile(dir, "../evil", []byte("x")); err == nil {
		t.Fatal("path-traversal name accepted")
	}
	if got := ListOVPNProfiles(dir); len(got) != 2 || got[0] != "hk" || got[1] != "tokyo" {
		t.Fatalf("list wrong: %v", got)
	}
	// No explicit selection: first profile wins.
	if sel := SelectedOVPNProfile(dir); sel != "hk" {
		t.Fatalf("default selection = %q, want hk", sel)
	}
	if err := SetSelectedOVPNProfile(dir, "tokyo"); err != nil {
		t.Fatal(err)
	}
	if p, ok := ActiveOVPNProfilePath(dir); !ok || p != OVPNProfileFile(dir, "tokyo") {
		t.Fatalf("active path = %q %v", p, ok)
	}
	if err := SetSelectedOVPNProfile(dir, "nope"); err == nil {
		t.Fatal("selecting a missing profile was accepted")
	}
	// Deleting the selected profile falls back to the remaining one.
	if err := DeleteOVPNProfile(dir, "tokyo"); err != nil {
		t.Fatal(err)
	}
	if sel := SelectedOVPNProfile(dir); sel != "hk" {
		t.Fatalf("after delete selection = %q, want hk", sel)
	}
}

func TestOVPNLegacyMigration(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(OVPNProfilePath(dir), []byte("client\nremote old 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Before migration the legacy file is the active profile.
	if p, ok := ActiveOVPNProfilePath(dir); !ok || p != OVPNProfilePath(dir) {
		t.Fatalf("legacy active = %q %v", p, ok)
	}
	MigrateLegacyOVPNProfile(dir)
	if _, err := os.Stat(OVPNProfilePath(dir)); !os.IsNotExist(err) {
		t.Fatal("legacy file still present after migration")
	}
	if got := ListOVPNProfiles(dir); len(got) != 1 || got[0] != "default" {
		t.Fatalf("migrated list wrong: %v", got)
	}
	if sel := SelectedOVPNProfile(dir); sel != "default" {
		t.Fatalf("migrated selection = %q", sel)
	}
	// Idempotent once named profiles exist.
	if err := SaveOVPNProfile(dir, "extra", []byte("client\n")); err != nil {
		t.Fatal(err)
	}
	MigrateLegacyOVPNProfile(dir)
	if got := ListOVPNProfiles(dir); len(got) != 2 {
		t.Fatalf("second migration changed the set: %v", got)
	}
}
