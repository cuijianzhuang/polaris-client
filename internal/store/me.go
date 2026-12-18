package store

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// MeInfo is the cached copy of the panel's /wg-client/me answer:
// the enrolled user's plan and entitlements, refreshed by the
// daemon and right after login. The desktop app reads it from
// disk like every other state file; it is display data only —
// the panel enforces entitlements server-side regardless.
type MeInfo struct {
	UserID                   string `json:"userId"`
	Username                 string `json:"username"`
	AccountExpiresAt         int64  `json:"accountExpiresAt"` // unix seconds, 0 = never
	PlanName                 string `json:"planName"`
	PlanNext                 string `json:"planNext"`
	PlanStatus               string `json:"planStatus"`
	PlanUploadBytes          int64  `json:"planUploadBytes"`
	PlanDownloadBytes        int64  `json:"planDownloadBytes"`
	PlanTotalBytes           int64  `json:"planTotalBytes"` // 0 = unlimited
	PlanExpiresAt            int64  `json:"planExpiresAt"`  // unix seconds, 0 = none
	PlanSpeedNote            string `json:"planSpeedNote"`
	RemoteDesktop            bool   `json:"remoteDesktop"`
	RemoteDesktopMaxSessions int    `json:"remoteDesktopMaxSessions"`
	FetchedAt                int64  `json:"fetchedAt"` // unix seconds
}

// MeInfoPath is where the cached plan & entitlements live.
func MeInfoPath(dir string) string { return filepath.Join(dir, "me.json") }

// WriteMeInfo persists the latest /wg-client/me answer.
func WriteMeInfo(dir string, me MeInfo) error {
	raw, err := json.Marshal(me)
	if err != nil {
		return err
	}
	return os.WriteFile(MeInfoPath(dir), raw, 0o600)
}

// ReadMeInfo loads the cached plan & entitlements; ok is false
// when the panel has never answered (or the file is unreadable).
func ReadMeInfo(dir string) (MeInfo, bool) {
	raw, err := os.ReadFile(MeInfoPath(dir))
	if err != nil {
		return MeInfo{}, false
	}
	var me MeInfo
	if err := json.Unmarshal(raw, &me); err != nil {
		return MeInfo{}, false
	}
	return me, true
}

// RemoveMeInfo drops the cached plan & entitlements (logout).
func RemoveMeInfo(dir string) { _ = os.Remove(MeInfoPath(dir)) }
