package main

import "testing"

func TestKeysAndSteps(t *testing.T) {
	k, err := keys("3{enter}abc{bs}{up}{ctrl-c}")
	if err != nil || k != "3\rabc\x7f\x1b[A\x03" {
		t.Fatalf("keys: %q %v", k, err)
	}
	if _, err := keys("{nope}"); err == nil {
		t.Error("unknown key accepted")
	}
	st, err := parseSteps("# wizard\nexpect Choose 1-7\nsend 3{enter}\n\nsleep 100ms\nexit\n")
	if err != nil || len(st) != 4 || st[0].op != "expect" || st[0].arg != "Choose 1-7" || st[3].op != "exit" {
		t.Fatalf("steps: %+v %v", st, err)
	}
	for _, bad := range []string{"expect", "sleep soon", "type x", "send {x}"} {
		if _, err := parseSteps(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestPlainJoinsRepaintsAndFindsColour(t *testing.T) {
	raw := "\x1b]0;title\x07\x1b[?25l\x1b[1;1HChoose \x1b[32m1-\r\n7\x1b[m [1]: "
	if got := plain([]byte(raw)); got != "Choose 1-7 [1]: " {
		t.Fatalf("plain %q", got)
	}
	if n := len(colorRE.FindAllString(raw, -1)); n != 1 {
		t.Errorf("colour sequences %d, want 1 (a reset is not a colour)", n)
	}
	if colorRE.MatchString("\x1b[1m\x1b[0m\x1b[?25h") {
		t.Error("bold/reset counted as colour")
	}
}
