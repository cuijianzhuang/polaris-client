// Package mesh turns control-plane snapshots into WireGuard device
// configuration. C1 scope: relay mode only — the client configures a
// single hub peer and all mesh traffic flows through it. Direct peers
// (C2) will be added to the same rendering path.
package mesh

import (
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/cuijianzhuang/polaris-client/internal/identity"
	"github.com/cuijianzhuang/polaris-client/internal/panel"
)

// TunnelConfig is the rendered desired state for one inbound's
// interface: the UAPI configuration string for wireguard-go plus the
// interface parameters the OS layer must apply.
type TunnelConfig struct {
	InboundID string
	Name      string // interface name, e.g. pcwg0
	Address   string // own tunnel address, CIDR form (host /32)
	MTU       int
	DNS       []string
	UAPI      string
	ConfText  string // .conf rendering, for status/debugging
}

// ListenPortFor derives a stable local listen port per inbound so
// endpoint candidates can carry a real port from the start.
func ListenPortFor(index int) int { return 51820 + index }

// ifaceName keeps interface names short and stable per inbound.
func ifaceName(index int) string { return fmt.Sprintf("pcwg%d", index) }

// DirectPeer is one peer the direct state machine currently routes
// away from the hub (batch C2). Address is the peer's tunnel IP;
// Subnets is non-empty only in the Direct phase (probing peers own
// just the /32 — WireGuard's longest-prefix match lets it win over
// the hub's pool route, so the hub config needs no surgery for the
// /32 itself; promoted subnets, being same-length prefixes, ARE
// removed from the hub peer).
type DirectPeer struct {
	DeviceID  string
	PublicKey string
	PSK       string
	Endpoint  string
	Address   string
	Subnets   []string
}

// Render builds the relay-mode tunnel config from a peers snapshot.
// ownPSK is this device's hub preshared key (kept locally, never in
// the snapshot).
func Render(index int, snap *panel.PeersSnapshot, privateKey, ownPSK string) (*TunnelConfig, error) {
	return RenderDirect(index, snap, privateKey, ownPSK, nil)
}

// RenderDirect is Render plus C2 direct peers.
func RenderDirect(index int, snap *panel.PeersSnapshot, privateKey, ownPSK string, directs []DirectPeer) (*TunnelConfig, error) {
	privHex, err := identity.KeyToHex(privateKey)
	if err != nil {
		return nil, fmt.Errorf("private key: %w", err)
	}
	hubHex, err := identity.KeyToHex(snap.Hub.ServerPublicKey)
	if err != nil {
		return nil, fmt.Errorf("hub public key: %w", err)
	}
	pskHex, err := identity.KeyToHex(ownPSK)
	if err != nil {
		return nil, fmt.Errorf("preshared key: %w", err)
	}
	allowed := allowedIPs(snap)
	// Subnets promoted to a direct peer leave the hub peer's set
	// (same prefix length on two peers would be ambiguous).
	promoted := map[string]bool{}
	for _, dp := range directs {
		for _, s := range dp.Subnets {
			promoted[s] = true
		}
	}
	if len(promoted) > 0 {
		kept := allowed[:0]
		for _, cidr := range allowed {
			if !promoted[cidr] {
				kept = append(kept, cidr)
			}
		}
		allowed = kept
	}
	port := ListenPortFor(index)

	var u strings.Builder
	fmt.Fprintf(&u, "private_key=%s\n", privHex)
	fmt.Fprintf(&u, "listen_port=%d\n", port)
	u.WriteString("replace_peers=true\n")
	fmt.Fprintf(&u, "public_key=%s\n", hubHex)
	fmt.Fprintf(&u, "preshared_key=%s\n", pskHex)
	fmt.Fprintf(&u, "endpoint=%s\n", net.JoinHostPort(snap.Hub.Host, fmt.Sprint(snap.Hub.Port)))
	u.WriteString("persistent_keepalive_interval=25\n")
	for _, cidr := range allowed {
		fmt.Fprintf(&u, "allowed_ip=%s\n", cidr)
	}
	for _, dp := range directs {
		pubHex, err := identity.KeyToHex(dp.PublicKey)
		if err != nil {
			return nil, fmt.Errorf("direct peer %s public key: %w", dp.DeviceID, err)
		}
		pskHex, err := identity.KeyToHex(dp.PSK)
		if err != nil {
			return nil, fmt.Errorf("direct peer %s preshared key: %w", dp.DeviceID, err)
		}
		fmt.Fprintf(&u, "public_key=%s\n", pubHex)
		fmt.Fprintf(&u, "preshared_key=%s\n", pskHex)
		fmt.Fprintf(&u, "endpoint=%s\n", dp.Endpoint)
		u.WriteString("persistent_keepalive_interval=25\n")
		fmt.Fprintf(&u, "allowed_ip=%s/32\n", dp.Address)
		for _, s := range dp.Subnets {
			fmt.Fprintf(&u, "allowed_ip=%s\n", s)
		}
	}

	var c strings.Builder
	c.WriteString("[Interface]\n")
	fmt.Fprintf(&c, "PrivateKey = %s\n", privateKey)
	fmt.Fprintf(&c, "Address = %s/32\n", snap.Self.Address)
	fmt.Fprintf(&c, "ListenPort = %d\n", port)
	if snap.Hub.MTU > 0 {
		fmt.Fprintf(&c, "MTU = %d\n", snap.Hub.MTU)
	}
	if len(snap.Hub.DNS) > 0 {
		fmt.Fprintf(&c, "DNS = %s\n", strings.Join(snap.Hub.DNS, ", "))
	}
	c.WriteString("\n[Peer]\n")
	fmt.Fprintf(&c, "PublicKey = %s\n", snap.Hub.ServerPublicKey)
	fmt.Fprintf(&c, "PresharedKey = %s\n", ownPSK)
	fmt.Fprintf(&c, "Endpoint = %s\n", net.JoinHostPort(snap.Hub.Host, fmt.Sprint(snap.Hub.Port)))
	fmt.Fprintf(&c, "AllowedIPs = %s\n", strings.Join(allowed, ", "))
	c.WriteString("PersistentKeepalive = 25\n")
	for _, dp := range directs {
		c.WriteString("\n[Peer]\n")
		fmt.Fprintf(&c, "# direct: %s\n", dp.DeviceID)
		fmt.Fprintf(&c, "PublicKey = %s\n", dp.PublicKey)
		fmt.Fprintf(&c, "PresharedKey = %s\n", dp.PSK)
		fmt.Fprintf(&c, "Endpoint = %s\n", dp.Endpoint)
		ips := []string{dp.Address + "/32"}
		ips = append(ips, dp.Subnets...)
		fmt.Fprintf(&c, "AllowedIPs = %s\n", strings.Join(ips, ", "))
		c.WriteString("PersistentKeepalive = 25\n")
	}

	return &TunnelConfig{
		InboundID: snap.InboundID,
		Name:      ifaceName(index),
		Address:   snap.Self.Address + "/32",
		MTU:       snap.Hub.MTU,
		DNS:       snap.Hub.DNS,
		UAPI:      u.String(),
		ConfText:  c.String(),
	}, nil
}

// allowedIPs computes the hub peer's AllowedIPs in relay mode, with
// the same shape as the panel's official .conf: mesh mode routes the
// pool, the inbound's pushed routes and every device's announced
// subnets through the hub; full-tunnel routes everything.
func allowedIPs(snap *panel.PeersSnapshot) []string {
	if snap.Hub.FullTunnel {
		return []string{"0.0.0.0/0"}
	}
	set := map[string]bool{}
	var out []string
	add := func(cidr string) {
		cidr = strings.TrimSpace(cidr)
		if cidr == "" || set[cidr] {
			return
		}
		set[cidr] = true
		out = append(out, cidr)
	}
	add(snap.Hub.Pool)
	for _, r := range snap.Hub.Routes {
		add(r)
	}
	var subnets []string
	for _, p := range snap.Peers {
		subnets = append(subnets, p.Subnets...)
	}
	subnets = append(subnets, snap.Self.Subnets...)
	sort.Strings(subnets)
	for _, s := range subnets {
		add(s)
	}
	return out
}
