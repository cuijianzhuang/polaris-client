package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/cuijianzhuang/polaris-client/internal/panel"
)

// ApplyMacApp downloads the macOS app asset (a tarball containing
// PolarisClient.app), verifies it, and swaps the bundle at
// bundlePath, keeping the previous bundle as bundlePath+".old".
func ApplyMacApp(ctx context.Context, asset *panel.UpdateAsset, bundlePath string) error {
	raw, err := fetchVerified(ctx, asset)
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(bundlePath), ".polaris-appupd-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	bundle, err := extractAppBundle(raw, stage)
	if err != nil {
		return err
	}
	oldPath := bundlePath + ".old"
	_ = os.RemoveAll(oldPath)
	if _, err := os.Stat(bundlePath); err == nil {
		if err := os.Rename(bundlePath, oldPath); err != nil {
			return fmt.Errorf("move current app aside: %w", err)
		}
	}
	if err := os.Rename(bundle, bundlePath); err != nil {
		_ = os.Rename(oldPath, bundlePath)
		return fmt.Errorf("install new app: %w", err)
	}
	return nil
}

// extractAppBundle unpacks the PolarisClient.app tree from a
// .tar.gz into stage and returns the bundle path. Entries outside
// the bundle prefix or escaping the stage dir are rejected.
func extractAppBundle(raw []byte, stage string) (string, error) {
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("open app tarball: %w", err)
	}
	tr := tar.NewReader(gz)
	const prefix = "PolarisClient.app"
	found := false
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("read app tarball: %w", err)
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		if name != prefix && !strings.HasPrefix(name, prefix+"/") {
			continue
		}
		dst := filepath.Join(stage, name)
		if dst != stage && !strings.HasPrefix(dst, stage+string(os.PathSeparator)) {
			return "", fmt.Errorf("app tarball entry escapes stage: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return "", err
			}
			found = found || name == prefix
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return "", err
			}
			data, err := io.ReadAll(io.LimitReader(tr, 256<<20))
			if err != nil {
				return "", err
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			if err := os.WriteFile(dst, data, mode); err != nil {
				return "", err
			}
			found = true
		}
	}
	if !found {
		return "", fmt.Errorf("app tarball contains no PolarisClient.app")
	}
	return filepath.Join(stage, prefix), nil
}
