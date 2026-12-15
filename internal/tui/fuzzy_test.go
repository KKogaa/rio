package tui

import "testing"

func TestFuzzyMatch(t *testing.T) {
	cases := []struct {
		name, query, text string
		ok                bool
	}{
		{"subsequence", "gtpt", "GET /pets", true},
		{"case insensitive", "POST", "post /orders", true},
		{"and tokens", "post orders", "POST /orders createOrder", true},
		{"and tokens miss", "get orders", "POST /orders", false},
		{"no match", "xyz", "GET /pets", false},
		{"empty query", "  ", "anything", true},
	}
	for _, c := range cases {
		_, _, ok := fuzzyMatch(c.query, c.text)
		if ok != c.ok {
			t.Errorf("%s: ok=%v want %v", c.name, ok, c.ok)
		}
	}
}

func TestFuzzyBoundaryBeatsMidWord(t *testing.T) {
	a, _, _ := fuzzyMatch("users", "GET /users")
	b, _, _ := fuzzyMatch("users", "GET /superusers")
	if a <= b {
		t.Fatalf("/users score %d should beat /superusers %d", a, b)
	}
}

func TestFuzzyPositions(t *testing.T) {
	_, pos, ok := fuzzyMatch("pets", "/pets")
	if !ok || len(pos) != 4 || pos[0] != 1 || pos[3] != 4 {
		t.Fatalf("positions = %v ok=%v", pos, ok)
	}
}
