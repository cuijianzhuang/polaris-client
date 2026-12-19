package daemon

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"

	"github.com/cuijianzhuang/polaris-client/internal/rd"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// Command channel (see store/command.go for the trust model).
// Handlers write the same state files the app used to write
// directly, then wake the affected loop so changes apply now
// instead of at the next poll tick.

func (d *Daemon) initCommandToken() {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return
	}
	d.cmdToken = hex.EncodeToString(raw)
	path := store.CommandTokenPath(d.Dir)
	if err := os.WriteFile(path, []byte(d.cmdToken+"\n"), 0o600); err != nil {
		d.log.Printf("command token write: %v (app falls back to files)", err)
		d.cmdToken = ""
		return
	}
	chownToDirOwner(path, d.Dir)
}

// wake nudges a loop's wake channel without blocking.
func wake(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (d *Daemon) handleCommand(cmd store.Command) store.CommandReply {
	if d.cmdToken == "" || subtle.ConstantTimeCompare([]byte(cmd.Token), []byte(d.cmdToken)) != 1 {
		return store.CommandReply{Error: "unauthorized"}
	}
	err := d.dispatchCommand(cmd)
	if err != nil {
		return store.CommandReply{Error: err.Error()}
	}
	return store.CommandReply{OK: true}
}

func (d *Daemon) dispatchCommand(cmd store.Command) error {
	switch cmd.Method {
	case "proxy.setMode":
		var p struct{ Mode string }
		if err := json.Unmarshal(cmd.Params, &p); err != nil {
			return err
		}
		if err := store.SetProxyMode(d.Dir, p.Mode); err != nil {
			return err
		}
		wake(d.proxyWake)
	case "proxy.setSuspended":
		var p struct{ On bool }
		if err := json.Unmarshal(cmd.Params, &p); err != nil {
			return err
		}
		if err := store.SetSuspended(d.Dir, p.On); err != nil {
			return err
		}
		wake(d.proxyWake)
	case "proxy.setAllowLAN":
		var p struct{ On bool }
		if err := json.Unmarshal(cmd.Params, &p); err != nil {
			return err
		}
		if err := store.SetProxyAllowLAN(d.Dir, p.On); err != nil {
			return err
		}
		wake(d.proxyWake)
	case "proxy.rulesChanged":
		wake(d.proxyWake)
	case "mesh.setPreferred":
		var p struct{ InboundID string }
		if err := json.Unmarshal(cmd.Params, &p); err != nil {
			return err
		}
		if err := store.SetPreferredInbound(d.Dir, p.InboundID); err != nil {
			return err
		}
		wake(d.meshWake)
	case "ovpn.select":
		var p struct{ Name string }
		if err := json.Unmarshal(cmd.Params, &p); err != nil {
			return err
		}
		if err := store.SetSelectedOVPNProfile(d.Dir, p.Name); err != nil {
			return err
		}
		wake(d.ovpnWake)
	case "rd.setConfig":
		var cfg rd.Config
		if err := json.Unmarshal(cmd.Params, &cfg); err != nil {
			return err
		}
		if err := rd.SaveConfig(d.Dir, cfg); err != nil {
			return err
		}
		wake(d.rdWake)
	case "rd.disconnectHost":
		var p struct{ SessionID string }
		if err := json.Unmarshal(cmd.Params, &p); err != nil {
			return err
		}
		if err := store.RequestRDHostDisconnect(d.Dir, p.SessionID); err != nil {
			return err
		}
		wake(d.rdWake)
	case "update.request":
		var req store.UpdateRequest
		if err := json.Unmarshal(cmd.Params, &req); err != nil {
			return err
		}
		if err := store.WriteUpdateRequest(d.Dir, req); err != nil {
			return err
		}
		wake(d.updateWake)
	default:
		return fmt.Errorf("unknown method %q", cmd.Method)
	}
	d.log.Printf("command %s applied", cmd.Method)
	return nil
}
