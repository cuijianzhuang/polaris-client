package selfupdate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/cuijianzhuang/polaris-client/internal/panel"
)

// GitHubRepo is the public release repo used as the fallback
// update source when the panel's distribution feed is off.
const GitHubRepo = "cuijianzhuang/polaris-client"

// GitHubAPIBase is a var so tests can point at a fake server.
var GitHubAPIBase = "https://api.github.com"

// ResolveFeed returns the panel's update feed when it has one,
// and falls back to the public GitHub release otherwise. A nil
// feed (and nil error) means no source has release info.
func ResolveFeed(ctx context.Context, c *panel.Client) (*panel.UpdateFeed, error) {
	if c != nil {
		feed, err := c.ClientUpdate(ctx)
		if err == nil && feed != nil && feed.Version != "" {
			return feed, nil
		}
	}
	return GitHubFeed(ctx, GitHubRepo)
}

type ghRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

// GitHubFeed builds an update feed from the repo's latest GitHub
// release: the daemon archive and the GUI app package for the
// running platform, with SHA-256 taken from the release's
// sha256sums.txt.
func GitHubFeed(ctx context.Context, repo string) (*panel.UpdateFeed, error) {
	hc := &http.Client{Timeout: 30 * time.Second}
	get := func(url string) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "PolarisClient-Updater")
		req.Header.Set("Accept", "application/vnd.github+json")
		resp, err := hc.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			return nil, fmt.Errorf("github feed: %s", resp.Status)
		}
		return io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	}
	raw, err := get(GitHubAPIBase + "/repos/" + repo + "/releases/latest")
	if err != nil {
		return nil, err
	}
	var rel ghRelease
	if err := json.Unmarshal(raw, &rel); err != nil {
		return nil, fmt.Errorf("github feed: %w", err)
	}
	if rel.TagName == "" {
		return nil, fmt.Errorf("github feed: empty release")
	}
	byName := map[string]struct {
		url  string
		size int64
	}{}
	var sumsURL string
	for _, a := range rel.Assets {
		byName[a.Name] = struct {
			url  string
			size int64
		}{a.URL, a.Size}
		if a.Name == "sha256sums.txt" {
			sumsURL = a.URL
		}
	}
	if sumsURL == "" {
		return nil, fmt.Errorf("github feed: release has no sha256sums.txt")
	}
	sumsRaw, err := get(sumsURL)
	if err != nil {
		return nil, err
	}
	sums := parseSums(string(sumsRaw))
	feed := &panel.UpdateFeed{Version: rel.TagName}
	mk := func(name string) *panel.UpdateAsset {
		a, ok := byName[name]
		if !ok {
			return nil
		}
		sum, ok := sums[name]
		if !ok || sum == "" {
			return nil
		}
		return &panel.UpdateAsset{OS: runtime.GOOS, Arch: runtime.GOARCH, URL: a.url, SHA256: sum, Size: a.size}
	}
	daemonName := fmt.Sprintf("polaris-client-%s-%s-%s.tar.gz", rel.TagName, runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		daemonName = fmt.Sprintf("polaris-client-%s-%s-%s.zip", rel.TagName, runtime.GOOS, runtime.GOARCH)
	}
	if a := mk(daemonName); a != nil {
		feed.Assets = append(feed.Assets, *a)
	}
	var appName string
	switch runtime.GOOS {
	case "darwin":
		appName = fmt.Sprintf("polaris-app-%s-macos-%s.tar.gz", rel.TagName, runtime.GOARCH)
	case "windows":
		appName = fmt.Sprintf("polaris-app-%s-windows-amd64.zip", rel.TagName)
	case "linux":
		appName = fmt.Sprintf("polaris-app-%s-linux-amd64.tar.gz", rel.TagName)
	}
	if appName != "" {
		if a := mk(appName); a != nil {
			feed.AppAssets = append(feed.AppAssets, *a)
		}
	}
	if len(feed.Assets) == 0 && len(feed.AppAssets) == 0 {
		return nil, fmt.Errorf("github feed: no asset for %s/%s in %s", runtime.GOOS, runtime.GOARCH, rel.TagName)
	}
	return feed, nil
}

// parseSums parses sha256sums.txt lines ("<hex>  <name>").
func parseSums(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 {
			out[strings.TrimPrefix(f[1], "*")] = f[0]
		}
	}
	return out
}

// PickAppAsset selects the GUI app asset for goos/goarch.
func PickAppAsset(feed *panel.UpdateFeed, goos, goarch string) *panel.UpdateAsset {
	if feed == nil {
		return nil
	}
	for i := range feed.AppAssets {
		if feed.AppAssets[i].OS == goos && feed.AppAssets[i].Arch == goarch {
			return &feed.AppAssets[i]
		}
	}
	return nil
}
