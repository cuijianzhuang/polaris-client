package appui

import (
	"strings"
	"testing"

	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

func writeState(t *testing.T, dir, token string) {
	t.Helper()
	if err := store.Save(dir, &store.State{PanelURL: "https://panel.example", DeviceToken: token}); err != nil {
		t.Fatal(err)
	}
}

func TestPanelCallRetriesAfterTokenRotation(t *testing.T) {
	dir := t.TempDir()
	writeState(t, dir, "old-token")
	s := NewService(dir, "test")
	calls := 0
	err := s.panelCall(func(cli *panel.Client) error {
		calls++
		if calls == 1 {
			// Re-login lands between load and request: the
			// on-disk token rotates, the in-flight one 401s.
			writeState(t, dir, "new-token")
			return panel.ErrUnauthorized
		}
		return nil
	})
	if err != nil {
		t.Fatalf("panelCall after rotation: %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (initial + retry)", calls)
	}
}

func TestPanelCallRejectedTokenGuidesRelogin(t *testing.T) {
	dir := t.TempDir()
	writeState(t, dir, "dead-token")
	s := NewService(dir, "test")
	err := s.panelCall(func(cli *panel.Client) error { return panel.ErrUnauthorized })
	if err == nil || !strings.Contains(err.Error(), "重新登录") {
		t.Fatalf("rejected token must guide re-login in Chinese, got: %v", err)
	}
	if strings.Contains(err.Error(), "device token rejected") {
		t.Fatalf("bare English panel error leaked to UI: %v", err)
	}
}
