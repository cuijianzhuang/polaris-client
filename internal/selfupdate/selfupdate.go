// Package selfupdate is the client side of the panel's update
// feed: pick the asset for this platform, download it from the
// panel, verify SHA-256 and size, and swap the running binary
// (keeping the previous one as <exe>.old for rollback). The new
// binary takes effect on the next start; a running daemon keeps
// its old code until restarted.
package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/panel"
)

// CompareVersions compares vX.Y.Z strings (leading v optional).
// Returns -1, 0 or 1. Unparseable parts count as 0.
func CompareVersions(a, b string) int {
	pa, pb := parse(a), parse(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func parse(v string) [3]int {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
	for i := 0; i < len(parts) && i < 3; i++ {
		n, _ := strconv.Atoi(strings.TrimSpace(parts[i]))
		out[i] = n
	}
	return out
}

// PickAsset selects the feed asset for goos/goarch.
func PickAsset(feed *panel.UpdateFeed, goos, goarch string) *panel.UpdateAsset {
	if feed == nil {
		return nil
	}
	for i := range feed.Assets {
		if feed.Assets[i].OS == goos && feed.Assets[i].Arch == goarch {
			return &feed.Assets[i]
		}
	}
	return nil
}

// Available returns the asset when the feed offers a version
// newer than current for this platform, else nil.
func Available(current string, feed *panel.UpdateFeed) *panel.UpdateAsset {
	if feed == nil || CompareVersions(feed.Version, current) <= 0 {
		return nil
	}
	return PickAsset(feed, runtime.GOOS, runtime.GOARCH)
}

// fetchVerified downloads the asset and checks size + SHA-256.
func fetchVerified(ctx context.Context, asset *panel.UpdateAsset) ([]byte, error) {
	if asset == nil || asset.URL == "" || asset.SHA256 == "" {
		return nil, fmt.Errorf("incomplete update asset")
	}
	hc := &http.Client{Timeout: 10 * time.Minute}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.URL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download update: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("download update: %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return nil, err
	}
	if asset.Size > 0 && int64(len(raw)) != asset.Size {
		return nil, fmt.Errorf("update size mismatch: got %d, want %d", len(raw), asset.Size)
	}
	sum := sha256.Sum256(raw)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), asset.SHA256) {
		return nil, fmt.Errorf("update sha256 mismatch; refusing to install")
	}
	return raw, nil
}

// Apply downloads the daemon asset, verifies it, and swaps the
// binary at targetPath. The previous binary is kept as
// targetPath+".old".
func Apply(ctx context.Context, asset *panel.UpdateAsset, targetPath string) error {
	binName := "polaris-client"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	return ApplyBinary(ctx, asset, targetPath, binName)
}

// ApplyBinary is Apply for an arbitrary binary name inside the
// archive (used for the GUI app on Windows/Linux).
func ApplyBinary(ctx context.Context, asset *panel.UpdateAsset, targetPath, binName string) error {
	raw, err := fetchVerified(ctx, asset)
	if err != nil {
		return err
	}
	return installBinary(raw, asset, targetPath, binName)
}

func installBinary(raw []byte, asset *panel.UpdateAsset, targetPath, binName string) error {
	stage, err := os.MkdirTemp(filepath.Dir(targetPath), ".polaris-update-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	var newBin string
	var extras []string // sibling files (e.g. wintun.dll) staged too
	if strings.HasSuffix(asset.URL, ".zip") {
		newBin, extras, err = extractZip(raw, stage, binName)
	} else {
		newBin, extras, err = extractTarGz(raw, stage, binName)
	}
	if err != nil {
		return err
	}
	if newBin == "" {
		return fmt.Errorf("update archive contains no %s", binName)
	}
	// Sibling files first (a locked DLL on Windows must not block
	// after the binary already moved), then the swap.
	exeDir := filepath.Dir(targetPath)
	for _, ex := range extras {
		dst := filepath.Join(exeDir, filepath.Base(ex))
		if err := copyFile(ex, dst); err != nil {
			return fmt.Errorf("install %s: %w", filepath.Base(ex), err)
		}
	}
	oldPath := targetPath + ".old"
	_ = os.Remove(oldPath)
	if _, err := os.Stat(targetPath); err == nil {
		if err := os.Rename(targetPath, oldPath); err != nil {
			return fmt.Errorf("move current binary aside: %w", err)
		}
	}
	if err := copyFile(newBin, targetPath); err != nil {
		// Roll back the swap.
		_ = os.Rename(oldPath, targetPath)
		return fmt.Errorf("install new binary: %w", err)
	}
	_ = os.Chmod(targetPath, 0o755)
	return nil
}

// Rollback restores targetPath+".old" over targetPath.
func Rollback(targetPath string) error {
	oldPath := targetPath + ".old"
	if _, err := os.Stat(oldPath); err != nil {
		return fmt.Errorf("no previous binary at %s", oldPath)
	}
	cur := targetPath + ".current"
	_ = os.Remove(cur)
	if _, err := os.Stat(targetPath); err == nil {
		if err := os.Rename(targetPath, cur); err != nil {
			return err
		}
	}
	if err := os.Rename(oldPath, targetPath); err != nil {
		_ = os.Rename(cur, targetPath)
		return err
	}
	_ = os.Remove(cur)
	_ = os.Chmod(targetPath, 0o755)
	return nil
}

func extractZip(raw []byte, stage, binName string) (string, []string, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", nil, fmt.Errorf("open update zip: %w", err)
	}
	var bin string
	var extras []string
	for _, f := range zr.File {
		base := filepath.Base(f.Name)
		if base != binName && base != "wintun.dll" {
			continue
		}
		dst := filepath.Join(stage, base)
		rc, err := f.Open()
		if err != nil {
			return "", nil, err
		}
		data, err := io.ReadAll(io.LimitReader(rc, 256<<20))
		_ = rc.Close()
		if err != nil {
			return "", nil, err
		}
		if err := os.WriteFile(dst, data, 0o755); err != nil {
			return "", nil, err
		}
		if base == binName {
			bin = dst
		} else {
			extras = append(extras, dst)
		}
	}
	return bin, extras, nil
}

func extractTarGz(raw []byte, stage, binName string) (string, []string, error) {
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return "", nil, fmt.Errorf("open update tarball: %w", err)
	}
	tr := tar.NewReader(gz)
	var bin string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, fmt.Errorf("read update tarball: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg || filepath.Base(hdr.Name) != binName {
			continue
		}
		dst := filepath.Join(stage, binName)
		data, err := io.ReadAll(io.LimitReader(tr, 256<<20))
		if err != nil {
			return "", nil, err
		}
		if err := os.WriteFile(dst, data, 0o755); err != nil {
			return "", nil, err
		}
		bin = dst
	}
	return bin, nil, nil
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o755)
}
