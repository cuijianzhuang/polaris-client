// Package appui is the client's native desktop UI (Fyne):
// a main window with module tabs plus a system tray. This file
// holds the tag-free state aggregation shared by the window and
// its tests; the widgets live in appui.go behind the gui build
// tag so the headless CLI builds stay CGO-free.
package appui

import (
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
	Enrolled      bool               `json:"enrolled"`
	Username      string             `json:"username"`
	DeviceName    string             `json:"deviceName"`
	DeviceID      string             `json:"deviceId"`
	PanelURL      string             `json:"panelURL"`
	Suspended     bool               `json:"suspended"`
	ProxyMode     string             `json:"proxyMode"`
	ProxySet      bool               `json:"proxySet"`
	ProxyRunning  bool               `json:"proxyRunning"`
	ProxyAllowLAN bool               `json:"proxyAllowLAN"`
	ProxyError    string             `json:"proxyError,omitempty"`
	OVPN          bool               `json:"ovpn"`
	Preferred     string             `json:"preferred"`
	Mesh          []store.MeshStatus `json:"mesh"`

	// Plan & entitlements from the cached /wg-client/me answer
	// (me.json). HasMe is false until the panel first answers —
	// the account page then shows just the identity rows.
	HasMe            bool   `json:"hasMe"`
	PlanName         string `json:"planName"`
	PlanStatus       string `json:"planStatus"`
	PlanExpiresAt    int64  `json:"planExpiresAt"` // unix seconds, 0 = none
	PlanUpload       int64  `json:"planUpload"`
	PlanDownload     int64  `json:"planDownload"`
	PlanTotal        int64  `json:"planTotal"` // 0 = unlimited
	AccountExpiresAt int64  `json:"accountExpiresAt"`
	RDEntitled       bool   `json:"rdEntitled"`
	// RDSyncError is the daemon's last failed RD-settings sync to
	// the panel (rd-settings-status.json), "" when the last sync
	// landed. The RD page shows it verbatim.
	RDSyncError string `json:"rdSyncError,omitempty"`
	// macOS TCC state probed by the daemon (the capture subject),
	// from rd-permissions.json. RDPermSubject is the binary path
	// to authorize — not this app.
	RDPermSupported   bool   `json:"rdPermSupported,omitempty"`
	RDScreenRecording bool   `json:"rdScreenRecording,omitempty"`
	RDAccessibility   bool   `json:"rdAccessibility,omitempty"`
	RDPermSubject     string `json:"rdPermSubject,omitempty"`

	// RDHostSessions are the live hosted (being-controlled)
	// sessions the daemon publishes; the RD page banners them
	// with a disconnect button.
	RDHostSessions []store.RDHostSession `json:"rdHostSessions"`

	// DaemonOnline/DaemonVersion come from the daemon status
	// socket; false means the snapshot fell back to status files
	// (daemon down or older than the socket).
	DaemonOnline  bool   `json:"daemonOnline"`
	DaemonVersion string `json:"daemonVersion,omitempty"`

	// EnrollStatus is filled in by Service (last login attempt).
	EnrollStatus string `json:"enrollStatus,omitempty"`
}

func LoadSnapshot(dir string) Snapshot {
	v := Snapshot{ProxyMode: store.ProxyMode(dir)}
	if st, err := store.Load(dir); err == nil && st != nil {
		v.Enrolled = st.DeviceToken != ""
		v.Username = st.Username
		v.DeviceName = st.DeviceName
		v.DeviceID = st.DeviceID
		v.PanelURL = store.EffectivePanelURL(st)
		// The subscription normally arrives via the panel with the
		// device token — a stored URL is only the fallback source.
		v.ProxySet = st.SubURL != "" || st.DeviceToken != ""
	}
	if rs, ok := store.ReadRDSettingsStatus(dir); ok {
		v.RDSyncError = rs.Error
	}
	v.RDHostSessions = store.ReadRDHostSessions(dir)
	if v.RDHostSessions == nil {
		v.RDHostSessions = []store.RDHostSession{}
	}
	if rp, ok := store.ReadRDPermissions(dir); ok {
		v.RDPermSupported = rp.Supported
		v.RDScreenRecording = rp.ScreenRecording
		v.RDAccessibility = rp.Accessibility
		v.RDPermSubject = rp.Subject
	}
	if ps, ok := store.ReadProxyStatus(dir); ok {
		// The daemon's own report is authoritative when present.
		v.ProxySet = ps.Configured || v.ProxySet
		v.ProxyRunning = ps.Running
		v.ProxyError = ps.Error
	}
	v.Suspended = store.Suspended(dir)
	v.ProxyAllowLAN = store.ProxyAllowLAN(dir)
	v.Preferred = store.PreferredInbound(dir)
	if me, ok := store.ReadMeInfo(dir); ok {
		v.HasMe = true
		v.PlanName = me.PlanName
		v.PlanStatus = me.PlanStatus
		v.PlanExpiresAt = me.PlanExpiresAt
		v.PlanUpload = me.PlanUploadBytes
		v.PlanDownload = me.PlanDownloadBytes
		v.PlanTotal = me.PlanTotalBytes
		v.AccountExpiresAt = me.AccountExpiresAt
		v.RDEntitled = me.RemoteDesktop
	}
	if _, ok := store.ActiveOVPNProfilePath(dir); ok {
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
	// Live daemon status over the socket wins over the files
	// above: no polling lag, no half-written reads. Fields the
	// daemon has not published yet keep their file values.
	if ds, ok := store.QueryDaemonStatus(dir); ok {
		v.DaemonOnline = true
		v.DaemonVersion = ds.Version
		if len(ds.Mesh) > 0 {
			v.Mesh = ds.Mesh
		}
		if ds.Proxy != nil {
			v.ProxySet = ds.Proxy.Configured || v.ProxySet
			v.ProxyRunning = ds.Proxy.Running
			v.ProxyError = ds.Proxy.Error
		}
		if ds.RDHostSessions != nil {
			v.RDHostSessions = ds.RDHostSessions
		}
		if ds.RDSettings != nil {
			v.RDSyncError = ds.RDSettings.Error
		}
		if ds.RDPermissions != nil && ds.RDPermissions.Supported {
			v.RDPermSupported = true
			v.RDScreenRecording = ds.RDPermissions.ScreenRecording
			v.RDAccessibility = ds.RDPermissions.Accessibility
			v.RDPermSubject = ds.RDPermissions.Subject
		}
		if ds.Me != nil {
			v.HasMe = true
			v.PlanName = ds.Me.PlanName
			v.PlanStatus = ds.Me.PlanStatus
			v.PlanExpiresAt = ds.Me.PlanExpiresAt
			v.PlanUpload = ds.Me.PlanUploadBytes
			v.PlanDownload = ds.Me.PlanDownloadBytes
			v.PlanTotal = ds.Me.PlanTotalBytes
			v.AccountExpiresAt = ds.Me.AccountExpiresAt
			v.RDEntitled = ds.Me.RemoteDesktop
		}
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
