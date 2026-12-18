package internal

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/cuijianzhuang/polaris-client/internal/panel"
	"github.com/cuijianzhuang/polaris-client/internal/selfupdate"
)

func TestVersionCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.1.1", "v0.1.0", 1},
		{"v0.1.0", "v0.1.0", 0},
		{"0.2.0", "v0.10.0", -1},
		{"v1.0.0", "v0.9.9", 1},
	}
	for _, c := range cases {
		if got := selfupdate.CompareVersions(c.a, c.b); got != c.want {
			t.Fatalf("CompareVersions(%q,%q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func makeTarball(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "pkg/" + name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(content)
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestSelfUpdateApplyAndRollback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tarball path")
	}
	payload := []byte("NEW-BINARY")
	arc := makeTarball(t, "polaris-client", payload)
	sum := sha256.Sum256(arc)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(arc)
	}))
	defer srv.Close()
	feed := &panel.UpdateFeed{Version: "v0.2.0", Assets: []panel.UpdateAsset{
		{OS: runtime.GOOS, Arch: runtime.GOARCH, URL: srv.URL + "/polaris-client-v0.2.0-linux-amd64.tar.gz", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(arc))},
	}}
	asset := selfupdate.Available("v0.1.1", feed)
	if asset == nil {
		t.Fatal("expected an available asset")
	}
	if got := selfupdate.Available("v0.2.0", feed); got != nil {
		t.Fatal("same version must not be an update")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "polaris-client")
	if err := os.WriteFile(target, []byte("OLD-BINARY"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := selfupdate.Apply(context.Background(), asset, target); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "NEW-BINARY" {
		t.Fatalf("target = %q", got)
	}
	old, _ := os.ReadFile(target + ".old")
	if string(old) != "OLD-BINARY" {
		t.Fatalf(".old = %q", old)
	}
	if err := selfupdate.Rollback(target); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(target)
	if string(got) != "OLD-BINARY" {
		t.Fatalf("after rollback = %q", got)
	}
	// checksum mismatch refuses
	bad := *asset
	bad.SHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte("nope")))
	target2 := filepath.Join(dir, "pc2")
	_ = os.WriteFile(target2, []byte("OLD"), 0o755)
	if err := selfupdate.Apply(context.Background(), &bad, target2); err == nil {
		t.Fatal("checksum mismatch must fail")
	}
}
