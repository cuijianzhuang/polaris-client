// Package login implements the browser authorization flow (design
// remote-desktop §4): the client generates its keypair locally,
// opens the panel's authorization page in the system browser, and
// receives the one-time authorization code either on a loopback
// redirect or by copy-paste. The account password never touches
// the client.
package login

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/identity"
)

// OpenBrowser opens a URL in the system browser. It is a variable
// so tests can substitute a driver.
var OpenBrowser = func(rawurl string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", rawurl).Start()
	case "darwin":
		return exec.Command("open", rawurl).Start()
	default:
		return exec.Command("xdg-open", rawurl).Start()
	}
}

// AuthorizeURL builds the panel authorization page URL.
func AuthorizeURL(panelURL, deviceName, platform, publicKey, redirect, state string) string {
	q := url.Values{}
	q.Set("deviceName", deviceName)
	q.Set("platform", platform)
	q.Set("publicKey", publicKey)
	if redirect != "" {
		q.Set("redirect", redirect)
	}
	if state != "" {
		q.Set("state", state)
	}
	return strings.TrimRight(panelURL, "/") + "/u/wg-client/authorize?" + q.Encode()
}

// Flow runs the loopback variant: it starts a one-shot loopback
// server, opens the browser, and returns the authorization code
// delivered to the callback. state is verified.
func Flow(ctx context.Context, panelURL, deviceName, platform, publicKey string, timeout time.Duration) (string, error) {
	var stateBytes [16]byte
	if _, err := rand.Read(stateBytes[:]); err != nil {
		return "", err
	}
	state := hex.EncodeToString(stateBytes[:])

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("start loopback listener: %w", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	redirect := fmt.Sprintf("http://127.0.0.1:%d/callback", port)

	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if q.Get("state") != state {
			http.Error(w, "state mismatch", http.StatusBadRequest)
			errCh <- fmt.Errorf("authorization callback state mismatch (possible spoofing attempt)")
			return
		}
		code := q.Get("code")
		if code == "" {
			http.Error(w, "missing code", http.StatusBadRequest)
			errCh <- fmt.Errorf("authorization callback carried no code")
			return
		}
		_, _ = w.Write([]byte("<html><body><h3>Authorization received — you can close this tab and return to the client.</h3></body></html>"))
		codeCh <- code
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	authURL := AuthorizeURL(panelURL, deviceName, platform, publicKey, redirect, state)
	if err := OpenBrowser(authURL); err != nil {
		return "", fmt.Errorf("open browser: %w (open this URL manually: %s)", err, authURL)
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case code := <-codeCh:
		return code, nil
	case err := <-errCh:
		return "", err
	case <-ctx.Done():
		return "", fmt.Errorf("timed out waiting for browser authorization (open this URL to retry: %s)", authURL)
	}
}

// FingerprintOf is a small helper for CLI display.
func FingerprintOf(publicKey string) string {
	fp, err := identity.Fingerprint(publicKey)
	if err != nil {
		return "(invalid key)"
	}
	return fp
}
