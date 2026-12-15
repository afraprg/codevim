package session

import (
	"fmt"
	"testing"
)

func TestSessionRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := &Session{Root: "/proj", Files: []FileState{{Path: "/proj/a.go", Line: 3, Col: 4, TopLine: 1}}, Active: 0, SidebarVisible: true, Expanded: []string{"/proj/sub"}}
	if err := Save(dir, s); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir, "/proj")
	if err != nil || got == nil {
		t.Fatal(got, err)
	}
	if got.Files[0] != s.Files[0] || !got.SidebarVisible || got.Expanded[0] != "/proj/sub" {
		t.Fatalf("%+v", got)
	}
	if other, _ := Load(dir, "/other"); other != nil {
		t.Fatal("sessions must be per project")
	}
}

func TestRecent(t *testing.T) {
	dir := t.TempDir()
	r := LoadRecent(dir)
	for i := 0; i < MaxRecent+10; i++ {
		r.Add(fmt.Sprintf("/f%d", i))
	}
	r.Add("/f3") // move to front
	if r.Rank("/f3") != 0 || len(r.Files) != MaxRecent {
		t.Fatalf("rank %d len %d", r.Rank("/f3"), len(r.Files))
	}
	r.Remove("/f3")
	if r.Rank("/f3") != -1 {
		t.Fatal("remove failed")
	}
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	r2 := LoadRecent(dir)
	if len(r2.Files) != MaxRecent-1 || r2.Files[0] != r.Files[0] {
		t.Fatalf("reloaded %d", len(r2.Files))
	}
}
