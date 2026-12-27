package commands

import "testing"

// Issue #143: colour follows the terminal and NO_COLOR; the width follows
// the terminal unless --width is given.
func TestOverviewColour(t *testing.T) {
	cases := []struct {
		tty     bool
		noColor string
		want    bool
	}{
		{tty: true, want: true},
		{tty: true, noColor: "1", want: false},
		{tty: false, want: false},
	}
	for _, c := range cases {
		if got := overviewColour(c.tty, c.noColor); got != c.want {
			t.Errorf("tty=%v NO_COLOR=%q: colour=%v, want %v", c.tty, c.noColor, got, c.want)
		}
	}
}

func TestOverviewWidth(t *testing.T) {
	if got := overviewWidth(90, 0, nil); got != 90 {
		t.Errorf("--width 90 = %d", got)
	}
	if got := overviewWidth(0, 132, nil); got != 132 {
		t.Errorf("terminal 132 = %d", got)
	}
	if got := overviewWidth(0, 0, errNoTerminal); got != 80 {
		t.Errorf("no terminal = %d, want 80", got)
	}
}
