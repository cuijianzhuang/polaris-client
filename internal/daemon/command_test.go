package daemon

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/store"
)

func TestCommandSocketRoundTrip(t *testing.T) {
	dir := t.TempDir()
	d := New(dir, &store.State{}, log.New(os.Stderr, "", 0))
	d.hub = newStatusHub("test")
	d.initCommandToken()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go d.serveStatusSocket(ctx)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(store.DaemonSocketPath(dir)); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("socket never appeared")
		}
		time.Sleep(10 * time.Millisecond)
	}
	reply, ok := store.SendCommand(dir, "proxy.setMode", map[string]string{"Mode": "tun"})
	if !ok || !reply.OK {
		t.Fatalf("command failed: ok=%v reply=%+v", ok, reply)
	}
	if store.ProxyMode(dir) != "tun" {
		t.Fatalf("mode not applied: %q", store.ProxyMode(dir))
	}
	select {
	case <-d.proxyWake:
	default:
		t.Fatal("proxy loop not woken")
	}
	// Wrong token is rejected and changes nothing.
	_ = os.WriteFile(filepath.Join(dir, "cmd-token"), []byte("wrong\n"), 0o600)
	reply, ok = store.SendCommand(dir, "proxy.setMode", map[string]string{"Mode": "system"})
	if !ok || reply.OK {
		t.Fatalf("bad token accepted: %+v", reply)
	}
	if store.ProxyMode(dir) != "tun" {
		t.Fatal("bad-token command changed state")
	}
	// Status still answers on the same socket.
	if _, ok := store.QueryDaemonStatus(dir); !ok {
		t.Fatal("status query broke")
	}
}
