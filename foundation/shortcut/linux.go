package shortcut

import (
	"bytes"
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// dataHome is $XDG_DATA_HOME, or ~/.local/share.
func dataHome() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return cmp.Or(os.Getenv("XDG_DATA_HOME"), filepath.Join(home, ".local", "share")), nil
}

// Path is where the entry is: a .desktop file in the applications folder.
func Path(s Shortcut) (string, error) {
	data, err := dataHome()
	if err != nil {
		return "", err
	}

	return filepath.Join(data, "applications", s.ID+".desktop"), nil
}

// Ensure writes the .desktop entry and its icon, when either is missing or
// different. Called at every start of the installed program, so a menu entry
// removed by hand, or a program moved, is put right.
func Ensure(s Shortcut) error {
	data, err := dataHome()
	if err != nil {
		return err
	}

	if len(s.Icon) > 0 {
		icon := filepath.Join(data, "icons", "hicolor", "256x256", "apps", s.ID+".png")
		if err := writeIfChanged(icon, s.Icon, 0o644); err != nil {
			return err
		}
	}

	path, err := Path(s)
	if err != nil {
		return err
	}

	return writeIfChanged(path, []byte(desktop(s)), 0o644)
}

// desktop is the entry (the freedesktop.org Desktop Entry Specification).
// Exec's path is quoted, which the specification allows for any path and
// requires for one with a space.
func desktop(s Shortcut) string {
	quoted := `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", "$", `\$`).Replace(s.Target) + `"`

	return fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=%s
Comment=%s
Exec=%s
Icon=%s
Terminal=false
Categories=%s
`, s.Name, s.Comment, quoted, s.ID, cmp.Or(s.Categories, "Utility;"))
}

// Remove takes the entry away, and its icon.
func Remove(s Shortcut) error {
	data, err := dataHome()
	if err != nil {
		return err
	}

	for _, p := range []string{
		filepath.Join(data, "applications", s.ID+".desktop"),
		filepath.Join(data, "icons", "hicolor", "256x256", "apps", s.ID+".png"),
	} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}

	return nil
}

func writeIfChanged(path string, data []byte, mode os.FileMode) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}

	return os.Rename(tmp, path)
}

// configHome is $XDG_CONFIG_HOME, or ~/.config.
func configHome() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return cmp.Or(os.Getenv("XDG_CONFIG_HOME"), filepath.Join(home, ".config")), nil
}

// AutostartPath is where the entry that starts the program at login is: a
// .desktop file in the autostart folder (the freedesktop.org Desktop
// Application Autostart Specification, which GNOME on Ubuntu follows).
func AutostartPath(s Shortcut) (string, error) {
	cfg, err := configHome()
	if err != nil {
		return "", err
	}

	return filepath.Join(cfg, "autostart", s.ID+".desktop"), nil
}

// Autostart starts the program at login, with args: written when missing
// or different, so that it follows the program if it moves. The icon is
// the menu entry's (Ensure).
func Autostart(s Shortcut, args ...string) error {
	path, err := AutostartPath(s)
	if err != nil {
		return err
	}

	entry := desktop(s)

	// The arguments after the quoted program: simple words only, which
	// need no quoting (the program's own flags).
	for _, a := range args {
		if strings.ContainsAny(a, " \t\n\"'\\$`%") {
			return fmt.Errorf("shortcut: %q needs quoting in an Exec line, which Autostart doesn't do", a)
		}
	}

	if len(args) > 0 {
		entry = strings.Replace(entry, "\nIcon=", " "+strings.Join(args, " ")+"\nIcon=", 1)
	}

	// Some moments after login, for the network to be up: the program's
	// first act is finding its scanners again.
	entry += "X-GNOME-Autostart-enabled=true\nX-GNOME-Autostart-Delay=10\n"

	return writeIfChanged(path, []byte(entry), 0o644)
}

// RemoveAutostart takes the login entry away, if there is one.
func RemoveAutostart(s Shortcut) error {
	path, err := AutostartPath(s)
	if err != nil {
		return err
	}

	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}

	return nil
}
