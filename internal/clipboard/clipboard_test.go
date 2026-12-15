package clipboard

import "testing"

func TestInternalAndOSC52Fallback(t *testing.T) {
	t.Setenv("CODEVIM_NO_SYSTEM_CLIPBOARD", "1")
	var sent string
	c := New(func(s string) { sent = s })
	if c.Backend() != "osc52" {
		t.Fatalf("backend %s", c.Backend())
	}
	c.Copy("line\n", true)
	if sent != "line\n" {
		t.Fatal("OSC 52 not used")
	}
	text, lw := c.Paste()
	if text != "line\n" || !lw {
		t.Fatalf("%q %v", text, lw)
	}
	in := NewInternal()
	in.Copy("x", false)
	if s, lw := in.Paste(); s != "x" || lw || in.Backend() != "internal" {
		t.Fatal("internal clipboard")
	}
}
