package mesh

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"
)

// Hub endpoints reach the client as hostnames (e.g.
// jp.cuijianzhuang.com:38374), and wireguard-go resolves them once
// when a config is applied. On machines whose system DNS cannot
// resolve the hub domain — seen in the field on a Windows box whose
// ISP resolver returned "no such host" for the hub domain while
// everything else worked — the apply fails wholesale (IPC error
// -22) and the tunnel never comes up, retry after retry.
//
// ResolveHostIP therefore resolves endpoint hostnames in the
// daemon before rendering: system resolver first, then public
// resolvers queried directly (bypassing a broken local resolver),
// then the last address that worked. The rendered config carries
// an IP literal, so a sick local DNS cannot take the mesh down.

// FallbackDNS are the public resolvers queried directly when the
// system resolver fails. Variable so tests can point it at a stub.
var FallbackDNS = []string{"223.5.5.5", "119.29.29.29", "8.8.8.8"}

// Lookup hooks, stubbed in tests.
var (
	systemLookup = func(ctx context.Context, host string) ([]net.IP, error) {
		return net.DefaultResolver.LookupIP(ctx, "ip4", host)
	}
	directLookup = func(ctx context.Context, server, host string) ([]net.IP, error) {
		r := &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
				d := net.Dialer{Timeout: 3 * time.Second}
				return d.DialContext(ctx, "udp", net.JoinHostPort(server, "53"))
			},
		}
		return r.LookupIP(ctx, "ip4", host)
	}
)

var endpointCache sync.Map // host (string) -> IP literal (string)

// ResolveHostIP returns an IP literal for host. source reports how
// the answer was obtained: "ip" (already a literal), "system",
// "fallback" (a public resolver), or "cache" (the last good answer,
// when every live lookup failed). err is set only when no source
// produced anything.
func ResolveHostIP(ctx context.Context, host string) (ip string, source string, err error) {
	if parsed := net.ParseIP(host); parsed != nil {
		return host, "ip", nil
	}
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	ips, serr := systemLookup(sctx, host)
	cancel()
	if serr == nil && len(ips) > 0 {
		s := ips[0].String()
		endpointCache.Store(host, s)
		return s, "system", nil
	}
	for _, srv := range FallbackDNS {
		dctx, dcancel := context.WithTimeout(ctx, 4*time.Second)
		ips, derr := directLookup(dctx, srv, host)
		dcancel()
		if derr == nil && len(ips) > 0 {
			s := ips[0].String()
			endpointCache.Store(host, s)
			return s, "fallback", nil
		}
	}
	if v, ok := endpointCache.Load(host); ok {
		return v.(string), "cache", nil
	}
	return "", "", fmt.Errorf("resolve %s: system DNS failed (%v) and no fallback resolver answered", host, serr)
}
