// Package appui is the client's native desktop UI (Fyne):
// a main window with module tabs plus a system tray. This file
// holds the tag-free state aggregation shared by the window and
// its tests; the widgets live in appui.go behind the gui build
// tag so the headless CLI builds stay CGO-free.
package appui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// Snapshot is everything the dashboard renders, gathered from
// the same state files the daemon and console read. The JSON
// tags are the frontend contract (camelCase, matching the mock
// the UI was designed against): without them encoding/json emits
// PascalCase keys and every field reads as undefined in the app —
// the account card showed 未登录 and the settings page showed a
// dash for the panel address even on a healthy, enrolled client.
type Snapshot struct {
	Enrolled   bool               `json:"enrolled"`
	Username   string             `json:"username"`
	DeviceName string             `json:"deviceName"`
	PanelURL   string             `json:"panelURL"`
	Suspended  bool               `json:"suspended"`
	ProxyMode  string             `json:"proxyMode"`
	ProxySet   bool               `json:"proxySet"`
	OVPN       bool               `json:"ovpn"`
	Preferred  string             `json:"preferred"`
	Mesh       []store.MeshStatus `json:"mesh"`

	// EnrollStatus is filled in by Service (last login attempt).
	EnrollStatus string `json:"enrollStatus,omitempty"`
}

func LoadSnapshot(dir string) Snapshot {
	v := Snapshot{ProxyMode: store.ProxyMode(dir)}
	if st, err := store.Load(dir); err == nil && st != nil {
		v.Enrolled = st.DeviceToken != ""
		v.Username = st.Username
		v.DeviceName = st.DeviceName
		v.PanelURL = store.EffectivePanelURL(st)
		v.ProxySet = st.SubURL != ""
	}
	v.Suspended = store.Suspended(dir)
	v.Preferred = store.PreferredInbound(dir)
	if _, err := os.Stat(store.OVPNProfilePath(dir)); err == nil {
		v.OVPN = true
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "mesh-status-*.json"))
	for _, f := range matches {
		id := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "mesh-status-"), ".json")
		if ms, ok := store.ReadMeshStatus(dir, id); ok {
			v.Mesh = append(v.Mesh, ms)
		}
	}
	sort.Slice(v.Mesh, func(i, j int) bool { return v.Mesh[i].Tag < v.Mesh[j].Tag })
	if v.Mesh == nil {
		v.Mesh = []store.MeshStatus{}
	}
	return v
}

// PendingSessions lists session IDs with an unanswered consent
// request (files written by the daemon's RD host loop).
func PendingSessions(dir string) []string {
	matches, _ := filepath.Glob(filepath.Join(dir, "rd-pending-*.json"))
	var out []string
	for _, f := range matches {
		id := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "rd-pending-"), ".json")
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
