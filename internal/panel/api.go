// Package panel is the control-plane client for the Polaris panel's
// /wg-client API (design wireguard-p2p-client §5, implemented panel-side
// in C0). All endpoints except register take the device token as a
// Bearer credential.
package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrRevoked marks the device-revoked answer (403 device_revoked):
// the panel has revoked this device's key and token together.
var ErrRevoked = errors.New("device revoked by panel")

// ErrUnauthorized marks a plain token rejection (401): the token alone
// was revoked (logout elsewhere / reregister), the key row may live.
var ErrUnauthorized = errors.New("device token rejected")

type Client struct {
	base  string // <panel>/api/v1
	token string
	http  *http.Client
}

// New builds a client for a panel base URL as entered by the user
// (it may already carry a secret admin-path prefix).
func New(panelURL, token string) *Client {
	return &Client{
		base:  strings.TrimRight(panelURL, "/") + "/api/v1",
		token: token,
		http:  &http.Client{}, // no global timeout: peers long-polls
	}
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusForbidden && strings.Contains(string(raw), "device_revoked") {
		return ErrRevoked
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return ErrUnauthorized
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("panel %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(raw)))
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode %s response: %w", path, err)
		}
	}
	return nil
}

// --- wire shapes (mirror internal/panel/wireguard_client.go) ---

type RegisterRequest struct {
	Code         string `json:"code"`
	PublicKey    string `json:"publicKey"`
	PresharedKey string `json:"presharedKey"`
	DeviceName   string `json:"deviceName"`
	Platform     string `json:"platform"`
}

type RegisterResponse struct {
	DeviceToken string `json:"deviceToken"`
	UserID      string `json:"userId"`
	Username    string `json:"username"`
	DeviceID    string `json:"deviceId"`
	PublicKey   string `json:"publicKey"`
	Fingerprint string `json:"fingerprint"`
}

type Hub struct {
	ServerPublicKey string   `json:"serverPublicKey"`
	Host            string   `json:"host"`
	Port            int      `json:"port"`
	Pool            string   `json:"pool"`
	MTU             int      `json:"mtu"`
	DNS             []string `json:"dns"`
	Routes          []string `json:"routes"`
	FullTunnel      bool     `json:"fullTunnel"`
	ClientToClient  bool     `json:"clientToClient"`
	AllowDirect     bool     `json:"allowDirect"`
}

type Self struct {
	Address    string   `json:"address"`
	Subnets    []string `json:"subnets"`
	PublicKey  string   `json:"publicKey"`
	DeviceName string   `json:"deviceName"`
}

type Inbound struct {
	InboundID string `json:"inboundId"`
	Tag       string `json:"tag"`
	Hub       Hub    `json:"hub"`
	Self      Self   `json:"self"`
}

type InboundsResponse struct {
	Revoked  bool      `json:"revoked"`
	UserID   string    `json:"userId"`
	DeviceID string    `json:"deviceId"`
	Inbounds []Inbound `json:"inbounds"`
}

type EndpointCandidate struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	Kind string `json:"kind"` // public | lan
}

type EndpointsRequest struct {
	InboundID  string              `json:"inboundId"`
	NATType    string              `json:"natType"` // cone | symmetric | unknown
	Candidates []EndpointCandidate `json:"candidates"`
}

type Peer struct {
	UserID      string              `json:"userId"`
	Username    string              `json:"username"`
	DeviceID    string              `json:"deviceId"`
	DeviceName  string              `json:"deviceName"`
	PublicKey   string              `json:"publicKey"`
	KeySource   string              `json:"keySource"`
	Address     string              `json:"address"`
	Subnets     []string            `json:"subnets"`
	Endpoints   []EndpointCandidate `json:"endpoints,omitempty"`
	NATType     string              `json:"natType,omitempty"`
	EndpointAge int                 `json:"endpointAgeSeconds,omitempty"`
	PSK         string              `json:"presharedKey,omitempty"`
}

type PeersSnapshot struct {
	InboundID   string `json:"inboundId"`
	Tag         string `json:"tag"`
	Revoked     bool   `json:"revoked"`
	AllowDirect bool   `json:"allowDirect"`
	Hub         Hub    `json:"hub"`
	Self        Self   `json:"self"`
	Peers       []Peer `json:"peers"`
	// Version is the panel's opaque snapshot fingerprint (a hash
	// string), NOT a counter — the panel compares it verbatim with
	// the since cursor. It was mistyped as int64, which made every
	// peers sync fail to decode against a real panel.
	Version string `json:"version"`
	Changed bool   `json:"changed"`
}

// Register exchanges a registration code for a device token.
func (c *Client) Register(ctx context.Context, r RegisterRequest) (*RegisterResponse, error) {
	var out RegisterResponse
	if err := c.do(ctx, http.MethodPost, "/wg-client/register", r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AuthExchange exchanges a browser-authorization code (design
// remote-desktop §4) for a device token. Same request/response
// shapes and enrollment pipeline as Register.
func (c *Client) AuthExchange(ctx context.Context, r RegisterRequest) (*RegisterResponse, error) {
	var out RegisterResponse
	if err := c.do(ctx, http.MethodPost, "/wg-client/auth-exchange", r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Subscription fetches this device's sing-box subscription config
// using the device token (panel #724). Error bodies carry machine
// codes (no_subscription / no_nodes); a revoked device surfaces as
// ErrRevoked via the shared status handling only when the body says
// device_revoked — the panel answers 403 with that code in JSON.
func (c *Client) Subscription(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/wg-client/subscription", nil)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusForbidden && strings.Contains(string(raw), "device_revoked") {
		return nil, ErrRevoked
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, ErrUnauthorized
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("panel subscription: %s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

// UpdateAsset is one downloadable client build from the update
// feed (panel client-distribution, C3 server side).
type UpdateAsset struct {
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// UpdateFeed is the panel's current client release, if any.
type UpdateFeed struct {
	Version    string        `json:"version"`
	ReleasedAt string        `json:"releasedAt"`
	Assets     []UpdateAsset `json:"assets"`
	// AppAssets carries the GUI app packages when the feed
	// source knows them (GitHub fallback). The panel feed only
	// carries daemon assets; this field is never serialized.
	AppAssets []UpdateAsset `json:"-"`
}

// ClientUpdate fetches the update feed. A nil feed (and nil
// error) means the panel has no release info (204: distribution
// off or never synced) — not an error.
func (c *Client) ClientUpdate(ctx context.Context) (*UpdateFeed, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/wg-client/client-update", nil)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, ErrUnauthorized
	}
	if resp.StatusCode/100 != 2 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("panel client-update: %s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	var feed UpdateFeed
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&feed); err != nil {
		return nil, err
	}
	return &feed, nil
}

// Inbounds lists the mesh inbounds this device may join.
// OVPNInbound is one entitled OpenVPN mesh node.
type OVPNInbound struct {
	InboundID    string `json:"inboundId"`
	Tag          string `json:"tag"`
	NodeName     string `json:"nodeName"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Transport    string `json:"transport"`
	Certpass     bool   `json:"certpass"`
	TOTPRequired bool   `json:"totpRequired"`
	HasCert      bool   `json:"hasCert"`
}

func (c *Client) OVPNInbounds(ctx context.Context) ([]OVPNInbound, error) {
	var out struct {
		Inbounds []OVPNInbound `json:"inbounds"`
	}
	if err := c.do(ctx, http.MethodGet, "/wg-client/ovpn-inbounds", nil, &out); err != nil {
		return nil, err
	}
	return out.Inbounds, nil
}

// OVPNProfile fetches the assembled .ovpn for one entitled
// inbound (certificate auto-issued panel-side on first use).
func (c *Client) OVPNProfile(ctx context.Context, inboundID string) (profile, tag string, err error) {
	var out struct {
		Profile string `json:"profile"`
		Tag     string `json:"tag"`
	}
	body := map[string]string{"inboundId": inboundID}
	if err := c.do(ctx, http.MethodPost, "/wg-client/ovpn-profile", body, &out); err != nil {
		return "", "", err
	}
	return out.Profile, out.Tag, nil
}

func (c *Client) Inbounds(ctx context.Context) (*InboundsResponse, error) {
	var out InboundsResponse
	if err := c.do(ctx, http.MethodGet, "/wg-client/inbounds", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MePlan is the plan summary of the device-token's user, in the
// same shape the user-center dashboard shows: traffic counters,
// the plan's own expiry and the speed note. TotalBytes 0 means
// unlimited traffic; ExpiresAt 0 means the plan does not expire.
type MePlan struct {
	Name          string `json:"name"`
	Next          string `json:"next"`
	Status        string `json:"status"`
	UploadBytes   int64  `json:"uploadBytes"`
	DownloadBytes int64  `json:"downloadBytes"`
	TotalBytes    int64  `json:"totalBytes"`
	ExpiresAt     int64  `json:"expiresAt"`
	SpeedNote     string `json:"speedNote"`
}

// MeEntitlements carries the feature entitlements the client
// gates its modules on. The panel still enforces everything
// server-side; this is for display and for not offering actions
// the account cannot use.
type MeEntitlements struct {
	RemoteDesktop            bool `json:"remoteDesktop"`
	RemoteDesktopMaxSessions int  `json:"remoteDesktopMaxSessions"`
}

// MeResponse is GET /wg-client/me: who this device belongs to,
// their plan and their entitlements.
type MeResponse struct {
	UserID           string         `json:"userId"`
	Username         string         `json:"username"`
	AccountExpiresAt int64          `json:"accountExpiresAt"` // unix seconds, 0 = never
	Plan             MePlan         `json:"plan"`
	Entitlements     MeEntitlements `json:"entitlements"`
	ServerTime       int64          `json:"serverTime"`
}

// Me fetches the plan & entitlements of the enrolled user. Panels
// older than the /wg-client/me endpoint answer 404; callers treat
// any error as "no info yet" and keep the last cached copy.
func (c *Client) Me(ctx context.Context) (*MeResponse, error) {
	var out MeResponse
	if err := c.do(ctx, http.MethodGet, "/wg-client/me", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ReportEndpoints publishes this device's endpoint candidates.
func (c *Client) ReportEndpoints(ctx context.Context, r EndpointsRequest) error {
	return c.do(ctx, http.MethodPost, "/wg-client/endpoints", r, nil)
}

// Peers long-polls one inbound's peer snapshot. since is the last seen
// version fingerprint ("" = full snapshot); waitSeconds caps the hold.
func (c *Client) Peers(ctx context.Context, inboundID string, since string, waitSeconds int) (*PeersSnapshot, error) {
	path := fmt.Sprintf("/wg-client/peers?inboundId=%s&since=%s&wait=%d", inboundID, url.QueryEscape(since), waitSeconds)
	var out PeersSnapshot
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

type ReregisterRequest struct {
	PublicKey    string `json:"publicKey"`
	PresharedKey string `json:"presharedKey"`
}

// Reregister rotates this device's keypair + PSK, keeping the DeviceID.
func (c *Client) Reregister(ctx context.Context, r ReregisterRequest) error {
	return c.do(ctx, http.MethodPost, "/wg-client/reregister", r, nil)
}

// Logout revokes only the device token (the key row survives).
func (c *Client) Logout(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return c.do(ctx, http.MethodPost, "/wg-client/logout", nil, nil)
}
