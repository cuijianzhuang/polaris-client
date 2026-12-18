package appui

import (
	"os"
	"path/filepath"
)

// ActivatePath is the file the tray companion touches to ask a
// running (possibly hidden) app window to come to the front; the
// app polls for it and removes it.
func ActivatePath(dir string) string { return filepath.Join(dir, "app-activate") }

func RequestActivate(dir string) {
	_ = os.WriteFile(ActivatePath(dir), []byte("1"), 0o644)
}
