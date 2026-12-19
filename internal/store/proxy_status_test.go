package store

import (
	"os"
	"testing"
)

func TestProxyStatusRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if _, ok := ReadProxyStatus(dir); ok {
		t.Fatal("status present before any write")
	}
	want := ProxyStatus{Configured: true, Running: false, Mode: "tun", Error: "boom", UpdatedAt: 42}
	if err := WriteProxyStatus(dir, want); err != nil {
		t.Fatal(err)
	}
	got, ok := ReadProxyStatus(dir)
	if !ok || got != want {
		t.Fatalf("got %+v ok=%v, want %+v", got, ok, want)
	}
	fi, err := os.Stat(proxyStatusPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %v, want 0644 (read by the app as another user)", fi.Mode().Perm())
	}
}
