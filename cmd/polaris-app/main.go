//go:build gui

// polaris-app is the native desktop shell (window + tray) for
// the Polaris client. It is a separate binary behind the gui
// build tag: Fyne needs CGO, and the headless polaris-client
// binary must stay CGO-free for cross builds. Release jobs
// build this on native runners (or fyne-cross) with -tags gui.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/cuijianzhuang/polaris-client/internal/appui"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

var version = "dev"

func main() {
	dirF := flag.String("config-dir", "", "state directory (default: the same directory the daemon uses)")
	flag.Parse()
	// Share the daemon/CLI state directory so the window and the
	// background process always see the same enrollment.
	dir, err := store.DefaultDir(*dirF)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	appui.Run(dir, version)
}
