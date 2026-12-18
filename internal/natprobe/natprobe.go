// Package natprobe classifies the local NAT with plain STUN
// binding requests (RFC 5389) against two independent servers:
// the same external mapping from both means endpoint-independent
// mapping ("cone" in the panel's vocabulary), different mappings
// mean endpoint-dependent ("symmetric"), and no answer keeps the
// panel's "unknown". It only fills the natType field of endpoint
// reports — direct-connection decisions still follow handshake
// freshness, never this classification.
package natprobe

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"time"
)

// DefaultServers are public STUN servers used when the panel
// does not dictate any.
var DefaultServers = []string{"stun.l.google.com:19302", "stun.cloudflare.com:3478"}

// Probe returns "cone", "symmetric" or "unknown".
func Probe(servers []string, timeout time.Duration) string {
	if len(servers) == 0 {
		servers = DefaultServers
	}
	var mapped []string
	for _, srv := range servers {
		if len(mapped) >= 2 {
			break
		}
		addr, err := bindingRequest(srv, timeout)
		if err != nil || addr == "" {
			continue
		}
		mapped = append(mapped, addr)
	}
	if len(mapped) == 0 {
		return "unknown"
	}
	// A mapped address equal to a local public address means no
	// NAT at all — the friendliest case, reported as cone.
	if isLocalAddress(mapped[0]) {
		return "cone"
	}
	if len(mapped) == 2 && mapped[0] != mapped[1] {
		return "symmetric"
	}
	return "cone"
}

func isLocalAddress(mapped string) bool {
	host, _, err := net.SplitHostPort(mapped)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP.Equal(ip) {
			return true
		}
	}
	return false
}

// bindingRequest sends one STUN binding request and returns the
// XOR-MAPPED-ADDRESS (or MAPPED-ADDRESS) as host:port.
func bindingRequest(server string, timeout time.Duration) (string, error) {
	raddr, err := net.ResolveUDPAddr("udp", server)
	if err != nil {
		return "", err
	}
	conn, err := net.DialUDP("udp", nil, raddr)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	var txid [12]byte
	if _, err := rand.Read(txid[:]); err != nil {
		return "", err
	}
	req := make([]byte, 20)
	binary.BigEndian.PutUint16(req[0:2], 0x0001) // Binding Request
	binary.BigEndian.PutUint32(req[4:8], 0x2112A442)
	copy(req[8:20], txid[:])
	if _, err := conn.Write(req); err != nil {
		return "", err
	}
	buf := make([]byte, 1500)
	n, err := conn.Read(buf)
	if err != nil {
		return "", err
	}
	return parseBindingResponse(buf[:n], txid)
}

func parseBindingResponse(msg []byte, txid [12]byte) (string, error) {
	if len(msg) < 20 {
		return "", fmt.Errorf("short STUN response")
	}
	if binary.BigEndian.Uint16(msg[0:2]) != 0x0101 {
		return "", fmt.Errorf("not a binding success response")
	}
	if binary.BigEndian.Uint32(msg[4:8]) != 0x2112A442 {
		return "", fmt.Errorf("bad magic cookie")
	}
	length := int(binary.BigEndian.Uint16(msg[2:4]))
	if length > len(msg)-20 {
		length = len(msg) - 20
	}
	attrs := msg[20 : 20+length]
	for len(attrs) >= 4 {
		typ := binary.BigEndian.Uint16(attrs[0:2])
		l := int(binary.BigEndian.Uint16(attrs[2:4]))
		if 4+l > len(attrs) {
			break
		}
		val := attrs[4 : 4+l]
		switch typ {
		case 0x0020: // XOR-MAPPED-ADDRESS
			return parseAddr(val, true, txid), nil
		case 0x0001: // MAPPED-ADDRESS
			return parseAddr(val, false, txid), nil
		}
		attrs = attrs[4+((l+3)&^3):]
	}
	return "", fmt.Errorf("no mapped address attribute")
}

func parseAddr(val []byte, xor bool, txid [12]byte) string {
	if len(val) < 8 || val[1] != 0x01 { // IPv4 only
		return ""
	}
	port := binary.BigEndian.Uint16(val[2:4])
	ipb := append([]byte(nil), val[4:8]...)
	if xor {
		port ^= 0x2112
		cookie := []byte{0x21, 0x12, 0xA4, 0x42}
		for i := 0; i < 4; i++ {
			ipb[i] ^= cookie[i]
		}
	}
	return fmt.Sprintf("%s:%d", net.IP(ipb).String(), port)
}
