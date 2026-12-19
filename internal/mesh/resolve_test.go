package mesh

import (
	"context"
	"errors"
	"net"
	"testing"
)

func stubLookups(t *testing.T, system func(string) ([]net.IP, error), direct func(string, string) ([]net.IP, error)) {
	t.Helper()
	oldSys, oldDir, oldFB := systemLookup, directLookup, FallbackDNS
	systemLookup = func(_ context.Context, host string) ([]net.IP, error) { return system(host) }
	directLookup = func(_ context.Context, server, host string) ([]net.IP, error) { return direct(server, host) }
	FallbackDNS = []string{"198.51.100.53"}
	t.Cleanup(func() { systemLookup, directLookup, FallbackDNS = oldSys, oldDir, oldFB })
}

func TestResolveHostIPLiteral(t *testing.T) {
	ip, src, err := ResolveHostIP(context.Background(), "192.0.2.7")
	if err != nil || ip != "192.0.2.7" || src != "ip" {
		t.Fatalf("literal: %q %q %v", ip, src, err)
	}
}

func TestResolveHostIPSystem(t *testing.T) {
	stubLookups(t,
		func(string) ([]net.IP, error) { return []net.IP{net.ParseIP("192.0.2.9")}, nil },
		func(string, string) ([]net.IP, error) { return nil, errors.New("must not be called") })
	ip, src, err := ResolveHostIP(context.Background(), "hub.example.test")
	if err != nil || ip != "192.0.2.9" || src != "system" {
		t.Fatalf("system: %q %q %v", ip, src, err)
	}
}

// The field failure this guards: the system resolver says "no such
// host" for the hub domain; a public resolver answers, and the
// tunnel config must get the IP anyway.
func TestResolveHostIPFallback(t *testing.T) {
	stubLookups(t,
		func(string) ([]net.IP, error) { return nil, errors.New("no such host") },
		func(server, host string) ([]net.IP, error) {
			if server != "198.51.100.53" || host != "jp.example.test" {
				t.Fatalf("direct lookup args: %q %q", server, host)
			}
			return []net.IP{net.ParseIP("203.0.113.66")}, nil
		})
	ip, src, err := ResolveHostIP(context.Background(), "jp.example.test")
	if err != nil || ip != "203.0.113.66" || src != "fallback" {
		t.Fatalf("fallback: %q %q %v", ip, src, err)
	}
	// And once everything is down, the cached answer still serves.
	stubLookups(t,
		func(string) ([]net.IP, error) { return nil, errors.New("down") },
		func(string, string) ([]net.IP, error) { return nil, errors.New("down") })
	ip, src, err = ResolveHostIP(context.Background(), "jp.example.test")
	if err != nil || ip != "203.0.113.66" || src != "cache" {
		t.Fatalf("cache: %q %q %v", ip, src, err)
	}
}

func TestResolveHostIPAllDown(t *testing.T) {
	stubLookups(t,
		func(string) ([]net.IP, error) { return nil, errors.New("down") },
		func(string, string) ([]net.IP, error) { return nil, errors.New("down") })
	if _, _, err := ResolveHostIP(context.Background(), "never-seen.example.test"); err == nil {
		t.Fatal("expected an error when nothing resolves and no cache exists")
	}
}
