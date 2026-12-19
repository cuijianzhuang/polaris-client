package daemon

import (
	"context"
	"log"
	"os"
	"testing"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/store"
)

func TestStatusSocketRoundTrip(t *testing.T) {
	dir := t.TempDir()
	d := &Daemon{Dir: dir, Version: "v9.9.9", log: log.New(os.Stderr, "", 0)}
	d.hub = newStatusHub(d.Version)
	d.hub.publishProxy(store.ProxyStatus{Configured: true, Running: true})
	d.hub.publishMesh(store.MeshStatus{InboundID: "a", Tag: "wg", Up: true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go d.serveStatusSocket(ctx)
	deadline := time.Now().Add(3 * time.Second)
	for {
		st, ok := store.QueryDaemonStatus(dir)
		if ok {
			if st.Version != "v9.9.9" || st.Proxy == nil || !st.Proxy.Running ||
				len(st.Mesh) != 1 || st.Mesh[0].Tag != "wg" {
				t.Fatalf("bad status: %+v", st)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("status socket never answered")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestQueryDaemonStatusDown(t *testing.T) {
	if _, ok := store.QueryDaemonStatus(t.TempDir()); ok {
		t.Fatal("no daemon should report not-ok")
	}
}
