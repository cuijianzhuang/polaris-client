package rd

import "testing"

func TestParseKeyNamedAndCombos(t *testing.T) {
	one, err := parseKey("enter")
	if err != nil || len(one) != 1 || one[0].VK != 0x0D {
		t.Fatalf("enter: %+v %v", one, err)
	}
	combo, err := parseKey("ctrl+c")
	if err != nil || len(combo) != 1 || !combo[0].Ctrl || combo[0].VK != 'C' {
		t.Fatalf("ctrl+c: %+v %v", combo, err)
	}
	combo2, err := parseKey("ctrl+shift+esc")
	if err != nil || len(combo2) != 1 || !combo2[0].Ctrl || !combo2[0].Shift || combo2[0].VK != 0x1B {
		t.Fatalf("ctrl+shift+esc: %+v %v", combo2, err)
	}
	f5, err := parseKey("f5")
	if err != nil || len(f5) != 1 || f5[0].VK != 0x74 {
		t.Fatalf("f5: %+v %v", f5, err)
	}
	upper, err := parseKey("A")
	if err != nil || len(upper) != 1 || upper[0].VK != 'A' || !upper[0].Shift {
		t.Fatalf("A should imply shift: %+v %v", upper, err)
	}
	if _, err := parseKey("ctrl+boguskey"); err == nil {
		t.Fatal("unknown combo key should error")
	}
}

func TestParseKeyTypesStrings(t *testing.T) {
	strokes, err := parseKey("héllo")
	if err != nil {
		t.Fatal(err)
	}
	if len(strokes) != 5 {
		t.Fatalf("want 5 unicode strokes, got %d", len(strokes))
	}
	for _, st := range strokes {
		if st.Rune == 0 || st.VK != 0 {
			t.Fatalf("string typing should use unicode strokes: %+v", st)
		}
	}
}

func TestParseMacKey(t *testing.T) {
	enter, err := parseMacKey("enter")
	if err != nil || len(enter) != 1 || enter[0].Code != 36 {
		t.Fatalf("enter: %+v %v", enter, err)
	}
	combo, err := parseMacKey("cmd+shift+a")
	if err != nil || len(combo) != 1 || !combo[0].Win || !combo[0].Shift || combo[0].Code != 0 {
		t.Fatalf("cmd+shift+a: %+v %v", combo, err)
	}
	typed, err := parseMacKey("héllo")
	if err != nil || len(typed) != 5 || typed[1].Rune != 'é' {
		t.Fatalf("typing: %+v %v", typed, err)
	}
}
