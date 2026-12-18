package mesh

import (
	"strings"
	"testing"
)

const orderSample = `An asterisk (*) denotes that a network service is disabled.
(1) Wi-Fi
(Hardware Port: Wi-Fi, Device: en0)

(2) USB 10/100/1000 LAN
(Hardware Port: USB 10/100/1000 LAN, Device: en7)

(*) Bluetooth PAN
(Hardware Port: Bluetooth PAN, Device: en3)
`

func TestParsePrimaryService(t *testing.T) {
	svc, err := parsePrimaryService(orderSample, "en7")
	if err != nil || svc != "USB 10/100/1000 LAN" {
		t.Fatalf("by iface = %q, %v", svc, err)
	}
	svc, err = parsePrimaryService(orderSample, "")
	if err != nil || svc != "Wi-Fi" {
		t.Fatalf("fallback = %q, %v", svc, err)
	}
	svc, err = parsePrimaryService(orderSample, "en0")
	if err != nil || svc != "Wi-Fi" {
		t.Fatalf("en0 = %q, %v", svc, err)
	}
}

func TestParseGetDNSOutput(t *testing.T) {
	if got := parseGetDNSOutput("There aren't any DNS Servers set on Wi-Fi.\n"); got != nil {
		t.Fatalf("empty case = %v", got)
	}
	got := parseGetDNSOutput("10.12.0.1\n1.1.1.1\n")
	if len(got) != 2 || got[0] != "10.12.0.1" {
		t.Fatalf("servers = %v", got)
	}
}

func TestDNSManagerApplyRestore(t *testing.T) {
	if !Supported() {
		t.Skip("darwin-only manager behavior")
	}
	var calls []string
	m := NewDNSManager()
	m.run = func(name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		switch {
		case name == "route":
			return "  interface: en0\n", nil
		case strings.Contains(strings.Join(args, " "), "-listnetworkserviceorder"):
			return orderSample, nil
		case strings.Contains(strings.Join(args, " "), "-getdnsservers"):
			return "192.168.1.1\n", nil
		}
		return "", nil
	}
	if err := m.Apply([]string{"10.12.0.1"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply([]string{"10.12.0.1"}); err != nil {
		t.Fatal(err)
	}
	sets := 0
	for _, c := range calls {
		if strings.Contains(c, "-setdnsservers") {
			sets++
		}
	}
	if sets != 1 {
		t.Fatalf("same set applied twice: %v", calls)
	}
	if err := m.Restore(); err != nil {
		t.Fatal(err)
	}
	last := calls[len(calls)-1]
	if !strings.Contains(last, "-setdnsservers Wi-Fi 192.168.1.1") {
		t.Fatalf("restore call = %q", last)
	}
}
