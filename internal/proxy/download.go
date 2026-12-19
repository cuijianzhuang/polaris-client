package proxy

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
	"strings"
	"time"
)

// sing-box auto-download (PX0 completion): the proxy module
// fetches the pinned official release into the state dir's bin/
// when no binary is present, verifying the asset against the
// SHA-256 recorded from the official GitHub release. Bumping the
// version means updating the pin and the digests together.

// SingBoxVersion is the pinned sing-box release.
const SingBoxVersion = "1.13.5"

// singBoxSHA256 maps release asset names to their SHA-256 (hex),
// taken from the official release's asset digests.
var singBoxSHA256 = map[string]string{
	"sing-box-1.13.5-linux-amd64.tar.gz":  "645d2f30bc984177dc48c749d2e856ccad915df412dc364ca0b312385b3ef255",
	"sing-box-1.13.5-linux-arm64.tar.gz":  "d6ca578ed8de5c4dacbd8931fa0bd5dfd940a5767dd6992504f121dbb664bbc9",
	"sing-box-1.13.5-windows-amd64.zip":   "841a46ab1fef823fefd4248229db5220f09535c883b4cfc6d4fbe5903bc3f1d1",
	"sing-box-1.13.5-windows-arm64.zip":   "b9c7eda0ce0f511cf8433181319f983a864f2316c4c1c3a949f5abe447316d71",
	"sing-box-1.13.5-darwin-amd64.tar.gz": "ca37fa11955950c3484bd3365e6d7ed479b8fdd2e41c26a6b4d60faa2283fd3f",
	"sing-box-1.13.5-darwin-arm64.tar.gz": "7700717680c2aa6eb9b034d7114fd16d6f205039255ea406fdd6eb7e3b93d991",
}

var singBoxBaseURL = "https://github.com/SagerNet/sing-box/releases/download"

func SingBoxAsset(goos, goarch string) (string, bool) {
	ext := "tar.gz"
	if goos == "windows" {
		ext = "zip"
	}
	name := fmt.Sprintf("sing-box-%s-%s-%s.%s", SingBoxVersion, goos, goarch, ext)
	_, ok := singBoxSHA256[name]
	return name, ok
}

// EnsureSingBox returns a usable sing-box binary: an existing one
// if present, otherwise a verified download into dir/bin.
func EnsureSingBox(ctx context.Context, dir string) (string, error) {
	if p, err := FindSingBox(dir, ""); err == nil {
		return p, nil
	}
	asset, ok := SingBoxAsset(runtime.GOOS, runtime.GOARCH)
	if !ok {
		return "", fmt.Errorf("no sing-box %s build for %s/%s", SingBoxVersion, runtime.GOOS, runtime.GOARCH)
	}
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", err
	}
	// Repair a bin/ an older root daemon created 0700: whoever can
	// chmod it (the daemon) restores app visibility; the app itself
	// silently keeps the current mode when it is not the owner.
	_ = os.Chmod(binDir, 0o755)
	url := singBoxBaseURL + "/v" + SingBoxVersion + "/" + asset
	hc := &http.Client{Timeout: 10 * time.Minute}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("download sing-box: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download sing-box: HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("download sing-box: %w", err)
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != singBoxSHA256[asset] {
		return "", fmt.Errorf("sing-box download failed checksum verification (%s)", asset)
	}
	binName := "sing-box"
	if runtime.GOOS == "windows" {
		binName = "sing-box.exe"
	}
	bin, err := ExtractSingBox(raw, asset, binName)
	if err != nil {
		return "", err
	}
	dst := filepath.Join(binDir, binName)
	if err := os.WriteFile(dst, bin, 0o755); err != nil {
		return "", err
	}
	return dst, nil
}

// extractSingBox pulls the sing-box binary out of a release
// archive (tar.gz or zip), wherever it sits inside.
func ExtractSingBox(raw []byte, asset, binName string) ([]byte, error) {
	if strings.HasSuffix(asset, ".zip") {
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			if filepath.Base(f.Name) == binName {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return io.ReadAll(rc)
			}
		}
		return nil, fmt.Errorf("%s not found in %s", binName, asset)
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if filepath.Base(hdr.Name) == binName && hdr.Typeflag == tar.TypeReg {
			return io.ReadAll(tr)
		}
	}
	return nil, fmt.Errorf("%s not found in %s", binName, asset)
}
