// Package store persists the client's identity and registration state.
// Secrets (private key, PSK, device token) live in one JSON file with
// 0600 permissions inside a 0700 directory; nothing here logs secrets.
package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// State is everything the client must remember across runs.
type State struct {
	PanelURL    string `json:"panelUrl"`    // as entered by the user, may carry an admin-path prefix
	DeviceToken string `json:"deviceToken"` // bearer token for the control plane
	UserID      string `json:"userId"`
	Username    string `json:"username"`
	DeviceID    string `json:"deviceId"`
	DeviceName  string `json:"deviceName"`
	PrivateKey  string `json:"privateKey"` // base64, never leaves the device
	PublicKey   string `json:"publicKey"`  // base64
	PSK         string `json:"psk"`        // base64, this device's hub preshared key
	Fingerprint string `json:"fingerprint"`
	Platform    string `json:"platform"`
	SubURL      string `json:"subUrl,omitempty"` // proxy module: sing-box subscription URL
}

// Registered reports whether a device token is present.
func (s *State) Registered() bool { return s != nil && s.DeviceToken != "" }

// DefaultDir resolves the system state directory for the platform.
// An explicit override (flag / env) always wins; tests use it.
func DefaultDir(override string) (string, error) {
	if override != "" {
		return override, nil
	}
	if v := os.Getenv("POLARIS_CLIENT_HOME"); v != "" {
		return v, nil
	}
	switch runtime.GOOS {
	case "windows":
		if v := os.Getenv("ProgramData"); v != "" {
			return filepath.Join(v, "PolarisClient"), nil
		}
		if v := os.Getenv("LocalAppData"); v != "" {
			return filepath.Join(v, "PolarisClient"), nil
		}
		return "", fmt.Errorf("neither ProgramData nor LocalAppData is set")
	case "darwin":
		if os.Geteuid() == 0 {
			return "/Library/Application Support/PolarisClient", nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "Application Support", "PolarisClient"), nil
	default: // linux and friends
		if os.Geteuid() == 0 {
			return "/var/lib/polaris-client", nil
		}
		if v := os.Getenv("XDG_DATA_HOME"); v != "" {
			return filepath.Join(v, "polaris-client"), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".local", "share", "polaris-client"), nil
	}
}

func statePath(dir string) string { return filepath.Join(dir, "state.json") }

// RemoveState deletes the enrollment state file (logout).
func RemoveState(dir string) error { return os.Remove(statePath(dir)) }

// ResolvePanelURL picks the panel address for login/register.
// The default address IS the environment variable
// POLARIS_PANEL_URL: deployments set it once, and changing
// servers means changing the variable — nothing is hardcoded.
// Precedence: explicit --panel flag, then the environment
// variable (the default address), then the locally stored
// address (panel-url command; how a self-deployed user points
// the client at their own server persistently), then the
// release-baked value as a last resort.
func ResolvePanelURL(flagVal, storedVal, bakedVal string) string {
	if flagVal != "" {
		return flagVal
	}
	if v := os.Getenv("POLARIS_PANEL_URL"); v != "" {
		return strings.TrimRight(v, "/")
	}
	if storedVal != "" {
		return storedVal
	}
	return bakedVal
}

// EffectivePanelURL resolves which panel address to talk to: the
// POLARIS_PANEL_URL environment variable wins (temporary switch),
// otherwise the address stored at enrollment. The stored value is
// changed with the panel-url command when the server migrates —
// nothing is hardcoded.
func EffectivePanelURL(s *State) string {
	if v := os.Getenv("POLARIS_PANEL_URL"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return s.PanelURL
}

// Load reads the state file; a missing file yields an empty State.
func Load(dir string) (*State, error) {
	raw, err := os.ReadFile(statePath(dir))
	if os.IsNotExist(err) {
		return &State{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read state: %w", err)
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("parse state: %w", err)
	}
	return &st, nil
}

// Save writes the state atomically with owner-only permissions.
func Save(dir string, st *State) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create state dir: %w", err)
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := statePath(dir) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("write state: %w", err)
	}
	if err := os.Rename(tmp, statePath(dir)); err != nil {
		return fmt.Errorf("commit state: %w", err)
	}
	return nil
}

// SuspendedPath marks the user-requested disconnect state; the daemon
// tears tunnels down while it exists.
// Node preference: the user may pin mesh/remote traffic to one
// inbound (node) instead of running all of them. Stored as a
// marker file like the suspend flag, so a running daemon picks
// changes up without a restart. Empty = automatic (all inbounds).
func PreferredInboundPath(dir string) string { return filepath.Join(dir, "preferred-inbound") }

func PreferredInbound(dir string) string {
	raw, err := os.ReadFile(PreferredInboundPath(dir))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func SetPreferredInbound(dir, inboundID string) error {
	if inboundID == "" {
		err := os.Remove(PreferredInboundPath(dir))
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(PreferredInboundPath(dir), []byte(inboundID), 0o600)
}

// InboundSelected is the daemon-side gate: with no preference
// every inbound runs; with one, only it does.
func InboundSelected(inboundID, pref string) bool {
	return pref == "" || pref == inboundID
}

// MeshStatus is the daemon's per-inbound live report, written to
// mesh-status-<inboundID>.json for the CLI to display.
type MeshStatus struct {
	InboundID       string `json:"inboundId"`
	Tag             string `json:"tag"`
	Up              bool   `json:"up"`
	HubRTTMillis    int64  `json:"hubRTTMillis,omitempty"`
	LastHandshakeAt int64  `json:"lastHandshakeAt,omitempty"` // unix seconds, hub peer
	Peers           int    `json:"peers"`
	DirectPeers     int    `json:"directPeers"`
	UpdatedAt       int64  `json:"updatedAt"`
}

func MeshStatusPath(dir, inboundID string) string {
	return filepath.Join(dir, "mesh-status-"+inboundID+".json")
}

func WriteMeshStatus(dir string, st MeshStatus) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	p := MeshStatusPath(dir, st.InboundID)
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		return err
	}
	// The daemon often runs as root (LaunchDaemon / Windows
	// service) while the desktop app reads this file as the user:
	// 0600 root-owned files are unreadable to it, and WriteFile
	// alone does not relax the mode of an existing file.
	_ = os.Chmod(p, 0o644)
	return nil
}

func ReadMeshStatus(dir, inboundID string) (MeshStatus, bool) {
	raw, err := os.ReadFile(MeshStatusPath(dir, inboundID))
	if err != nil {
		return MeshStatus{}, false
	}
	var st MeshStatus
	if json.Unmarshal(raw, &st) != nil {
		return MeshStatus{}, false
	}
	return st, true
}

// ProxyStatus is the daemon's live report about the proxy module,
// written to proxy-status.json for the desktop app (which otherwise
// cannot tell a panel-delivered subscription from "not configured").
type ProxyStatus struct {
	Configured bool   `json:"configured"`
	Running    bool   `json:"running"`
	Mode       string `json:"mode"`
	Error      string `json:"error,omitempty"`
	UpdatedAt  int64  `json:"updatedAt"`
}

func proxyStatusPath(dir string) string { return filepath.Join(dir, "proxy-status.json") }

// WriteProxyStatus persists the report with app-readable
// permissions (see WriteMeshStatus for why 0644 + chmod).
func WriteProxyStatus(dir string, st ProxyStatus) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	p := proxyStatusPath(dir)
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		return err
	}
	_ = os.Chmod(p, 0o644)
	return nil
}

// LANPeer is one device the daemon's LAN discovery currently
// hears on the local network, persisted to lan-peers.json by the
// daemon so the desktop app (and the CLI) can show same-LAN
// devices without any panel round-trip.
type LANPeer struct {
	DeviceID    string `json:"deviceId"`
	DeviceName  string `json:"deviceName"`
	Username    string `json:"username"`
	UserID      string `json:"userId"`
	Fingerprint string `json:"fingerprint"`
	Addr        string `json:"addr"`     // source IP of the latest announcement
	LastSeen    int64  `json:"lastSeen"` // unix seconds, daemon clock
}

func lanPeersPath(dir string) string { return filepath.Join(dir, "lan-peers.json") }

// WriteLANPeers persists the current discovery table (0644: the
// daemon may run as root while the app reads as the user).
func WriteLANPeers(dir string, peers []LANPeer) error {
	if peers == nil {
		peers = []LANPeer{}
	}
	raw, err := json.Marshal(peers)
	if err != nil {
		return err
	}
	p := lanPeersPath(dir)
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		return err
	}
	_ = os.Chmod(p, 0o644)
	return nil
}

func ReadLANPeers(dir string) ([]LANPeer, bool) {
	raw, err := os.ReadFile(lanPeersPath(dir))
	if err != nil {
		return nil, false
	}
	var peers []LANPeer
	if json.Unmarshal(raw, &peers) != nil {
		return nil, false
	}
	return peers, true
}

func ReadProxyStatus(dir string) (ProxyStatus, bool) {
	raw, err := os.ReadFile(proxyStatusPath(dir))
	if err != nil {
		return ProxyStatus{}, false
	}
	var st ProxyStatus
	if json.Unmarshal(raw, &st) != nil {
		return ProxyStatus{}, false
	}
	return st, true
}

// Proxy mode marker: "system" (PX0, default) or "tun" (PX1).
// A marker file like the node preference, so the daemon picks
// changes up live.
func ProxyModePath(dir string) string { return filepath.Join(dir, "proxy-mode") }

func ProxyMode(dir string) string {
	raw, err := os.ReadFile(ProxyModePath(dir))
	if err != nil {
		return "system"
	}
	if strings.TrimSpace(string(raw)) == "tun" {
		return "tun"
	}
	return "system"
}

func SetProxyMode(dir, mode string) error {
	if mode != "tun" && mode != "system" {
		return fmt.Errorf("proxy mode must be system or tun")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(ProxyModePath(dir), []byte(mode), 0o600)
}

// ProxyAllowLAN reports whether the proxy's local mixed inbound
// may listen on 0.0.0.0 (other devices on the LAN can use this
// machine as their proxy). Default off; presence file like Suspended.
func ProxyAllowLAN(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "proxy-lan"))
	return err == nil
}

func SetProxyAllowLAN(dir string, on bool) error {
	p := filepath.Join(dir, "proxy-lan")
	if !on {
		err := os.Remove(p)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.WriteFile(p, []byte("1"), 0o644)
}

func SuspendedPath(dir string) string { return filepath.Join(dir, "suspended") }

// OpenVPN module files: the user-supplied .ovpn profile and the
// optional auth-user-pass credentials file. Presence of the
// profile is what enables the module.
func OVPNProfilePath(dir string) string { return filepath.Join(dir, "ovpn-profile.ovpn") }
func OVPNAuthPath(dir string) string    { return filepath.Join(dir, "ovpn-auth.txt") }

// Suspended reports whether the user asked to disconnect.
func Suspended(dir string) bool {
	_, err := os.Stat(SuspendedPath(dir))
	return err == nil
}

// SetSuspended toggles the disconnect marker.
func SetSuspended(dir string, on bool) error {
	if on {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		return os.WriteFile(SuspendedPath(dir), []byte("1"), 0o600)
	}
	err := os.Remove(SuspendedPath(dir))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
