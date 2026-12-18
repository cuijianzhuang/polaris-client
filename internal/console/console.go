// Package console is the client's local web console — the
// "main window" surface of the unified client plan: a
// loopback-only page aggregating the three modules' status
// cards (mesh, proxy, OpenVPN) with the same controls the CLI
// exposes. Actions write the same marker files the daemon
// already watches, so the console needs no daemon RPC.
package console

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/store"
)

type Server struct {
	Dir string
}

type statusView struct {
	Enrolled     bool                   `json:"enrolled"`
	Username     string                 `json:"username,omitempty"`
	DeviceName   string                 `json:"deviceName,omitempty"`
	PanelURL     string                 `json:"panelUrl,omitempty"`
	Suspended    bool                   `json:"suspended"`
	ProxyMode    string                 `json:"proxyMode"`
	ProxySet     bool                   `json:"proxyConfigured"`
	Preferred    string                 `json:"preferredInbound,omitempty"`
	OVPN         bool                   `json:"ovpnConfigured"`
	MeshStatuses []store.MeshStatus     `json:"mesh"`
	Raw          map[string]interface{} `json:"-"`
}

func (s *Server) status() statusView {
	v := statusView{ProxyMode: store.ProxyMode(s.Dir)}
	st, err := store.Load(s.Dir)
	if err == nil && st != nil {
		v.Enrolled = st.DeviceToken != ""
		v.Username = st.Username
		v.DeviceName = st.DeviceName
		v.PanelURL = store.EffectivePanelURL(st)
		v.ProxySet = st.SubURL != ""
	}
	v.Suspended = store.Suspended(s.Dir)
	v.Preferred = store.PreferredInbound(s.Dir)
	if _, err := os.Stat(store.OVPNProfilePath(s.Dir)); err == nil {
		v.OVPN = true
	}
	matches, _ := filepath.Glob(filepath.Join(s.Dir, "mesh-status-*.json"))
	for _, f := range matches {
		base := filepath.Base(f)
		id := strings.TrimSuffix(strings.TrimPrefix(base, "mesh-status-"), ".json")
		if ms, ok := store.ReadMeshStatus(s.Dir, id); ok {
			v.MeshStatuses = append(v.MeshStatuses, ms)
		}
	}
	if v.MeshStatuses == nil {
		v.MeshStatuses = []store.MeshStatus{}
	}
	return v
}

// Handler is the console's HTTP handler (loopback guard
// included). Serve uses it; tests may mount it directly.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(pageHTML))
	})
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, s.status())
	})
	mux.HandleFunc("/api/suspend", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			On bool `json:"on"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var err error
		if body.On {
			err = os.WriteFile(store.SuspendedPath(s.Dir), []byte("1"), 0o600)
		} else {
			err = os.Remove(store.SuspendedPath(s.Dir))
			if os.IsNotExist(err) {
				err = nil
			}
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, s.status())
	})
	mux.HandleFunc("/api/proxy-mode", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if err := store.SetProxyMode(s.Dir, body.Mode); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, s.status())
	})
	mux.HandleFunc("/api/node", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Preferred string `json:"preferred"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var err error
		if body.Preferred == "" {
			err = os.Remove(store.PreferredInboundPath(s.Dir))
			if os.IsNotExist(err) {
				err = nil
			}
		} else {
			err = store.SetPreferredInbound(s.Dir, body.Preferred)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, s.status())
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Loopback-only, and refuse foreign Host headers so a
		// random website cannot DNS-rebind into the console.
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// Serve runs the console until ctx ends.
func (s *Server) Serve(ctx context.Context, port int) error {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

// URL is where the console listens.
func URL(port int) string { return fmt.Sprintf("http://127.0.0.1:%d/", port) }
