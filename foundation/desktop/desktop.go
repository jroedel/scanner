// Package desktop asks the person's desktop to open a file, or to show it in
// its folder, as double-clicking it or "Show in folder" in a browser's
// downloads would.
//
// Both go through the desktop's own programs rather than any of ours, so a
// file opens in whatever the person chose for its kind (an image viewer for
// a JPEG, a PDF reader for a PDF), and the folder in their file manager.
//
//   - Open is xdg-open, as foundation/browser opens a page.
//   - Show asks the file manager over D-Bus to open the folder with the
//     files selected (org.freedesktop.FileManager1.ShowItems, which Files on
//     Ubuntu, Dolphin, Nemo and Caja all answer). When nothing answers, the
//     folder is opened with xdg-open instead, without the selection: still
//     the right folder.
//
// dbus-send rather than a D-Bus library: it is on every Ubuntu desktop
// (dbus-bin), the call is one line, and a library would be the program's
// only reason to speak D-Bus.
package desktop

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ErrNoDisplay is a computer with no graphical session, reached over SSH:
// there is nowhere to open anything.
var ErrNoDisplay = errors.New("there is no desktop here to open it on")

// askFor bounds the file manager's answer. It answers at once when it is
// running, and in a second or two when D-Bus starts it.
const askFor = 5 * time.Second

// Desktop opens files on this computer's desktop.
type Desktop struct{}

// Open opens the file at path in the program the person chose for its kind,
// and returns without waiting for it.
func (Desktop) Open(path string) error {
	if !hasDisplay() {
		return ErrNoDisplay
	}

	return start("xdg-open", path)
}

// Show opens the folder holding paths in the file manager, with them
// selected. They are expected to be in one folder: the first one's.
func (Desktop) Show(paths ...string) error {
	if len(paths) == 0 {
		return errors.New("there is nothing to show")
	}

	if !hasDisplay() {
		return ErrNoDisplay
	}

	ctx, cancel := context.WithTimeout(context.Background(), askFor)
	defer cancel()

	if err := exec.CommandContext(ctx, "dbus-send", showArgs(paths)...).Run(); err == nil {
		return nil
	}

	return start("xdg-open", filepath.Dir(paths[0]))
}

// showArgs is dbus-send's arguments for ShowItems. Its array syntax
// separates items with commas, so a comma in a path is escaped as it is in
// any URI; the file manager reads it back as a comma.
func showArgs(paths []string) []string {
	uris := make([]string, len(paths))
	for i, p := range paths {
		u := url.URL{Scheme: "file", Path: p}
		uris[i] = strings.ReplaceAll(u.String(), ",", "%2C")
	}

	return []string{
		"--session", "--type=method_call", "--print-reply",
		"--dest=org.freedesktop.FileManager1",
		"/org/freedesktop/FileManager1",
		"org.freedesktop.FileManager1.ShowItems",
		"array:string:" + strings.Join(uris, ","),
		"string:", // the startup id: none
	}
}

// start runs a program without waiting for it, and collects it when it
// ends, so that nothing it leaves behind lingers as a zombie.
func start(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}

	go cmd.Wait()

	return nil
}

func hasDisplay() bool {
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}
