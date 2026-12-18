package internal

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/identity"
	"github.com/cuijianzhuang/polaris-client/internal/login"
	"github.com/cuijianzhuang/polaris-client/internal/panel"
)

// TestLoginFlowLoopback drives the browser authorization flow with a
// substituted browser opener that immediately follows the loopback
// redirect the way the panel would after approval.
func TestLoginFlowLoopback(t *testing.T) {
	srv := httptest.NewServer((&fakePanel{}).handler())
	defer srv.Close()

	kp, err := identity.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	old := login.OpenBrowser
	defer func() { login.OpenBrowser = old }()
	login.OpenBrowser = func(rawurl string) error {
		u, err := url.Parse(rawurl)
		if err != nil {
			return err
		}
		q := u.Query()
		if q.Get("publicKey") != kp.PublicKey {
			t.Errorf("authorize URL publicKey mismatch")
		}
		redirect := q.Get("redirect")
		if !strings.HasPrefix(redirect, "http://127.0.0.1:") {
			t.Errorf("redirect is not loopback: %s", redirect)
		}
		go func() {
			cb, _ := url.Parse(redirect)
			cq := cb.Query()
			cq.Set("code", "AUTH1")
			cq.Set("state", q.Get("state"))
			cb.RawQuery = cq.Encode()
			resp, err := http.Get(cb.String())
			if err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}

	code, err := login.Flow(context.Background(), srv.URL, "pc", "linux", kp.PublicKey, 10*time.Second)
	if err != nil {
		t.Fatalf("flow: %v", err)
	}
	if code != "AUTH1" {
		t.Fatalf("code = %q", code)
	}

	psk, _ := identity.GeneratePSK()
	cli := panel.New(srv.URL, "")
	resp, err := cli.AuthExchange(context.Background(), panel.RegisterRequest{
		Code: code, PublicKey: kp.PublicKey, PresharedKey: psk, DeviceName: "pc", Platform: "linux",
	})
	if err != nil {
		t.Fatalf("auth exchange: %v", err)
	}
	if resp.DeviceToken != "tok-123" {
		t.Fatalf("token = %q", resp.DeviceToken)
	}

	authed := panel.New(srv.URL, resp.DeviceToken)
	raw, err := authed.Subscription(context.Background())
	if err != nil {
		t.Fatalf("subscription: %v", err)
	}
	if !strings.Contains(string(raw), `"outbounds"`) {
		t.Fatalf("subscription body: %s", raw)
	}
}

// TestLoginFlowStateMismatch ensures a forged callback is rejected.
func TestLoginFlowStateMismatch(t *testing.T) {
	kp, _ := identity.GenerateKeyPair()
	old := login.OpenBrowser
	defer func() { login.OpenBrowser = old }()
	login.OpenBrowser = func(rawurl string) error {
		u, _ := url.Parse(rawurl)
		redirect := u.Query().Get("redirect")
		go func() {
			cb, _ := url.Parse(redirect)
			cq := cb.Query()
			cq.Set("code", "AUTH1")
			cq.Set("state", "forged-state")
			cb.RawQuery = cq.Encode()
			resp, err := http.Get(cb.String())
			if err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
	_, err := login.Flow(context.Background(), "http://panel.invalid", "pc", "linux", kp.PublicKey, 10*time.Second)
	if err == nil || !strings.Contains(err.Error(), "state mismatch") {
		t.Fatalf("expected state mismatch error, got %v", err)
	}
}
