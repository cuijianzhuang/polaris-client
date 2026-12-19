package store

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// ReceivedFile is one completed remote-desktop file transfer
// into the state dir's downloads/ folder.
type ReceivedFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	At   int64  `json:"at"` // unix seconds
}

func receivedFilesPath(dir string) string {
	return filepath.Join(dir, "received-files.json")
}

// AppendReceivedFile records a received file, keeping the last 50.
func AppendReceivedFile(dir string, rf ReceivedFile) error {
	list := ReadReceivedFiles(dir)
	list = append([]ReceivedFile{rf}, list...)
	if len(list) > 50 {
		list = list[:50]
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	tmp := receivedFilesPath(dir) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, receivedFilesPath(dir))
}

func ReadReceivedFiles(dir string) []ReceivedFile {
	raw, err := os.ReadFile(receivedFilesPath(dir))
	if err != nil {
		return nil
	}
	var list []ReceivedFile
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	return list
}
