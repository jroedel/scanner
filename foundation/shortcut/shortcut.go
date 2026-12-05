// Package shortcut puts a program where a person opens it from: Ubuntu's
// list of applications (docs/08-install-and-update.md, "Installing").
//
// This is a foundation leaf: it knows menus, not scanners.
package shortcut

// Shortcut is one menu entry.
type Shortcut struct {
	ID      string // the file's name, without extension: "scanner"
	Name    string // what the menu shows: "Scanner"
	Comment string // a line about it
	Target  string // the program
	Icon    []byte // a 256x256 PNG

	// Categories is the entry's Categories line, as the Desktop Entry
	// Specification spells it ("Graphics;Scanning;"). Empty is "Utility;".
	// The program's to say, since this package knows menus, not what any
	// program is for.
	Categories string
}
