// Package landisc is the client's independent LAN discovery: every
// enrolled daemon periodically broadcasts a small signed
// announcement on the local network and listens for the same from
// other Polaris clients. Discovery works with no panel round-trip —
// the panel may be unreachable and same-LAN devices still find
// each other — and feeds the desktop app's device list (presence
// and a "LAN" marker). It is a presence layer only: connecting
// still runs through the panel's session path with its consent and
// entitlement gates, and the announcement carries no secrets (the
// device ID, name, account name and the WireGuard public key's
// fingerprint — the same identity data the panel already shows
// entitled users).
//
// Announcements are Ed25519-signed with a per-install key and
// receivers pin deviceID → signing key on first sight (TOFU):
// after that, unsigned announcements for the device and ones
// signed by a different key are dropped, so a LAN neighbor cannot
// impersonate a known device's presence. A pin unseen for 24 h
// yields to a new key (reinstall). First-contact spoofing remains
// possible in principle; every real connection still has to pass
// the panel gates and cryptographic handshakes.
package landisc

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Port is the UDP port announcements are broadcast on.
const Port = 47921

// Freshness is how long a heard announcement keeps a peer "present".
const Freshness = 45 * time.Second

// Interval is the announcement cadence.
const Interval = 10 * time.Second

// Announcement is the broadcast payload. TS is informational (the
// receiver trusts its own clock for freshness).
type Announcement struct {
	V           int      `json:"v"`
	DeviceID    string   `json:"deviceId"`
	DeviceName  string   `json:"deviceName"`
	Username    string   `json:"username"`
	UserID      string   `json:"userId"`
	Fingerprint string   `json:"fingerprint"`
	PublicKey   string   `json:"publicKey"`
	Addrs       []string `json:"addrs,omitempty"`
	TS          int64    `json:"ts"`
	// SignPub/Sig: Ed25519 signing identity (base64). Absent on
	// pre-signing clients; receivers accept those only until the
	// device is pinned to a key.
	SignPub string `json:"signPub,omitempty"`
	Sig     string `json:"sig,omitempty"`
}

// Pin is a remembered deviceID → signing-key binding.
type Pin struct {
	SignPub  string `json:"signPub"`
	LastSeen int64  `json:"lastSeen"` // unix seconds
}

// pinYieldAfter is how long a pin must be unseen before a
// different key for the same device is accepted (reinstall).
const pinYieldAfter = 24 * time.Hour

func (a *Announcement) signedBytes() []byte {
	return []byte(strings.Join([]string{
		"polaris-lan-v1", a.DeviceID, a.DeviceName, a.Username,
		a.UserID, a.Fingerprint, a.PublicKey,
		strings.Join(a.Addrs, ","), strconv.FormatInt(a.TS, 10),
	}, "\n"))
}

// verify checks the announcement signature; unsigned reports
// (false, false), signed-and-valid (true, true),
// signed-but-invalid (true, false).
func (a *Announcement) verify() (signed, ok bool) {
	if a.SignPub == "" && a.Sig == "" {
		return false, false
	}
	pub, err1 := base64.StdEncoding.DecodeString(a.SignPub)
	sig, err2 := base64.StdEncoding.DecodeString(a.Sig)
	if err1 != nil || err2 != nil || len(pub) != ed25519.PublicKeySize {
		return true, false
	}
	return true, ed25519.Verify(ed25519.PublicKey(pub), a.signedBytes(), sig)
}

// Peer is one discovered device as the receiver sees it.
type Peer struct {
	Announcement
	FromAddr string    // source IP of the latest packet
	LastSeen time.Time // receiver clock
}

func valid(a *Announcement) bool {
	if a.V != 1 || a.DeviceID == "" || len(a.DeviceID) > 64 {
		return false
	}
	if len(a.DeviceName) > 128 || len(a.Username) > 128 || len(a.UserID) > 64 {
		return false
	}
	if len(a.Fingerprint) > 128 || len(a.PublicKey) > 64 {
		return false
	}
	if len(a.SignPub) > 64 || len(a.Sig) > 128 || len(a.Addrs) > 16 {
		return false
	}
	return true
}

// Marshal renders an announcement for the wire.
func Marshal(a Announcement) ([]byte, error) {
	a.V = 1
	a.TS = time.Now().Unix()
	return json.Marshal(a)
}

// MarshalSigned renders and Ed25519-signs an announcement.
func MarshalSigned(a Announcement, priv ed25519.PrivateKey) ([]byte, error) {
	a.V = 1
	a.TS = time.Now().Unix()
	a.SignPub = base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))
	a.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, a.signedBytes()))
	return json.Marshal(a)
}

// Parse validates a received datagram.
func Parse(data []byte) (*Announcement, error) {
	var a Announcement
	if err := json.Unmarshal(data, &a); err != nil {
		return nil, err
	}
	if !valid(&a) {
		return nil, fmt.Errorf("invalid announcement")
	}
	return &a, nil
}

// Service tracks peers heard on the LAN.
type Service struct {
	selfID string
	signer ed25519.PrivateKey // nil = announce unsigned (tests)

	mu    sync.Mutex
	peers map[string]*Peer
	pins  map[string]Pin
}

// New starts an empty discovery table for the given own device ID
// (own announcements are ignored).
func New(selfID string) *Service {
	return &Service{selfID: selfID, peers: map[string]*Peer{}, pins: map[string]Pin{}}
}

// SetSigner makes Run sign announcements with priv.
func (s *Service) SetSigner(priv ed25519.PrivateKey) { s.signer = priv }

// SetPins seeds remembered deviceID → signing-key bindings.
func (s *Service) SetPins(pins map[string]Pin) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, p := range pins {
		s.pins[id] = p
	}
}

// Pins snapshots the current bindings for persistence.
func (s *Service) Pins() map[string]Pin {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]Pin, len(s.pins))
	for id, p := range s.pins {
		out[id] = p
	}
	return out
}

// Observe folds one received datagram into the table; it reports
// whether the table changed (new peer or new address/name data).
func (s *Service) Observe(data []byte, fromIP string, now time.Time) bool {
	a, err := Parse(data)
	if err != nil || a.DeviceID == s.selfID {
		return false
	}
	signed, sigOK := a.verify()
	if signed && !sigOK {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if pin, pinned := s.pins[a.DeviceID]; pinned {
		fresh := now.Unix()-pin.LastSeen < int64(pinYieldAfter/time.Second)
		if !signed && fresh {
			return false // downgrade spoof of a known-signed device
		}
		if signed && a.SignPub != pin.SignPub && fresh {
			return false // impersonation of a known device
		}
	}
	if signed {
		s.pins[a.DeviceID] = Pin{SignPub: a.SignPub, LastSeen: now.Unix()}
	}
	p, ok := s.peers[a.DeviceID]
	if !ok {
		s.peers[a.DeviceID] = &Peer{Announcement: *a, FromAddr: fromIP, LastSeen: now}
		return true
	}
	changed := p.FromAddr != fromIP || p.DeviceName != a.DeviceName ||
		p.Username != a.Username || p.Fingerprint != a.Fingerprint
	p.Announcement = *a
	p.FromAddr = fromIP
	p.LastSeen = now
	return changed
}

// Peers returns the currently fresh peers, oldest first.
func (s *Service) Peers(now time.Time) []Peer {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Peer, 0, len(s.peers))
	for id, p := range s.peers {
		if now.Sub(p.LastSeen) > Freshness {
			delete(s.peers, id)
			continue
		}
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeviceID < out[j].DeviceID })
	return out
}

// BroadcastAddrs returns the IPv4 broadcast targets: the limited
// broadcast address plus every up interface's directed broadcast.
func BroadcastAddrs() []string {
	set := map[string]bool{"255.255.255.255": true}
	ifs, err := net.Interfaces()
	if err == nil {
		for _, ifc := range ifs {
			if ifc.Flags&net.FlagBroadcast == 0 || ifc.Flags&net.FlagUp == 0 {
				continue
			}
			addrs, _ := ifc.Addrs()
			for _, a := range addrs {
				ipnet, ok := a.(*net.IPNet)
				if !ok || ipnet.IP.To4() == nil {
					continue
				}
				bc := make(net.IP, 4)
				for i := 0; i < 4; i++ {
					bc[i] = ipnet.IP.To4()[i] | ^ipnet.Mask[i]
				}
				set[bc.String()] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// LocalIPv4s lists this machine's non-loopback IPv4 addresses (the
// addresses a LAN peer could reach us at).
func LocalIPv4s() []string {
	var out []string
	ifs, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.To4() != nil {
				out = append(out, ipnet.IP.String())
			}
		}
	}
	sort.Strings(out)
	return out
}

// Run broadcasts self on the cadence and folds received
// announcements into the table until ctx ends. onChange fires after
// the table changes and on every announce tick (so the caller can
// persist a fresh snapshot and expire stale peers).
func (s *Service) Run(ctx context.Context, self Announcement, onChange func()) error {
	conn, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", Port))
	if err != nil {
		return err
	}
	defer conn.Close()
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()

	go func() {
		buf := make([]byte, 4096)
		for {
			n, addr, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			udp, ok := addr.(*net.UDPAddr)
			if !ok {
				continue
			}
			if s.Observe(buf[:n], udp.IP.String(), time.Now()) && onChange != nil {
				onChange()
			}
		}
	}()

	announce := func() {
		self.Addrs = LocalIPv4s()
		var data []byte
		var err error
		if s.signer != nil {
			data, err = MarshalSigned(self, s.signer)
		} else {
			data, err = Marshal(self)
		}
		if err != nil {
			return
		}
		for _, bc := range BroadcastAddrs() {
			_, _ = conn.WriteTo(data, &net.UDPAddr{IP: net.ParseIP(bc), Port: Port})
		}
		if onChange != nil {
			onChange()
		}
	}
	announce()
	t := time.NewTicker(Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			announce()
		}
	}
}
