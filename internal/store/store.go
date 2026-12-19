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
	"sort"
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
	// ClashAPI is the running config's Clash API endpoint
	// (host:port), for the app's node picker.
	ClashAPI string `json:"clashApi,omitempty"`
}

// ProxyRule is one local split-routing rule (proxy-rules.json),
// edited in the app and merged into the sing-box config by the
// daemon on every proxy cycle.
type ProxyRule struct {
	Type   string `json:"type"` // domain | domain-suffix | domain-keyword | ip-cidr
	Value  string `json:"value"`
	Action string `json:"action"` // proxy | direct | block
}

func ProxyRulesPath(dir string) string { return filepath.Join(dir, "proxy-rules.json") }

func ReadProxyRules(dir string) []ProxyRule {
	raw, err := os.ReadFile(ProxyRulesPath(dir))
	if err != nil {
		return nil
	}
	var rules []ProxyRule
	if json.Unmarshal(raw, &rules) != nil {
		return nil
	}
	return rules
}

// WriteProxyRules persists the rule set (0644: written by the app
// as the user, read by the daemon possibly running as root).
func WriteProxyRules(dir string, rules []ProxyRule) error {
	if rules == nil {
		rules = []ProxyRule{}
	}
	raw, err := json.Marshal(rules)
	if err != nil {
		return err
	}
	p := ProxyRulesPath(dir)
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		return err
	}
	_ = os.Chmod(p, 0o644)
	return nil
}

// ProxyRulesStamp fingerprints the rules file for change
// detection (mtime+size; "" when absent).
func ProxyRulesStamp(dir string) string {
	fi, err := os.Stat(ProxyRulesPath(dir))
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d:%d", fi.ModTime().UnixNano(), fi.Size())
}

// RDSettingsStatus is the daemon's report of the last attempt to
// sync the RD host settings (allowHost/consentMode) to the panel,
// written to rd-settings-status.json. A rejected sync (e.g. the
// panel's 400 "无人值守模式需要先设置访问密码") previously existed
// only in the daemon log while the app showed the setting as if
// it had taken effect.
type RDSettingsStatus struct {
	Error     string `json:"error,omitempty"`
	UpdatedAt int64  `json:"updatedAt"`
}

func rdSettingsStatusPath(dir string) string {
	return filepath.Join(dir, "rd-settings-status.json")
}

func WriteRDSettingsStatus(dir string, st RDSettingsStatus) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	p := rdSettingsStatusPath(dir)
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		return err
	}
	_ = os.Chmod(p, 0o644)
	return nil
}

func ReadRDSettingsStatus(dir string) (RDSettingsStatus, bool) {
	raw, err := os.ReadFile(rdSettingsStatusPath(dir))
	if err != nil {
		return RDSettingsStatus{}, false
	}
	var st RDSettingsStatus
	if json.Unmarshal(raw, &st) != nil {
		return RDSettingsStatus{}, false
	}
	return st, true
}

// RDPermissions is the daemon's probe of the macOS TCC grants
// capture/injection need (rd-permissions.json). Subject is the
// daemon executable path — the object the user must authorize in
// System Settings, which is not the desktop app.
type RDPermissions struct {
	Supported       bool   `json:"supported"`
	ScreenRecording bool   `json:"screenRecording"`
	Accessibility   bool   `json:"accessibility"`
	Subject         string `json:"subject,omitempty"`
	UpdatedAt       int64  `json:"updatedAt"`
}

func rdPermissionsPath(dir string) string { return filepath.Join(dir, "rd-permissions.json") }

func WriteRDPermissions(dir string, st RDPermissions) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	p := rdPermissionsPath(dir)
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		return err
	}
	_ = os.Chmod(p, 0o644)
	return nil
}

func ReadRDPermissions(dir string) (RDPermissions, bool) {
	raw, err := os.ReadFile(rdPermissionsPath(dir))
	if err != nil {
		return RDPermissions{}, false
	}
	var st RDPermissions
	if json.Unmarshal(raw, &st) != nil {
		return RDPermissions{}, false
	}
	return st, true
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

// --- OpenVPN multi-profile store ---------------------------------
//
// Historically the client held exactly one profile
// (ovpn-profile.ovpn) chosen by overwriting the file — with
// several OpenVPN inbounds there was no way to switch. Profiles
// now live by name under ovpn-profiles/<name>.ovpn with an
// ovpn-selected marker; the legacy single file migrates to the
// name "default" on first use. The auth file stays shared: the
// VPN username/password are per-account, not per-inbound.

func OVPNProfilesDir(dir string) string { return filepath.Join(dir, "ovpn-profiles") }

func ovpnSelectedPath(dir string) string { return filepath.Join(dir, "ovpn-selected") }

// ValidOVPNProfileName keeps profile names to safe file names.
func ValidOVPNProfileName(name string) bool {
	if name == "" || len(name) > 64 || strings.HasPrefix(name, ".") || strings.Contains(name, "..") {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

func OVPNProfileFile(dir, name string) string {
	return filepath.Join(OVPNProfilesDir(dir), name+".ovpn")
}

// MigrateLegacyOVPNProfile moves the single legacy profile into
// the profiles directory as "default". No-op once any named
// profile exists.
func MigrateLegacyOVPNProfile(dir string) {
	if names := ListOVPNProfiles(dir); len(names) > 0 {
		return
	}
	legacy := OVPNProfilePath(dir)
	if _, err := os.Stat(legacy); err != nil {
		return
	}
	if err := os.MkdirAll(OVPNProfilesDir(dir), 0o755); err != nil {
		return
	}
	_ = os.Rename(legacy, OVPNProfileFile(dir, "default"))
}

// ListOVPNProfiles returns the stored profile names, sorted.
func ListOVPNProfiles(dir string) []string {
	entries, err := os.ReadDir(OVPNProfilesDir(dir))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".ovpn") {
			continue
		}
		out = append(out, strings.TrimSuffix(e.Name(), ".ovpn"))
	}
	sort.Strings(out)
	return out
}

// SaveOVPNProfile stores (or replaces) one named profile, 0600.
func SaveOVPNProfile(dir, name string, raw []byte) error {
	if !ValidOVPNProfileName(name) {
		return fmt.Errorf("invalid profile name %q", name)
	}
	if err := os.MkdirAll(OVPNProfilesDir(dir), 0o755); err != nil {
		return err
	}
	return os.WriteFile(OVPNProfileFile(dir, name), raw, 0o600)
}

// DeleteOVPNProfile removes one profile; deleting the selected one
// clears the selection (the resolver then falls back to the first
// remaining profile).
func DeleteOVPNProfile(dir, name string) error {
	if !ValidOVPNProfileName(name) {
		return fmt.Errorf("invalid profile name %q", name)
	}
	if err := os.Remove(OVPNProfileFile(dir, name)); err != nil {
		return err
	}
	if raw, err := os.ReadFile(ovpnSelectedPath(dir)); err == nil && strings.TrimSpace(string(raw)) == name {
		_ = os.Remove(ovpnSelectedPath(dir))
	}
	return nil
}

// ovpnOffMarker in the selection file means "OpenVPN explicitly
// off" — distinct from no selection, which falls back to the
// first stored profile.
const ovpnOffMarker = "-"

// OVPNDisabled reports the explicit-off selection.
func OVPNDisabled(dir string) bool {
	raw, err := os.ReadFile(ovpnSelectedPath(dir))
	return err == nil && strings.TrimSpace(string(raw)) == ovpnOffMarker
}

// SelectedOVPNProfile resolves the effective profile: the explicit
// selection when it still exists, else the first stored profile.
// The explicit-off marker resolves to none.
func SelectedOVPNProfile(dir string) string {
	if OVPNDisabled(dir) {
		return ""
	}
	names := ListOVPNProfiles(dir)
	if len(names) == 0 {
		return ""
	}
	if raw, err := os.ReadFile(ovpnSelectedPath(dir)); err == nil {
		sel := strings.TrimSpace(string(raw))
		for _, n := range names {
			if n == sel {
				return sel
			}
		}
	}
	return names[0]
}

// SetSelectedOVPNProfile pins the profile the daemon connects with;
// an empty name selects the explicit-off state.
func SetSelectedOVPNProfile(dir, name string) error {
	if name == "" {
		return os.WriteFile(ovpnSelectedPath(dir), []byte(ovpnOffMarker), 0o644)
	}
	for _, n := range ListOVPNProfiles(dir) {
		if n == name {
			return os.WriteFile(ovpnSelectedPath(dir), []byte(name), 0o644)
		}
	}
	return fmt.Errorf("no such OpenVPN profile %q", name)
}

// OVPNSources maps stored profile names to the panel inbound they
// were fetched from, so the mesh page can mark which inbound node
// is in use. Manually imported profiles have no entry.
func ReadOVPNSources(dir string) map[string]string {
	raw, err := os.ReadFile(filepath.Join(dir, "ovpn-sources.json"))
	if err != nil {
		return map[string]string{}
	}
	out := map[string]string{}
	_ = json.Unmarshal(raw, &out)
	return out
}

func WriteOVPNSources(dir string, m map[string]string) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "ovpn-sources.json"), raw, 0o644)
}

// ActiveOVPNProfilePath is the profile the daemon should run: the
// selected named profile, or the legacy single file when named
// profiles have not been migrated yet.
func ActiveOVPNProfilePath(dir string) (string, bool) {
	if OVPNDisabled(dir) {
		return "", false
	}
	if sel := SelectedOVPNProfile(dir); sel != "" {
		return OVPNProfileFile(dir, sel), true
	}
	if _, err := os.Stat(OVPNProfilePath(dir)); err == nil {
		return OVPNProfilePath(dir), true
	}
	return "", false
}
func OVPNAuthPath(dir string) string { return filepath.Join(dir, "ovpn-auth.txt") }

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
