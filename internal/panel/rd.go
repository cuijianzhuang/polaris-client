package panel

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// --- Remote desktop (R0/R2/R3 panel contract) -------------------

type RDDisplay struct {
	ID      string `json:"id"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Primary bool   `json:"primary"`
}

type RDCapabilities struct {
	Displays     []RDDisplay `json:"displays"`
	FileTransfer bool        `json:"fileTransfer"`
	Audio        bool        `json:"audio"`
}

type RDSettings struct {
	AllowHost         bool            `json:"allowHost"`
	ConsentMode       string          `json:"consentMode"`
	HasAccessPassword bool            `json:"hasAccessPassword"`
	TempCodeExpiresAt *string         `json:"tempCodeExpiresAt,omitempty"`
	Capabilities      *RDCapabilities `json:"capabilities,omitempty"`
}

type RDSettingsUpdate struct {
	AllowHost           *bool           `json:"allowHost,omitempty"`
	ConsentMode         *string         `json:"consentMode,omitempty"`
	AccessPassword      *string         `json:"accessPassword,omitempty"`
	ClearAccessPassword bool            `json:"clearAccessPassword,omitempty"`
	TempCode            *string         `json:"tempCode,omitempty"`
	TempCodeMinutes     *int            `json:"tempCodeMinutes,omitempty"`
	ClearTempCode       bool            `json:"clearTempCode,omitempty"`
	Capabilities        *RDCapabilities `json:"capabilities,omitempty"`
}

type RDHost struct {
	UserID       string          `json:"userId"`
	Username     string          `json:"username"`
	DeviceID     string          `json:"deviceId"`
	DeviceName   string          `json:"deviceName"`
	Online       bool            `json:"online"`
	Capabilities *RDCapabilities `json:"capabilities,omitempty"`
	// LAN discovery (client-side merge): the device was heard on
	// the local network just now. LANAddr is its LAN source IP.
	LAN     bool   `json:"lan,omitempty"`
	LANAddr string `json:"lanAddr,omitempty"`
	// LastConnectedAt is client-side only (rd-recent.json): when
	// this app last connected to the device, unix seconds.
	LastConnectedAt int64 `json:"lastConnectedAt,omitempty"`
}

type RDSessionView struct {
	ID                 string          `json:"id"`
	Status             string          `json:"status"`
	ControllerUserID   string          `json:"controllerUserId"`
	ControllerDeviceID string          `json:"controllerDeviceId"`
	HostUserID         string          `json:"hostUserId"`
	HostDeviceID       string          `json:"hostDeviceId"`
	InboundID          string          `json:"inboundId"`
	Path               string          `json:"path,omitempty"`
	DisplayID          string          `json:"displayId,omitempty"`
	DisplaySwitches    int             `json:"displaySwitches,omitempty"`
	AudioEnabled       bool            `json:"audioEnabled,omitempty"`
	HostCapabilities   *RDCapabilities `json:"hostCapabilities,omitempty"`
	Presented          bool            `json:"presented"`
	CreatedAt          string          `json:"createdAt,omitempty"`
	UpdatedAt          string          `json:"updatedAt,omitempty"`
}

type RDInboxEvent struct {
	Type    string        `json:"type"` // session_request | session_update | transfer_update
	Session RDSessionView `json:"session"`
}

type RDInboxResponse struct {
	Events  []RDInboxEvent `json:"events"`
	Version string         `json:"version"`
	Changed bool           `json:"changed"`
}

func (c *Client) RDSettings(ctx context.Context) (*RDSettings, error) {
	var out RDSettings
	if err := c.do(ctx, http.MethodGet, "/wg-client/rd/settings", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateRDSettings(ctx context.Context, u RDSettingsUpdate) (*RDSettings, error) {
	var out RDSettings
	if err := c.do(ctx, http.MethodPost, "/wg-client/rd/settings", u, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RDHosts(ctx context.Context) ([]RDHost, error) {
	var out struct {
		Hosts []RDHost `json:"hosts"`
	}
	if err := c.do(ctx, http.MethodGet, "/wg-client/rd/hosts", nil, &out); err != nil {
		return nil, err
	}
	return out.Hosts, nil
}

func (c *Client) RDInbox(ctx context.Context, since string, waitSeconds int) (*RDInboxResponse, error) {
	q := url.Values{}
	if since != "" {
		q.Set("since", since)
	}
	if waitSeconds > 0 {
		q.Set("wait", strconv.Itoa(waitSeconds))
	}
	var out RDInboxResponse
	if err := c.do(ctx, http.MethodGet, "/wg-client/rd/inbox?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

type RDCreateSessionRequest struct {
	HostUserID        string `json:"hostUserId"`
	HostDeviceID      string `json:"hostDeviceId"`
	InboundID         string `json:"inboundId"`
	AccessPassword    string `json:"accessPassword,omitempty"`
	TempCode          string `json:"tempCode,omitempty"`
	SelectedDisplayID string `json:"selectedDisplayId,omitempty"`
	AudioEnabled      bool   `json:"audioEnabled,omitempty"`
}

func (c *Client) RDCreateSession(ctx context.Context, r RDCreateSessionRequest) (*RDSessionView, error) {
	var out RDSessionView
	if err := c.do(ctx, http.MethodPost, "/wg-client/rd/sessions", r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

type RDConnectByIDRequest struct {
	DeviceID          string `json:"deviceId"`
	AccessPassword    string `json:"accessPassword,omitempty"`
	TempCode          string `json:"tempCode,omitempty"`
	SelectedDisplayID string `json:"selectedDisplayId,omitempty"`
	AudioEnabled      bool   `json:"audioEnabled,omitempty"`
}

// RDConnectByID initiates a session naming only the host's
// device ID; the panel resolves the owning account.
func (c *Client) RDConnectByID(ctx context.Context, r RDConnectByIDRequest) (*RDSessionView, error) {
	var out RDSessionView
	if err := c.do(ctx, http.MethodPost, "/wg-client/rd/connect", r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RDRespondSession(ctx context.Context, id string, accept bool) error {
	return c.do(ctx, http.MethodPost, "/wg-client/rd/sessions/"+id+"/respond", map[string]bool{"accept": accept}, nil)
}

func (c *Client) RDEndSession(ctx context.Context, id, reason string) error {
	return c.do(ctx, http.MethodPost, "/wg-client/rd/sessions/"+id+"/end", map[string]string{"reason": reason}, nil)
}

func (c *Client) RDReportSession(ctx context.Context, id, path string) error {
	return c.do(ctx, http.MethodPost, "/wg-client/rd/sessions/"+id+"/report", map[string]string{"path": path}, nil)
}

func (c *Client) RDSetDisplay(ctx context.Context, id, displayID string) error {
	return c.do(ctx, http.MethodPost, "/wg-client/rd/sessions/"+id+"/display", map[string]string{"displayId": displayID}, nil)
}

// --- File transfers (R3 metadata relay) --------------------------

type RDTransfer struct {
	ID               string `json:"id"`
	SessionID        string `json:"sessionId"`
	FileName         string `json:"fileName"`
	Size             int64  `json:"size"`
	SHA256           string `json:"sha256,omitempty"`
	Direction        string `json:"direction"` // to_host | to_controller
	Status           string `json:"status"`
	BytesTransferred int64  `json:"bytesTransferred,omitempty"`
}

func (c *Client) RDProposeTransfer(ctx context.Context, sessionID string, t RDTransfer) (*RDTransfer, error) {
	var out RDTransfer
	if err := c.do(ctx, http.MethodPost, "/wg-client/rd/sessions/"+sessionID+"/transfers", t, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) RDRespondTransfer(ctx context.Context, transferID string, accept bool) error {
	return c.do(ctx, http.MethodPost, "/wg-client/rd/transfers/"+transferID+"/respond", map[string]bool{"accept": accept}, nil)
}

func (c *Client) RDCompleteTransfer(ctx context.Context, transferID string, success bool, bytesTransferred int64, reason string) error {
	body := map[string]any{"success": success, "bytesTransferred": bytesTransferred, "reason": reason}
	return c.do(ctx, http.MethodPost, "/wg-client/rd/transfers/"+transferID+"/complete", body, nil)
}

func (c *Client) RDListTransfers(ctx context.Context, sessionID string) ([]RDTransfer, error) {
	var out struct {
		Transfers []RDTransfer `json:"transfers"`
	}
	if err := c.do(ctx, http.MethodGet, "/wg-client/rd/sessions/"+sessionID+"/transfers", nil, &out); err != nil {
		return nil, err
	}
	return out.Transfers, nil
}
