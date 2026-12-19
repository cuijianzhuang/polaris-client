package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// statusHub is the daemon's live status registry: components
// publish here alongside their status-file writes (dual-write;
// files remain for CLI/fallback), and the app queries the whole
// snapshot over daemon.sock instead of polling files.
type statusHub struct {
	mu sync.Mutex
	st store.DaemonStatus
	// mesh is keyed by inbound ID; st.Mesh is rebuilt sorted.
	mesh map[string]store.MeshStatus
}

func newStatusHub(version string) *statusHub {
	return &statusHub{
		st: store.DaemonStatus{
			Version:   version,
			PID:       os.Getpid(),
			StartedAt: time.Now().Unix(),
		},
		mesh: map[string]store.MeshStatus{},
	}
}

func (h *statusHub) snapshot() store.DaemonStatus {
	if h == nil {
		return store.DaemonStatus{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.st
	out.Mesh = make([]store.MeshStatus, 0, len(h.mesh))
	for _, ms := range h.mesh {
		out.Mesh = append(out.Mesh, ms)
	}
	sort.Slice(out.Mesh, func(i, j int) bool { return out.Mesh[i].Tag < out.Mesh[j].Tag })
	return out
}

func (h *statusHub) publishMesh(ms store.MeshStatus) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.mesh[ms.InboundID] = ms
	h.mu.Unlock()
}

func (h *statusHub) publishProxy(ps store.ProxyStatus) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.st.Proxy = &ps
	h.mu.Unlock()
}

func (h *statusHub) publishLANPeers(peers []store.LANPeer) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.st.LANPeers = peers
	h.mu.Unlock()
}

func (h *statusHub) publishRDHostSessions(s []store.RDHostSession) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.st.RDHostSessions = s
	h.mu.Unlock()
}

func (h *statusHub) publishRDSettings(s store.RDSettingsStatus) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.st.RDSettings = &s
	h.mu.Unlock()
}

func (h *statusHub) publishRDPermissions(p store.RDPermissions) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.st.RDPermissions = &p
	h.mu.Unlock()
}

func (h *statusHub) publishMe(me store.MeInfo) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.st.Me = &me
	h.mu.Unlock()
}

func (h *statusHub) publishUpdate(u store.UpdateStatus) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.st.Update = &u
	h.mu.Unlock()
}

// serveStatusSocket answers {"method":"status"} lines with the
// hub snapshot until ctx ends. Read-only; socket chmod 0666
// because the status files it mirrors are already 0644 and the
// daemon (root/SYSTEM) and app (user) differ.
func (d *Daemon) serveStatusSocket(ctx context.Context) {
	sock := store.DaemonSocketPath(d.Dir)
	_ = os.Remove(sock) // stale socket from a crashed daemon
	ln, err := net.Listen("unix", sock)
	if err != nil {
		d.log.Printf("status socket listen: %v (app falls back to status files)", err)
		return
	}
	_ = os.Chmod(sock, 0o666)
	defer ln.Close()
	defer os.Remove(sock)
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func(conn net.Conn) {
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
			line, err := bufio.NewReader(conn).ReadBytes('\n')
			if err != nil {
				return
			}
			var cmd store.Command
			if json.Unmarshal(line, &cmd) != nil {
				return
			}
			if cmd.Method == "status" {
				raw, _ := json.Marshal(d.hub.snapshot())
				_, _ = conn.Write(append(raw, '\n'))
				return
			}
			raw, _ := json.Marshal(d.handleCommand(cmd))
			_, _ = conn.Write(append(raw, '\n'))
		}(conn)
	}
}
