package desktop

import (
	"errors"
	"slices"
	"testing"
)

// Nothing here opens anything: the tests check what would be asked, and that
// with no desktop nothing is.

func TestShowAsksTheFileManagerForEveryFile(t *testing.T) {
	got := showArgs([]string{"/home/someone/Scans/2026-12-05 14.32 Document-1.jpg", "/home/someone/Scans/a,b.jpg"})

	want := "array:string:file:///home/someone/Scans/2026-12-05%2014.32%20Document-1.jpg,file:///home/someone/Scans/a%2Cb.jpg"
	if !slices.Contains(got, want) {
		t.Fatalf("args %q lack %q", got, want)
	}

	if !slices.Contains(got, "org.freedesktop.FileManager1.ShowItems") || got[len(got)-1] != "string:" {
		t.Fatalf("args %q", got)
	}
}

func TestWithNoDesktopNothingIsOpened(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")

	if err := (Desktop{}).Open("/nowhere/a.jpg"); !errors.Is(err, ErrNoDisplay) {
		t.Fatalf("Open: %v", err)
	}

	if err := (Desktop{}).Show("/nowhere/a.jpg"); !errors.Is(err, ErrNoDisplay) {
		t.Fatalf("Show: %v", err)
	}
}
