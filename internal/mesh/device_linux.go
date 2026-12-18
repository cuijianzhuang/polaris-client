//go:build linux

package mesh

import (
	"fmt"
	"net"

	"github.com/vishvananda/netlink"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
)

type linuxApplier struct {
	dev  *device.Device
	link netlink.Link
	cfg  *TunnelConfig
}

func newPlatformApplier(cfg *TunnelConfig) (Applier, error) {
	mtu := cfg.MTU
	if mtu <= 0 {
		mtu = 1280
	}
	tunDev, err := tun.CreateTUN(cfg.Name, mtu)
	if err != nil {
		return nil, fmt.Errorf("create TUN %s (needs root / CAP_NET_ADMIN and /dev/net/tun): %w", cfg.Name, err)
	}
	logger := device.NewLogger(device.LogLevelSilent, "polaris-client: ")
	dev := device.NewDevice(tunDev, conn.NewDefaultBind(), logger)
	link, err := netlink.LinkByName(cfg.Name)
	if err != nil {
		dev.Close()
		return nil, fmt.Errorf("find link %s: %w", cfg.Name, err)
	}
	return &linuxApplier{dev: dev, link: link}, nil
}

func (a *linuxApplier) Apply(cfg *TunnelConfig) error {
	if err := a.dev.IpcSet(cfg.UAPI); err != nil {
		return fmt.Errorf("apply wireguard config: %w", err)
	}
	if err := a.dev.Up(); err != nil {
		return fmt.Errorf("bring device up: %w", err)
	}
	if a.cfg == nil || a.cfg.Address != cfg.Address {
		addr, err := netlink.ParseAddr(cfg.Address)
		if err != nil {
			return fmt.Errorf("parse address %s: %w", cfg.Address, err)
		}
		if err := netlink.AddrAdd(a.link, addr); err != nil {
			return fmt.Errorf("assign address %s: %w", cfg.Address, err)
		}
	}
	if err := netlink.LinkSetUp(a.link); err != nil {
		return fmt.Errorf("link up: %w", err)
	}
	// Routes: every AllowedIPs network goes via this interface. The
	// set is re-derived from the rendered config each time; stale
	// routes from a previous config are replaced by scope.
	for _, cidr := range routeCIDRs(cfg) {
		_, dst, err := net.ParseCIDR(cidr)
		if err != nil {
			continue
		}
		route := &netlink.Route{LinkIndex: a.link.Attrs().Index, Dst: dst}
		_ = netlink.RouteReplace(route)
	}
	a.cfg = cfg
	return nil
}

func (a *linuxApplier) Close() error {
	a.dev.Close()
	return nil
}

// routeCIDRs extracts the allowed_ip networks from the UAPI config.
func routeCIDRs(cfg *TunnelConfig) []string {
	var out []string
	for _, line := range splitLines(cfg.UAPI) {
		if len(line) > 11 && line[:11] == "allowed_ip=" {
			out = append(out, line[11:])
		}
	}
	return out
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return out
}
