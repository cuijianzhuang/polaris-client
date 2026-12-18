package appui

import (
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
