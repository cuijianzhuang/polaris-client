package internal

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/cuijianzhuang/polaris-client/internal/proxy"
)

func TestSingBoxAssetMapping(t *testing.T) {
	// the pinned release must cover every shipped platform
	for _, p := range [][2]string{
		{"linux", "amd64"}, {"linux", "arm64"},
		{"windows", "amd64"}, {"windows", "arm64"},
		{"darwin", "amd64"}, {"darwin", "arm64"},
	} {
		name, ok := proxy.SingBoxAsset(p[0], p[1])
		if !ok || name == "" {
			t.Fatalf("no asset for %s/%s", p[0], p[1])
		}
	}
	if _, ok := proxy.SingBoxAsset("plan9", "amd64"); ok {
		t.Fatal("unsupported platform must not map")
	}
}

func TestExtractSingBoxTarGz(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	body := []byte("fake-sing-box-binary")
	_ = tw.WriteHeader(&tar.Header{Name: "sing-box-1.13.5-linux-amd64/sing-box", Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(body)
	_ = tw.Close()
	_ = gz.Close()
	sum := sha256.Sum256(buf.Bytes())
	_ = hex.EncodeToString(sum[:])
	out, err := proxy.ExtractSingBox(buf.Bytes(), "x.tar.gz", "sing-box")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != string(body) {
		t.Fatalf("extracted %q", out)
	}
	if _, err := proxy.ExtractSingBox(buf.Bytes(), "x.tar.gz", "other"); err == nil {
		t.Fatal("missing binary must error")
	}
}
