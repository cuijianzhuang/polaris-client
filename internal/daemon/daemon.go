// Package daemon is the client's long-running core (foundation F0):
// it holds the control-plane sync for every joined inbound, renders
// relay-mode tunnels from peer snapshots and keeps endpoint reports
// flowing. Modules (proxy, remote desktop) plug into this foundation
// in later batches; C1 ships the mesh module only.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"sync"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/mesh"
	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/proxy"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// Daemon wires state, panel client and per-inbound runners together.
type Daemon struct {
	Dir    string
	State  *store.State
	Client *panel.Client
	log    *log.Logger
}

// New builds a daemon from a state directory.
func New(dir string, st *store.State, logger *log.Logger) *Daemon {
	if logger == nil {
		logger = log.Default()
	}
	return &Daemon{
		Dir:    dir,
		State:  st,
		Client: panel.New(store.EffectivePanelURL(st), st.DeviceToken),
		log:    logger,
	}
}

// Run blocks until ctx ends or the panel revokes the device.
func (d *Daemon) Run(ctx context.Context) error {
	if !d.State.Registered() {
		return fmt.Errorf("not registered: run `polaris-client register` first")
	}
	// The proxy module is independent of mesh entitlement: start it
	// even when this device has no inbounds. A registered device can
	// pull its subscription with the device token; a pasted URL is
	// the fallback.
	if d.State.SubURL != "" || d.State.Registered() {
		go d.runProxy(ctx)
	}
	inbounds, err := d.Client.Inbounds(ctx)
	if err != nil {
		return fmt.Errorf("list inbounds: %w", err)
	}
	if inbounds.Revoked {
		return panel.ErrRevoked
	}
	if len(inbounds.Inbounds) == 0 {
		d.log.Printf("no mesh inbounds available for this device yet; idling (sync will pick them up after re-register or entitlement change)")
		<-ctx.Done()
		return nil
	}
	var wg sync.WaitGroup
	errCh := make(chan error, len(inbounds.Inbounds))
	for i, in := range inbounds.Inbounds {
		wg.Add(1)
		go func(index int, in panel.Inbound) {
			defer wg.Done()
			if err := d.runInbound(ctx, index, in); err != nil {
				errCh <- err
			}
		}(i, in)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-ctx.Done():
		return nil
	case err := <-errCh:
		return err
	case <-done:
		return nil
	}
}

// runProxy supervises the PX0 proxy module for the daemon's
// lifetime: external sing-box + OS system proxy. Failures are logged
// and never take the mesh module down with them (plan §7 isolation).
func (d *Daemon) runProxy(ctx context.Context) {
	for ctx.Err() == nil {
		if store.Suspended(d.Dir) {
			if !sleepCtx(ctx, 3*time.Second) {
				return
			}
			continue
		}
		bin, err := proxy.FindSingBox(d.Dir, "")
		if err != nil {
			d.log.Printf("proxy module idle: %v", err)
			if !sleepCtx(ctx, 60*time.Second) {
				return
			}
			continue
		}
		if err := proxy.ApplySysProxy(true); err != nil {
			d.log.Printf("proxy: set system proxy: %v", err)
		} else {
			defer func() { _ = proxy.ApplySysProxy(false) }()
		}
		r := &proxy.Runner{Bin: bin, ConfigDir: d.Dir, Logf: d.log.Printf, Fetch: d.fetchSubscription}
		r.Supervise(ctx, d.State.SubURL)
		_ = proxy.ApplySysProxy(false)
		return
	}
}

// fetchSubscription is the proxy module's subscription source: the
// panel's device-token endpoint first, the pasted URL as fallback.
func (d *Daemon) fetchSubscription(ctx context.Context) ([]byte, error) {
	if d.State.Registered() {
		raw, err := d.Client.Subscription(ctx)
		if err == nil {
			return raw, nil
		}
		if errors.Is(err, panel.ErrRevoked) {
			return nil, err
		}
		d.log.Printf("proxy: device-token subscription failed (%v); falling back to the pasted URL", err)
	}
	if d.State.SubURL == "" {
		return nil, fmt.Errorf("no subscription source: register the device or set a subscription URL")
	}
	return proxy.FetchSubscription(ctx, d.State.SubURL)
}

type inboundRunner struct {
	d       *Daemon
	index   int
	inbound panel.Inbound
	applier mesh.Applier
	version int64
}

func (d *Daemon) runInbound(ctx context.Context, index int, in panel.Inbound) error {
	r := &inboundRunner{d: d, index: index, inbound: in}
	defer func() {
		if r.applier != nil {
			_ = r.applier.Close()
		}
	}()
	go r.reportEndpoints(ctx)
	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		snap, err := d.Client.Peers(ctx, in.InboundID, r.version, 25)
		if err != nil {
			if errors.Is(err, panel.ErrRevoked) {
				return panel.ErrRevoked
			}
			if ctx.Err() != nil {
				return nil
			}
			d.log.Printf("inbound %s: sync error: %v (retrying)", in.Tag, err)
			if !sleepCtx(ctx, 5*time.Second) {
				return nil
			}
			continue
		}
		if snap.Revoked {
			return panel.ErrRevoked
		}
		r.version = snap.Version
		if store.Suspended(d.Dir) {
			if r.applier != nil {
				_ = r.applier.Close()
				r.applier = nil
				d.log.Printf("inbound %s: disconnected by user", in.Tag)
			}
			if !sleepCtx(ctx, 2*time.Second) {
				return nil
			}
			continue
		}
		if !snap.Changed && r.applier != nil {
			continue
		}
		cfg, err := mesh.Render(index, snap, d.State.PrivateKey, d.State.PSK)
		if err != nil {
			d.log.Printf("inbound %s: render: %v", in.Tag, err)
			continue
		}
		if r.applier == nil {
			a, err := mesh.NewApplier(cfg)
			if err != nil {
				d.log.Printf("inbound %s: data plane unavailable: %v", in.Tag, err)
				if !sleepCtx(ctx, 30*time.Second) {
					return nil
				}
				continue
			}
			r.applier = a
		}
		if err := r.applier.Apply(cfg); err != nil {
			d.log.Printf("inbound %s: apply: %v", in.Tag, err)
			continue
		}
		d.log.Printf("inbound %s: tunnel %s up (self %s, %d peers via hub)", in.Tag, cfg.Name, snap.Self.Address, len(snap.Peers))
	}
}

// reportEndpoints publishes LAN candidates every 30 s. NAT type
// probing is C2; C1 honestly reports "unknown".
func (r *inboundRunner) reportEndpoints(ctx context.Context) {
	report := func() {
		cands := lanCandidates(mesh.ListenPortFor(r.index))
		if len(cands) == 0 {
			return
		}
		err := r.d.Client.ReportEndpoints(ctx, panel.EndpointsRequest{
			InboundID:  r.inbound.InboundID,
			NATType:    "unknown",
			Candidates: cands,
		})
		if err != nil && ctx.Err() == nil && !errors.Is(err, panel.ErrRevoked) {
			r.d.log.Printf("inbound %s: endpoint report: %v", r.inbound.Tag, err)
		}
	}
	report()
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			report()
		}
	}
}

func lanCandidates(port int) []panel.EndpointCandidate {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []panel.EndpointCandidate
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.To4() == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, panel.EndpointCandidate{Host: ip.String(), Port: port, Kind: "lan"})
			if len(out) >= 8 {
				return out
			}
		}
	}
	return out
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
