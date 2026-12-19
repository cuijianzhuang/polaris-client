package appui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// Mesh node picker: the mesh page lists every inbound-created
// node the account is entitled to — WireGuard and OpenVPN side by
// side — and the user freely picks which to use. WG selection is
// the pinned inbound; OpenVPN selection fetches the profile from
// the panel (no manual import) and pins it as the active profile.

// MeshWGNode is one entitled WireGuard inbound with live status.
type MeshWGNode struct {
	InboundID       string `json:"inboundId"`
	Tag             string `json:"tag"`
	Host            string `json:"host"`
	Port            int    `json:"port"`
	Pinned          bool   `json:"pinned"`
	Up              bool   `json:"up"`
	Peers           int    `json:"peers"`
	DirectPeers     int    `json:"directPeers"`
	HubRTTMillis    int64  `json:"hubRTTMillis"`
	LastHandshakeAt int64  `json:"lastHandshakeAt"`
}

// MeshOVPNNode is one entitled OpenVPN inbound.
type MeshOVPNNode struct {
	InboundID    string `json:"inboundId"`
	Tag          string `json:"tag"`
	NodeName     string `json:"nodeName"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Transport    string `json:"transport"`
	Certpass     bool   `json:"certpass"`
	TOTPRequired bool   `json:"totpRequired"`
	Selected     bool   `json:"selected"`
}

// MeshNodesResult is the mesh page payload; Error is set (soft)
// when the panel list could not be fetched, so the page can fall
// back to local status cards.
type MeshNodesResult struct {
	WG    []MeshWGNode   `json:"wg"`
	OVPN  []MeshOVPNNode `json:"ovpn"`
	Error string         `json:"error,omitempty"`
}

func (s *Service) MeshNodes() MeshNodesResult {
	out := MeshNodesResult{WG: []MeshWGNode{}, OVPN: []MeshOVPNNode{}}
	cli, err := s.client()
	if err != nil {
		out.Error = err.Error()
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	status := map[string]store.MeshStatus{}
	matches, _ := filepath.Glob(filepath.Join(s.Dir, "mesh-status-*.json"))
	for _, f := range matches {
		id := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "mesh-status-"), ".json")
		if ms, ok := store.ReadMeshStatus(s.Dir, id); ok {
			status[id] = ms
		}
	}
	pinned := store.PreferredInbound(s.Dir)
	if resp, err := cli.Inbounds(ctx); err == nil {
		for _, in := range resp.Inbounds {
			ms := status[in.InboundID]
			out.WG = append(out.WG, MeshWGNode{
				InboundID: in.InboundID, Tag: in.Tag,
				Host: in.Hub.Host, Port: in.Hub.Port,
				Pinned: pinned == in.InboundID,
				Up:     ms.Up, Peers: ms.Peers, DirectPeers: ms.DirectPeers,
				HubRTTMillis: ms.HubRTTMillis, LastHandshakeAt: ms.LastHandshakeAt,
			})
		}
	} else {
		out.Error = err.Error()
	}
	sources := store.ReadOVPNSources(s.Dir)
	selected := store.SelectedOVPNProfile(s.Dir)
	selectedInbound := ""
	if selected != "" {
		selectedInbound = sources[selected]
	}
	if ins, err := cli.OVPNInbounds(ctx); err == nil {
		for _, in := range ins {
			out.OVPN = append(out.OVPN, MeshOVPNNode{
				InboundID: in.InboundID, Tag: in.Tag, NodeName: in.NodeName,
				Host: in.Host, Port: in.Port, Transport: in.Transport,
				Certpass: in.Certpass, TOTPRequired: in.TOTPRequired,
				Selected: in.InboundID == selectedInbound,
			})
		}
	} else if out.Error == "" {
		out.Error = err.Error()
	}
	return out
}

// SelectOVPNNode fetches the profile for one entitled OpenVPN
// inbound from the panel, stores it as a named profile and pins
// it active; the daemon reconnects within seconds. An empty
// inboundID turns OpenVPN off.
func (s *Service) SelectOVPNNode(inboundID string) error {
	if inboundID == "" {
		return store.SetSelectedOVPNProfile(s.Dir, "")
	}
	cli, err := s.client()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	profile, tag, err := cli.OVPNProfile(ctx, inboundID)
	if err != nil {
		return err
	}
	name := ovpnProfileName(tag, inboundID, store.ReadOVPNSources(s.Dir))
	if err := store.SaveOVPNProfile(s.Dir, name, []byte(profile)); err != nil {
		return err
	}
	sources := store.ReadOVPNSources(s.Dir)
	sources[name] = inboundID
	if err := store.WriteOVPNSources(s.Dir, sources); err != nil {
		return err
	}
	return store.SetSelectedOVPNProfile(s.Dir, name)
}

// ovpnProfileName derives a stored-profile name from the inbound
// tag, disambiguating when the plain name already belongs to a
// different inbound.
func ovpnProfileName(tag, inboundID string, sources map[string]string) string {
	base := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '-'
	}, tag)
	base = strings.Trim(base, "-.")
	if base == "" {
		base = "ovpn"
	}
	if len(base) > 56 {
		base = base[:56]
	}
	name := base
	for i := 2; ; i++ {
		if src, taken := sources[name]; !taken || src == inboundID {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
}
