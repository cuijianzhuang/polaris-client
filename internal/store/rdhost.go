package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// RDHostSession is one live hosted (controlled-side) session as
// published by the daemon for the app's "being controlled" banner.
type RDHostSession struct {
	SessionID          string `json:"sessionId"`
	ControllerDeviceID string `json:"controllerDeviceId"`
	Since              int64  `json:"since"` // unix seconds, media connected
}

func rdHostSessionsPath(dir string) string {
	return filepath.Join(dir, "rd-host-sessions.json")
}

// WriteRDHostSessions publishes the daemon's live hosted sessions
// (0644: the app may run as a different user than the daemon).
func WriteRDHostSessions(dir string, sessions []RDHostSession) error {
	if sessions == nil {
		sessions = []RDHostSession{}
	}
	raw, err := json.Marshal(sessions)
	if err != nil {
		return err
	}
	p := rdHostSessionsPath(dir)
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		return err
	}
	_ = os.Chmod(p, 0o644)
	return nil
}

// ReadRDHostSessions returns the published hosted sessions; a
// missing or stale (>2 min, daemon died without clearing) file
// reads as none so the banner never sticks after a crash.
func ReadRDHostSessions(dir string) []RDHostSession {
	p := rdHostSessionsPath(dir)
	fi, err := os.Stat(p)
	if err != nil || time.Since(fi.ModTime()) > 2*time.Minute {
		return nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var out []RDHostSession
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

const rdDisconnectPrefix = "rd-host-disconnect-"

// RequestRDHostDisconnect asks the daemon to terminate a hosted
// session (the app cannot close the daemon's media session
// itself). The daemon polls for these files every 2 s.
func RequestRDHostDisconnect(dir, sessionID string) error {
	if sessionID == "" || strings.ContainsAny(sessionID, "/\\") {
		return os.ErrInvalid
	}
	return os.WriteFile(filepath.Join(dir, rdDisconnectPrefix+sessionID), nil, 0o644)
}

// ListRDHostDisconnects returns pending disconnect session IDs.
func ListRDHostDisconnects(dir string) []string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), rdDisconnectPrefix) {
			out = append(out, strings.TrimPrefix(e.Name(), rdDisconnectPrefix))
		}
	}
	return out
}

// ClearRDHostDisconnect removes one handled request file.
func ClearRDHostDisconnect(dir, sessionID string) {
	_ = os.Remove(filepath.Join(dir, rdDisconnectPrefix+sessionID))
}

func rdRecentPath(dir string) string { return filepath.Join(dir, "rd-recent.json") }

// RecordRDRecent stamps a successful connect target for the host
// list's "最近连接" line.
func RecordRDRecent(dir, deviceID string) {
	if deviceID == "" {
		return
	}
	m := ReadRDRecent(dir)
	m[deviceID] = time.Now().Unix()
	raw, err := json.Marshal(m)
	if err != nil {
		return
	}
	p := rdRecentPath(dir)
	if os.WriteFile(p, raw, 0o644) == nil {
		_ = os.Chmod(p, 0o644)
	}
}

// ReadRDRecent returns deviceID → last-connected unix seconds.
func ReadRDRecent(dir string) map[string]int64 {
	out := map[string]int64{}
	raw, err := os.ReadFile(rdRecentPath(dir))
	if err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}
