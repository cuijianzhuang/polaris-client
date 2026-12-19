package store

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// In-app update plumbing: the GUI app drops an UpdateRequest in
// the shared state dir; the daemon (which owns the privileges)
// performs the update and reports progress through UpdateStatus.
// Both files are 0644 like the other app↔daemon status files.

type UpdateRequest struct {
	AppPath string `json:"appPath"` // GUI executable path (bundle on macOS is derived)
	At      int64  `json:"at"`
}

type UpdateStatus struct {
	State   string `json:"state"` // requested|downloading|installing|done|failed
	Version string `json:"version,omitempty"`
	Detail  string `json:"detail,omitempty"`
	At      int64  `json:"at"`
}

func UpdateRequestPath(dir string) string { return filepath.Join(dir, "update-request.json") }
func UpdateStatusPath(dir string) string  { return filepath.Join(dir, "update-status.json") }

func WriteUpdateRequest(dir string, r UpdateRequest) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return os.WriteFile(UpdateRequestPath(dir), raw, 0o644)
}

func ReadUpdateRequest(dir string) (UpdateRequest, bool) {
	raw, err := os.ReadFile(UpdateRequestPath(dir))
	if err != nil {
		return UpdateRequest{}, false
	}
	var r UpdateRequest
	if json.Unmarshal(raw, &r) != nil {
		return UpdateRequest{}, false
	}
	return r, true
}

func WriteUpdateStatus(dir string, st UpdateStatus) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return os.WriteFile(UpdateStatusPath(dir), raw, 0o644)
}

func ReadUpdateStatus(dir string) (UpdateStatus, bool) {
	raw, err := os.ReadFile(UpdateStatusPath(dir))
	if err != nil {
		return UpdateStatus{}, false
	}
	var st UpdateStatus
	if json.Unmarshal(raw, &st) != nil {
		return UpdateStatus{}, false
	}
	return st, true
}
