package daemon

import (
	"context"
	"os"
	"runtime"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/selfupdate"
	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// watchUpdateRequests polls for an update request dropped by the
// GUI app and performs the update with the daemon's privileges:
// the app itself cannot replace the daemon binary or the app
// bundle in their install locations.
func (d *Daemon) watchUpdateRequests(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.updateWake:
			req, ok := store.ReadUpdateRequest(d.Dir)
			if !ok {
				continue
			}
			_ = os.Remove(store.UpdateRequestPath(d.Dir))
			d.performUpdate(ctx, req)
		case <-t.C:
			req, ok := store.ReadUpdateRequest(d.Dir)
			if !ok {
				continue
			}
			_ = os.Remove(store.UpdateRequestPath(d.Dir))
			d.performUpdate(ctx, req)
		}
	}
}

func (d *Daemon) performUpdate(ctx context.Context, req store.UpdateRequest) {
	set := func(state, version, detail string) {
		u := store.UpdateStatus{State: state, Version: version, Detail: detail, At: time.Now().Unix()}
		_ = store.WriteUpdateStatus(d.Dir, u)
		d.hub.publishUpdate(u)
	}
	if d.Version == "" || d.Version == "dev" {
		set("failed", "", "dev 构建不支持应用内更新")
		return
	}
	set("downloading", "", "")
	feed, err := selfupdate.ResolveFeed(ctx, d.Client)
	if err != nil || feed == nil {
		d.log.Printf("update: feed unavailable: %v", err)
		set("failed", "", "获取更新信息失败，请稍后重试")
		return
	}
	asset := selfupdate.Available(d.Version, feed)
	if asset == nil {
		set("done", d.Version, "已是最新版本")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		set("failed", feed.Version, "无法定位后台程序路径")
		return
	}
	if err := selfupdate.Apply(ctx, asset, exe); err != nil {
		d.log.Printf("update: daemon apply: %v", err)
		set("failed", feed.Version, "后台程序更新失败："+err.Error())
		return
	}
	d.log.Printf("update: daemon binary updated to %s (takes effect on restart)", feed.Version)
	appUpdated := false
	if req.AppPath != "" {
		if appAsset := selfupdate.PickAppAsset(feed, runtime.GOOS, runtime.GOARCH); appAsset != nil {
			set("installing", feed.Version, "")
			if err := applyAppUpdate(ctx, appAsset, req.AppPath); err != nil {
				d.log.Printf("update: app apply: %v", err)
			} else {
				appUpdated = true
			}
		}
	}
	set("done", feed.Version, "更新完成")
	if appUpdated {
		relaunchApp(req.AppPath)
	}
	// Restart into the new daemon binary (best effort: when the
	// service manager does not cooperate, the swap still applies
	// on the next start).
	restartDaemon(d.Dir)
}
