package appui

import "testing"

func TestRDTerminalStatus(t *testing.T) {
	for _, s := range []string{"rejected", "ended", "expired", "timeout", "terminated"} {
		if !rdTerminalStatus(s) {
			t.Fatalf("%q should be terminal", s)
		}
	}
	for _, s := range []string{"pending", "accepted", "active", ""} {
		if rdTerminalStatus(s) {
			t.Fatalf("%q should not be terminal", s)
		}
	}
}
