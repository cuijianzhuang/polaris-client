package appui

import _ "embed"

// The tray/menu-bar icon is the same artwork as the app icon
// (blue rounded square, white north star) so the brand mark is
// identical in the Dock, the menu bar and the window itself.
//
//go:embed icon.png
var trayIconPNG []byte

// TrayIcon returns the shared brand icon as PNG bytes.
func TrayIcon() []byte {
	return trayIconPNG
}
