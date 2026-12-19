package store

import (
	"bufio"
	"encoding/json"
	"net"
	"path/filepath"
	"time"
)

// DaemonStatus is the daemon's live in-memory status, served
// over a local unix socket (daemon.sock in the state dir) so the
// desktop app reads fresh state instead of polling status files
// — the file-polling lag/staleness class behind several field
// bugs (settings sync invisible, stale proxy state, permission
// mismatches). The daemon still writes the same status files for
// the CLI and as fallback when it is not running; the socket is
// read-only and carries nothing the 0644 status files do not.
type DaemonStatus struct {
	Version   string `json:"version"`
	PID       int    `json:"pid"`
	StartedAt int64  `json:"startedAt"` // unix seconds

	Mesh           []MeshStatus      `json:"mesh,omitempty"`
	Proxy          *ProxyStatus      `json:"proxy,omitempty"`
	LANPeers       []LANPeer         `json:"lanPeers,omitempty"`
	RDHostSessions []RDHostSession   `json:"rdHostSessions,omitempty"`
	RDSettings     *RDSettingsStatus `json:"rdSettings,omitempty"`
	RDPermissions  *RDPermissions    `json:"rdPermissions,omitempty"`
	Me             *MeInfo           `json:"me,omitempty"`
	Update         *UpdateStatus     `json:"update,omitempty"`
}

func DaemonSocketPath(dir string) string {
	return filepath.Join(dir, "daemon.sock")
}

// QueryDaemonStatus asks the running daemon for its live status.
// Any failure (daemon down, old version, socket missing) returns
// ok=false and callers fall back to the status files.
func QueryDaemonStatus(dir string) (DaemonStatus, bool) {
	var st DaemonStatus
	conn, err := net.DialTimeout("unix", DaemonSocketPath(dir), 250*time.Millisecond)
	if err != nil {
		return st, false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(500 * time.Millisecond))
	if _, err := conn.Write([]byte("{\"method\":\"status\"}\n")); err != nil {
		return st, false
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return st, false
	}
	if json.Unmarshal(line, &st) != nil {
		return st, false
	}
	return st, true
}
