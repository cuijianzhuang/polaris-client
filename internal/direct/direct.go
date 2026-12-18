// Package direct implements the C2 direct-connection state machine
// (design wireguard-p2p-client §7). Core invariant: for any peer,
// its tunnel /32 is owned by exactly one path — the hub peer or
// the direct peer — never both, never neither. A direct peer first
// probes with just the /32; after the handshake stays fresh for a
// stable window it also takes over the peer's announced subnets.
// Stale handshakes demote back to relay, with capped backoff
// between probe rounds; a peer whose endpoint set changes resets
// to probing. NAT type is not probed by a reflector in this batch:
// outcomes are the signal (a peer that handshakes directly is
// reachable; the panel keeps receiving "unknown" plus endpoint
// reports, and inference stays honest).
package direct

import (
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/identity"
	"github.com/cuijianzhuang/polaris-client/internal/mesh"
	"github.com/cuijianzhuang/polaris-client/internal/panel"
)

type Phase int

const (
	PhaseRelay Phase = iota
	PhaseProbing
	PhaseDirect
)

const (
	freshWindow  = 60 * time.Second // handshake older than this is stale
	stableWindow = 15 * time.Second // fresh for this long promotes to Direct
	probeWindow  = 45 * time.Second // a probe round without handshake fails
	backoffBase  = 60 * time.Second
	backoffCap   = 300 * time.Second
	hardFailures = 3 // at/above this the peer is "direct-hard" (still retried at cap)
)

type peerState struct {
	phase       Phase
	endpointKey string
	candidate   int // index into the peer's candidate list (rotates on failure)
	freshSince  time.Time
	probeStart  time.Time
	nextProbe   time.Time
	failures    int
}

// Manager tracks every peer of one inbound.
type Manager struct {
	peers     map[string]*peerState // by deviceID
	localNets []*net.IPNet          // this device's own LANs, for same-LAN preference
}

func NewManager() *Manager { return &Manager{peers: map[string]*peerState{}} }

// SetLocalNetworks records this device's interface networks. A
// peer candidate whose LAN address falls inside one of them is
// on the same LAN and is probed first — same-subnet direct must
// not wait a failed public probe round.
func (m *Manager) SetLocalNetworks(nets []*net.IPNet) { m.localNets = nets }

func (m *Manager) sameLAN(c panel.EndpointCandidate) bool {
	if c.Kind == "public" {
		return false
	}
	ip := net.ParseIP(c.Host)
	if ip == nil {
		return false
	}
	for _, n := range m.localNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// LocalNetworks enumerates this machine's non-loopback IPv4
// interface networks.
func LocalNetworks() []*net.IPNet {
	var out []*net.IPNet
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
				out = append(out, n)
			}
		}
	}
	return out
}

func endpointKey(cands []panel.EndpointCandidate) string {
	parts := make([]string, 0, len(cands))
	for _, c := range cands {
		parts = append(parts, fmt.Sprintf("%s:%d/%s", c.Host, c.Port, c.Kind))
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

// pickCandidate orders candidates: same-LAN first (this device's
// own networks), then public, then other LAN addresses; the
// state's offset rotates across probe rounds so a failed class
// falls through to the next.
func (m *Manager) pickCandidate(cands []panel.EndpointCandidate, offset int) (panel.EndpointCandidate, bool) {
	if len(cands) == 0 {
		return panel.EndpointCandidate{}, false
	}
	var same, pub, other []panel.EndpointCandidate
	for _, c := range cands {
		switch {
		case m.sameLAN(c):
			same = append(same, c)
		case c.Kind == "public":
			pub = append(pub, c)
		default:
			other = append(other, c)
		}
	}
	ordered := append(append(same, pub...), other...)
	return ordered[offset%len(ordered)], true
}

func backoff(failures int) time.Duration {
	d := backoffBase
	for i := 1; i < failures; i++ {
		d *= 2
		if d >= backoffCap {
			return backoffCap
		}
	}
	return d
}

// Update advances every peer's state from the latest snapshot and
// handshake ages (hex public key → unix seconds of last handshake,
// 0/absent = never). It reports whether the routing decision
// changed, in which case the caller re-renders and re-applies.
func (m *Manager) Update(snap *panel.PeersSnapshot, ages map[string]int64, now time.Time) bool {
	changed := false
	seen := map[string]bool{}
	for _, p := range snap.Peers {
		seen[p.DeviceID] = true
		eligible := snap.AllowDirect && p.PSK != "" && len(p.Endpoints) > 0
		st, ok := m.peers[p.DeviceID]
		if !ok {
			st = &peerState{phase: PhaseRelay}
			m.peers[p.DeviceID] = st
		}
		key := endpointKey(p.Endpoints)
		if key != st.endpointKey {
			// Endpoint set changed (or first sight): reset to a
			// fresh probe cycle.
			if st.phase != PhaseRelay || st.endpointKey != "" {
				changed = true
			}
			st.endpointKey = key
			st.candidate = 0
			st.failures = 0
			st.freshSince = time.Time{}
			if eligible {
				st.phase = PhaseProbing
				st.probeStart = now
				changed = true
			} else {
				st.phase = PhaseRelay
			}
			continue
		}
		if !eligible {
			if st.phase != PhaseRelay {
				st.phase = PhaseRelay
				changed = true
			}
			continue
		}
		hexKey, err := identity.KeyToHex(p.PublicKey)
		if err != nil {
			continue
		}
		last := ages[hexKey]
		fresh := last > 0 && now.Sub(time.Unix(last, 0)) <= freshWindow
		switch st.phase {
		case PhaseRelay:
			if !now.Before(st.nextProbe) {
				st.phase = PhaseProbing
				st.probeStart = now
				st.freshSince = time.Time{}
				changed = true
			}
		case PhaseProbing:
			if fresh {
				if st.freshSince.IsZero() {
					st.freshSince = now
				} else if now.Sub(st.freshSince) >= stableWindow {
					st.phase = PhaseDirect
					st.failures = 0
					changed = true
				}
			} else if now.Sub(st.probeStart) >= probeWindow {
				st.phase = PhaseRelay
				st.failures++
				st.candidate++
				st.nextProbe = now.Add(backoff(st.failures))
				changed = true
			}
		case PhaseDirect:
			if !fresh {
				st.phase = PhaseRelay
				st.failures++
				st.nextProbe = now.Add(backoff(st.failures))
				st.freshSince = time.Time{}
				changed = true
			}
		}
	}
	for id := range m.peers {
		if !seen[id] {
			delete(m.peers, id)
			changed = true
		}
	}
	return changed
}

// Decision renders the manager's current view for one snapshot:
// the direct peers to configure and which addresses the hub peer
// must no longer claim.
func (m *Manager) Decision(snap *panel.PeersSnapshot) []mesh.DirectPeer {
	var out []mesh.DirectPeer
	for _, p := range snap.Peers {
		st, ok := m.peers[p.DeviceID]
		if !ok || st.phase == PhaseRelay {
			continue
		}
		cand, ok := m.pickCandidate(p.Endpoints, st.candidate)
		if !ok {
			continue
		}
		dp := mesh.DirectPeer{
			DeviceID:  p.DeviceID,
			PublicKey: p.PublicKey,
			PSK:       p.PSK,
			Endpoint:  net.JoinHostPort(cand.Host, fmt.Sprint(cand.Port)),
			Address:   p.Address,
		}
		if st.phase == PhaseDirect {
			dp.Subnets = p.Subnets
		}
		out = append(out, dp)
	}
	return out
}

// HardPeers lists devices currently considered hard to reach
// directly (for status output).
func (m *Manager) HardPeers() []string {
	var out []string
	for id, st := range m.peers {
		if st.failures >= hardFailures {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}
