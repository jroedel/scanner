package paths_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jroedel/scanner/foundation/paths"
)

func TestForNamesEveryDirectoryAfterTheApp(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")

	d, err := paths.For("scanner")
	if err != nil {
		t.Fatalf("For: %v", err)
	}

	for name, dir := range map[string]string{"Config": d.Config, "Data": d.Data} {
		if filepath.Base(dir) != "scanner" {
			t.Errorf("%s = %s, want a directory named scanner", name, dir)
		}
	}

	if d.Install == "" || !filepath.IsAbs(d.Install) {
		t.Errorf("Install = %q, want an absolute directory", d.Install)
	}
}

// No default may land in the source tree, which is public.
func TestNoDefaultIsInsideTheRepository(t *testing.T) {
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	d, err := paths.For("scanner")
	if err != nil {
		t.Fatalf("For: %v", err)
	}

	for _, dir := range []string{d.Config, d.Data, d.Install} {
		if strings.HasPrefix(dir, repo+string(filepath.Separator)) {
			t.Errorf("%s is inside the repository", dir)
		}
	}
}

func TestXDGIsHonoured(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/x/config")
	t.Setenv("XDG_DATA_HOME", "/x/data")

	d, err := paths.For("app")
	if err != nil {
		t.Fatalf("For: %v", err)
	}

	if d.Config != "/x/config/app" || d.Data != "/x/data/app" {
		t.Errorf("got %+v", d)
	}
}

func TestDocumentsIsTheFolderTheDesktopNames(t *testing.T) {
	home, config := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", config)

	cases := map[string]string{
		"": filepath.Join(home, "Documents"), // no file
		"XDG_DESKTOP_DIR=\"$HOME/Schreibtisch\"\nXDG_DOCUMENTS_DIR=\"$HOME/Dokumente\"\n": filepath.Join(home, "Dokumente"),
		"# written by xdg-user-dirs-update\nXDG_DOCUMENTS_DIR=\"/srv/papers\"\n":          "/srv/papers",
		"XDG_DOCUMENTS_DIR=\"$HOME/\"\n":                                                  filepath.Join(home, "Documents"), // "none"
		"XDG_DOCUMENTS_DIR=\"relative\"\n":                                                filepath.Join(home, "Documents"),
	}

	for file, want := range cases {
		path := filepath.Join(config, "user-dirs.dirs")
		os.Remove(path)

		if file != "" {
			if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		d, err := paths.For("scanner")
		if err != nil {
			t.Fatal(err)
		}

		if d.Documents != want {
			t.Errorf("with %q: Documents = %s, want %s", file, d.Documents, want)
		}
	}
}
