package store

import "testing"

func TestMeInfoRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if _, ok := ReadMeInfo(dir); ok {
		t.Fatal("empty dir should have no me info")
	}
	want := MeInfo{
		UserID: "u1", Username: "cui", PlanName: "专业版", PlanStatus: "active",
		PlanUploadBytes: 10, PlanDownloadBytes: 20, PlanTotalBytes: 300,
		RemoteDesktop: true, RemoteDesktopMaxSessions: 2, FetchedAt: 999,
	}
	if err := WriteMeInfo(dir, want); err != nil {
		t.Fatal(err)
	}
	got, ok := ReadMeInfo(dir)
	if !ok || got != want {
		t.Fatalf("got %+v ok=%v, want %+v", got, ok, want)
	}
	RemoveMeInfo(dir)
	if _, ok := ReadMeInfo(dir); ok {
		t.Fatal("me info should be gone after remove")
	}
}
