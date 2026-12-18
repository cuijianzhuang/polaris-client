//go:build darwin

package mesh

import (
	"fmt"
	"os/exec"
	"strings"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
)

// macOS data plane: wireguard-go over utun (root daemon, design D2 —
// no Network Extension), address via ifconfig, routes via route(8).
// System DNS integration is deferred; runtime is not yet verified on
// a real machine.
type darwinApplier struct {
	dev  *device.Device
	name string
	cfg  *TunnelConfig
}

func newPlatformApplier(cfg *TunnelConfig) (Applier, error) {
	mtu := cfg.MTU
	if mtu <= 0 {
		mtu = 1280
	}
	// utun names are kernel-assigned; "utun" asks for the next free one.
	tunDev, err := tun.CreateTUN("utun", mtu)
	if err != nil {
		return nil, fmt.Errorf("create utun (needs root): %w", err)
	}
	logger := device.NewLogger(device.LogLevelSilent, "polaris-client: ")
	dev := device.NewDevice(tunDev, conn.NewDefaultBind(), logger)
	name, _ := tunDev.Name()
	return &darwinApplier{dev: dev, name: name}, nil
}

func (a *darwinApplier) Apply(cfg *TunnelConfig) error {
	if err := a.dev.IpcSet(cfg.UAPI); err != nil {
		return fmt.Errorf("apply wireguard config: %w", err)
	}
	if err := a.dev.Up(); err != nil {
		return fmt.Errorf("bring device up: %w", err)
	}
	if a.cfg == nil || a.cfg.Address != cfg.Address {
		ip := strings.TrimSuffix(cfg.Address, "/32")
		if out, err := exec.Command("ifconfig", a.name, "inet", ip, ip, "up").CombinedOutput(); err != nil {
			return fmt.Errorf("ifconfig address: %v: %s", err, strings.TrimSpace(string(out)))
		}
	}
	for _, cidr := range routeCIDRs(cfg) {
		_ = exec.Command("route", "-n", "add", "-net", cidr, "-interface", a.name).Run()
	}
	a.cfg = cfg
	return nil
}

func (a *darwinApplier) Close() error {
	a.dev.Close()
	return nil
}

func (a *darwinApplier) Stats() (map[string]int64, error) {
	dump, err := a.dev.IpcGet()
	if err != nil {
		return nil, err
	}
	return ParseHandshakeAges(dump), nil
}
