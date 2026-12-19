package login

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"time"
)

// Portal is an HTTP driver for the panel's user center, used by the
// in-app sign-in: it performs the same portal login a browser would
// (e-mail code or account password), then confirms the client
// authorization in-session and returns the one-time authorization
// code for AuthExchange. GitHub / passkey / SSO sign-ins inherently
// need a browser and stay on the browser flow.
//
// The panel's portal write guard is a static header
// (X-Polaris-Portal: 1) plus the session cookie — no per-page CSRF
// token exists to scrape — so the whole flow is plain JSON calls on
// one cookie jar.
type Portal struct {
	base string
	hc   *http.Client
}

func NewPortal(panelURL string) *Portal {
	jar, _ := cookiejar.New(nil)
	return &Portal{
		base: strings.TrimRight(panelURL, "/"),
		hc:   &http.Client{Jar: jar, Timeout: 30 * time.Second},
	}
}

func (p *Portal) post(ctx context.Context, path string, body any) (int, []byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.base+path, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Polaris-Portal", "1")
	resp, err := p.hc.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, out, err
}

// portalError extracts the panel's {"error": "..."} message.
func portalError(status int, raw []byte) error {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Error != "" {
		return fmt.Errorf("%s", e.Error)
	}
	return fmt.Errorf("面板返回 HTTP %d", status)
}

// PasswordLogin signs in with the user-center account password.
func (p *Portal) PasswordLogin(ctx context.Context, username, password string) error {
	status, raw, err := p.post(ctx, "/u/password/login", map[string]string{
		"username": username, "password": password,
	})
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return portalError(status, raw)
	}
	return nil
}

// EmailCode asks the panel to mail a sign-in code.
func (p *Portal) EmailCode(ctx context.Context, email string) error {
	status, raw, err := p.post(ctx, "/u/email/code", map[string]string{
		"email": email, "purpose": "login",
	})
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return portalError(status, raw)
	}
	return nil
}

// EmailVerify submits the mailed code; on success the portal
// session cookie is set on this Portal.
func (p *Portal) EmailVerify(ctx context.Context, email, code string) error {
	status, raw, err := p.post(ctx, "/u/email/verify", map[string]string{
		"email": email, "code": code, "purpose": "login",
	})
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return portalError(status, raw)
	}
	return nil
}

// AuthorizeConfirm approves this device in the signed-in session
// and returns the one-time authorization code (paste mode: no
// redirect). The code is pinned to publicKey, exactly like the
// browser approval page.
func (p *Portal) AuthorizeConfirm(ctx context.Context, deviceName, platform, publicKey string) (string, error) {
	status, raw, err := p.post(ctx, "/u/wg-client/authorize/confirm", map[string]string{
		"deviceName": deviceName, "platform": platform, "publicKey": publicKey,
		"redirect": "", "state": "",
	})
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", portalError(status, raw)
	}
	var out struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Code == "" {
		return "", fmt.Errorf("面板未返回授权码")
	}
	return out.Code, nil
}
