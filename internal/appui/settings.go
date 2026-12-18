package appui

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Settings are the desktop app's own preferences (screen 7 of the
// prototype). They live next to the client state as app-settings.json
// and only steer this app's behavior.
type Settings struct {
	AutoStart       bool   `json:"autoStart"`
	CloseToTray     bool   `json:"closeToTray"`
	Language        string `json:"language"`
	Theme           string `json:"theme"` // system | light | dark
	TrayStatus      bool   `json:"trayStatus"`
	AutoCheckUpdate bool   `json:"autoCheckUpdate"`
}

func DefaultSettings() Settings {
	return Settings{
		AutoStart: true, CloseToTray: true, Language: "zh-CN",
		Theme: "system", TrayStatus: true, AutoCheckUpdate: true,
	}
}

func settingsPath(dir string) string { return filepath.Join(dir, "app-settings.json") }

func LoadSettings(dir string) Settings {
	s := DefaultSettings()
	raw, err := os.ReadFile(settingsPath(dir))
	if err != nil {
		return s
	}
	_ = json.Unmarshal(raw, &s)
	if s.Theme == "" {
		s.Theme = "system"
	}
	return s
}

func SaveSettings(dir string, s Settings) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(settingsPath(dir), raw, 0o644)
}

func (svc *Service) Settings() Settings { return LoadSettings(svc.Dir) }

func (svc *Service) SaveSettings(s Settings) error { return SaveSettings(svc.Dir, s) }
