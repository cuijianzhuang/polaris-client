package appui

import (
	"testing"

	"github.com/cuijianzhuang/polaris-client/internal/store"
)

// The account page's plan block comes from the cached
// /wg-client/me answer: no cache → HasMe false (identity rows
// only); with a cache the snapshot carries plan + entitlement.
func TestSnapshotCarriesMe(t *testing.T) {
	dir := t.TempDir()
	if snap := LoadSnapshot(dir); snap.HasMe {
		t.Fatal("no me.json should leave HasMe false")
	}
	if err := store.WriteMeInfo(dir, store.MeInfo{
		PlanName: "专业版", PlanStatus: "active", PlanExpiresAt: 2000000000,
		PlanUploadBytes: 7, PlanDownloadBytes: 8, PlanTotalBytes: 100,
		RemoteDesktop: true,
	}); err != nil {
		t.Fatal(err)
	}
	snap := LoadSnapshot(dir)
	if !snap.HasMe || snap.PlanName != "专业版" || snap.PlanStatus != "active" ||
		snap.PlanExpiresAt != 2000000000 || snap.PlanUpload != 7 || snap.PlanDownload != 8 ||
		snap.PlanTotal != 100 || !snap.RDEntitled {
		t.Fatalf("snapshot me = %+v", snap)
	}
}
