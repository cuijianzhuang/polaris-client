//go:build windows

package mesh

import (
	"fmt"
	"os/exec"
	"strings"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
)

// Windows data plane: wireguard-go over Wintun (wintun.dll must sit
// next to the executable until the installer ships it), address and
// routes applied through netsh. Runtime is not yet verified on a real
// machine — the home-PC smoke test is the acceptance step.
type windowsApplier struct {
	dev  *device.Device
	name string
	cfg  *TunnelConfig
}

func newPlatformApplier(cfg *TunnelConfig) (Applier, error) {
	mtu := cfg.MTU
	if mtu <= 0 {
		mtu = 1280
	}
	tunDev, err := tun.CreateTUN(cfg.Name, mtu)
	if err != nil {
		return nil, fmt.Errorf("create Wintun adapter %s (needs wintun.dll beside the exe and admin rights): %w", cfg.Name, err)
	}
	logger := device.NewLogger(device.LogLevelSilent, "polaris-client: ")
	dev := device.NewDevice(tunDev, conn.NewDefaultBind(), logger)
	name, _ := tunDev.Name()
	if name == "" {
		name = cfg.Name
	}
	return &windowsApplier{dev: dev, name: name}, nil
}

func (a *windowsApplier) Apply(cfg *TunnelConfig) error {
	if err := a.dev.IpcSet(cfg.UAPI); err != nil {
		return fmt.Errorf("apply wireguard config: %w", err)
	}
	if err := a.dev.Up(); err != nil {
		return fmt.Errorf("bring device up: %w", err)
	}
	if a.cfg == nil || a.cfg.Address != cfg.Address {
		ip := strings.TrimSuffix(cfg.Address, "/32")
		if out, err := exec.Command("netsh", "interface", "ip", "set", "address",
			"name="+a.name, "static", ip, "255.255.255.255").CombinedOutput(); err != nil {
			return fmt.Errorf("netsh set address: %v: %s", err, strings.TrimSpace(string(out)))
		}
	}
	for _, dns := range cfg.DNS {
		_ = exec.Command("netsh", "interface", "ip", "set", "dns",
			"name="+a.name, "static", dns).Run()
		break // primary only in this batch
	}
	for _, cidr := range routeCIDRs(cfg) {
		_ = exec.Command("netsh", "interface", "ip", "add", "route", cidr, a.name).Run()
	}
	a.cfg = cfg
	return nil
}

func (a *windowsApplier) Close() error {
	a.dev.Close()
	return nil
}

func (a *windowsApplier) Stats() (map[string]int64, error) {
	dump, err := a.dev.IpcGet()
	if err != nil {
		return nil, err
	}
	return ParseHandshakeAges(dump), nil
}
