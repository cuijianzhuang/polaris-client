// Package rd is the remote-desktop module (R1): panel control
// plane (consent, audit) plus a WebRTC transport that runs over
// the already-established mesh/OpenVPN tunnels. The panel never
// sees media: after a session is accepted, the controller opens
// a handshake directly to the host's tunnel address, proven by
// an HMAC over the X25519 shared secret of the two devices'
// WireGuard identity keys — the same keys the mesh already
// trusts. ICE is restricted to host candidates on tunnel
// addresses (no STUN/TURN, per design).
//
// Capture/encode and input injection hang off two seams: a
// VideoSource (ffmpeg desktop capture with hardware H.264 when
// available, placeholder otherwise) and an Injector (SendInput
// on Windows, logging stub elsewhere). Neither can be exercised
// headless; both are verified on real devices.
package rd

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/curve25519"
)

// Config is the local host posture, managed by `rd config` and
// reported to the panel by the daemon.
type Config struct {
	AllowHost   bool   `json:"allowHost"`
	ConsentMode string `json:"consentMode"` // confirm | password | tempcode (panel vocabulary mirrors these grades)
	// Per-session permissions (RustDesk-style): nil = allowed,
	// so existing configs keep full control. Enforced host-side
	// in the transport dispatch, whatever the controller sends.
	AllowInput     *bool `json:"allowInput,omitempty"`
	AllowClipboard *bool `json:"allowClipboard,omitempty"`
	AllowFile      *bool `json:"allowFile,omitempty"`
}

func (c Config) InputAllowed() bool     { return c.AllowInput == nil || *c.AllowInput }
func (c Config) ClipboardAllowed() bool { return c.AllowClipboard == nil || *c.AllowClipboard }
func (c Config) FileAllowed() bool      { return c.AllowFile == nil || *c.AllowFile }

func ConfigPath(dir string) string { return filepath.Join(dir, "rd-config.json") }

func LoadConfig(dir string) (Config, bool) {
	raw, err := os.ReadFile(ConfigPath(dir))
	if err != nil {
		return Config{}, false
	}
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return Config{}, false
	}
	if c.ConsentMode == "" {
		c.ConsentMode = "confirm"
	}
	return c, true
}

func SaveConfig(dir string, c Config) error {
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(ConfigPath(dir), raw, 0o600)
}

// Consent decisions for pending sessions are files so the CLI
// and the daemon can coordinate without an RPC channel:
// the daemon writes rd-pending-<id>.json, the user answers with
// `rd respond`, which writes rd-decision-<id>.
func PendingPath(dir, sessionID string) string {
	return filepath.Join(dir, "rd-pending-"+sessionID+".json")
}
func DecisionPath(dir, sessionID string) string {
	return filepath.Join(dir, "rd-decision-"+sessionID)
}

func WriteDecision(dir, sessionID string, accept bool) error {
	v := "reject"
	if accept {
		v = "accept"
	}
	return os.WriteFile(DecisionPath(dir, sessionID), []byte(v), 0o600)
}

func ReadDecision(dir, sessionID string) (accept bool, decided bool) {
	raw, err := os.ReadFile(DecisionPath(dir, sessionID))
	if err != nil {
		return false, false
	}
	return strings.TrimSpace(string(raw)) == "accept", true
}

// --- Handshake authentication (X25519 ECDH + HMAC) --------------

// SharedSecret derives the ECDH secret between our identity
// private key and the peer's public key (both base64 WG keys).
func SharedSecret(ourPrivateB64, peerPublicB64 string) ([]byte, error) {
	priv, err := base64.StdEncoding.DecodeString(ourPrivateB64)
	if err != nil || len(priv) != 32 {
		return nil, fmt.Errorf("bad private key")
	}
	pub, err := base64.StdEncoding.DecodeString(peerPublicB64)
	if err != nil || len(pub) != 32 {
		return nil, fmt.Errorf("bad public key")
	}
	return curve25519.X25519(priv, pub)
}

// HandshakeTag authenticates a handshake payload:
// HMAC-SHA256(shared, sessionID | sdp | nonce).
func HandshakeTag(shared []byte, sessionID, sdp, nonce string) string {
	m := hmac.New(sha256.New, shared)
	m.Write([]byte(sessionID + "|" + sdp + "|" + nonce))
	return hex.EncodeToString(m.Sum(nil))
}

func VerifyTag(shared []byte, sessionID, sdp, nonce, tag string) bool {
	want := HandshakeTag(shared, sessionID, sdp, nonce)
	got, err := hex.DecodeString(tag)
	if err != nil {
		return false
	}
	return hmac.Equal([]byte(want), []byte(hex.EncodeToString(got)))
}

// InputEvent is one message on the "input" data channel.
type InputEvent struct {
	Type      string `json:"type"`           // mouse | key | clipboard | ping | quality | keyframe
	Tier      string `json:"tier,omitempty"` // quality: auto|smooth|balanced|clear
	X         int    `json:"x,omitempty"`
	Y         int    `json:"y,omitempty"`
	Button    string `json:"button,omitempty"`
	Down      bool   `json:"down,omitempty"`
	Key       string `json:"key,omitempty"`
	Text      string `json:"text,omitempty"`
	DisplayID string `json:"displayId,omitempty"`
}

// StatusEvent is a host→controller message on the same data
// channel: capture failures (ffmpeg missing, no Screen Recording
// grant, encoder death) otherwise leave the controller staring at
// a black viewer with the session looking healthy.
type StatusEvent struct {
	Type     string    `json:"type"` // always "status"
	Error    string    `json:"error,omitempty"`
	Clear    bool      `json:"clear,omitempty"` // clear a previous error notice
	Displays []Display `json:"displays,omitempty"`
}

// Injector applies input events on the host. NewInjector
// picks the platform implementation; LogInjector only logs.
type Injector interface {
	Apply(ev InputEvent)
}

type LogInjector struct {
	Logf func(format string, args ...any)
}

func (l LogInjector) Apply(ev InputEvent) {
	if l.Logf != nil {
		l.Logf("rd input: %+v", ev)
	}
}
