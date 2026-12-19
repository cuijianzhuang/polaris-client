package store

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/cuijianzhuang/polaris-client/internal/landisc"
)

// LoadOrCreateLANSignKey returns the per-install Ed25519 key that
// signs LAN discovery announcements, generating and persisting it
// (0600 seed) on first use.
func LoadOrCreateLANSignKey(dir string) (ed25519.PrivateKey, error) {
	p := filepath.Join(dir, "lan-sign-key")
	if raw, err := os.ReadFile(p); err == nil {
		if seed, err := base64.StdEncoding.DecodeString(string(raw)); err == nil && len(seed) == ed25519.SeedSize {
			return ed25519.NewKeyFromSeed(seed), nil
		}
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	enc := base64.StdEncoding.EncodeToString(priv.Seed())
	if err := os.WriteFile(p, []byte(enc), 0o600); err != nil {
		return nil, err
	}
	_ = os.Chmod(p, 0o600)
	return priv, nil
}

func lanPinsPath(dir string) string { return filepath.Join(dir, "lan-pins.json") }

// ReadLANPins returns remembered deviceID → signing-key bindings.
func ReadLANPins(dir string) map[string]landisc.Pin {
	out := map[string]landisc.Pin{}
	if raw, err := os.ReadFile(lanPinsPath(dir)); err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

// WriteLANPins persists the bindings (0644; public keys only).
func WriteLANPins(dir string, pins map[string]landisc.Pin) error {
	raw, err := json.Marshal(pins)
	if err != nil {
		return err
	}
	p := lanPinsPath(dir)
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		return err
	}
	_ = os.Chmod(p, 0o644)
	return nil
}
