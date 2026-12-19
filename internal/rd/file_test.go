package rd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSanitizeFileName(t *testing.T) {
	cases := map[string]string{
		"report.pdf":          "report.pdf",
		"../../etc/passwd":    "passwd",
		`C:\Users\x\evil.exe`: "evil.exe",
		"..":                  "",
		".":                   "",
		"  a.txt ":            "a.txt",
	}
	for in, want := range cases {
		if got := sanitizeFileName(in); got != want {
			t.Errorf("sanitize(%q)=%q want %q", in, got, want)
		}
	}
}

func TestDedupePath(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.txt")
	if got := dedupePath(p); got != p {
		t.Fatalf("fresh path changed: %s", got)
	}
	_ = os.WriteFile(p, []byte("x"), 0o644)
	if got := dedupePath(p); got != filepath.Join(dir, "a (1).txt") {
		t.Fatalf("want a (1).txt got %s", got)
	}
}
