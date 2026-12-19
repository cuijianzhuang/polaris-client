package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
)

func TestGitHubFeedPicksPlatformAssets(t *testing.T) {
	daemonName := fmt.Sprintf("polaris-client-v9.9.9-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		daemonName = fmt.Sprintf("polaris-client-v9.9.9-%s-%s.zip", runtime.GOOS, runtime.GOARCH)
	}
	var appName string
	switch runtime.GOOS {
	case "darwin":
		appName = fmt.Sprintf("polaris-app-v9.9.9-macos-%s.tar.gz", runtime.GOARCH)
	case "windows":
		appName = "polaris-app-v9.9.9-windows-amd64.zip"
	case "linux":
		appName = "polaris-app-v9.9.9-linux-amd64.tar.gz"
	}
	sum := sha256.Sum256([]byte("x"))
	sumHex := hex.EncodeToString(sum[:])
	sums := fmt.Sprintf("%s  %s\n%s  %s\n", sumHex, daemonName, sumHex, appName)

	var base string
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/o/r/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"tag_name":"v9.9.9","assets":[
			{"name":%q,"browser_download_url":%q,"size":10},
			{"name":%q,"browser_download_url":%q,"size":10},
			{"name":"sha256sums.txt","browser_download_url":%q,"size":10}
		]}`, daemonName, base+"/dl/"+daemonName, appName, base+"/dl/"+appName, base+"/dl/sha256sums.txt")
	})
	mux.HandleFunc("/dl/sha256sums.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, sums)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	base = srv.URL

	old := GitHubAPIBase
	GitHubAPIBase = srv.URL
	defer func() { GitHubAPIBase = old }()

	feed, err := GitHubFeed(context.Background(), "o/r")
	if err != nil {
		t.Fatal(err)
	}
	if feed.Version != "v9.9.9" {
		t.Fatalf("version = %q", feed.Version)
	}
	a := Available("v0.1.0", feed)
	if a == nil || a.SHA256 != sumHex {
		t.Fatalf("daemon asset = %+v", a)
	}
	app := PickAppAsset(feed, runtime.GOOS, runtime.GOARCH)
	if app == nil || app.SHA256 != sumHex {
		t.Fatalf("app asset = %+v", app)
	}
	if Available("v9.9.9", feed) != nil {
		t.Fatal("same version must not be an update")
	}
}
