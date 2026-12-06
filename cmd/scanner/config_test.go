package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// Unset is two hours; "0" is keep it open, and must not be taken for unset
// (docs/03-the-local-app.md, "When it closes").
func TestWhenItCloses(t *testing.T) {
	for body, want := range map[string]time.Duration{
		"":                        2 * time.Hour,
		"close_after = \"0\"\n":   0,
		"close_after = \"30m\"\n": 30 * time.Minute,
	} {
		c, err := loadConfig(writeConfig(t, body))
		if err != nil {
			t.Fatalf("%q: %v", body, err)
		}

		if c.CloseAfter.Duration != want {
			t.Errorf("%q: closes after %s, want %s", body, c.CloseAfter.Duration, want)
		}
	}

	for _, body := range []string{"close_after = \"soon\"\n", "close_after = \"-1h\"\n"} {
		if _, err := loadConfig(writeConfig(t, body)); err == nil || !strings.Contains(err.Error(), "length of time") {
			t.Errorf("%q: %v, want it refused", body, err)
		}
	}
}

// A development config keeps its data beside it, never in the real place
// (CLAUDE.md, section 6); with no --config the data is the system's.
func TestWhereTheDataGoes(t *testing.T) {
	path := writeConfig(t, "port = 7490\n")

	c, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}

	if want := filepath.Join(filepath.Dir(path), "data"); c.Data != want || !c.explicit || c.Port != 7490 {
		t.Errorf("--config: data %q (explicit %v, port %d), want %q", c.Data, c.explicit, c.Port, want)
	}

	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))

	c, err = loadConfig("")
	if err != nil {
		t.Fatal(err)
	}

	if want := filepath.Join(dir, "data", "scanner"); c.Data != want || c.explicit || c.Port != defaultPort {
		t.Errorf("no --config: data %q (explicit %v, port %d), want %q", c.Data, c.explicit, c.Port, want)
	}
}

// Scans go to Scans in the documents folder, or beside a development config,
// never among the person's real scans (CLAUDE.md, section 6); "~/" and a
// relative folder are read as a person writes them.
func TestWhereTheScansGo(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))

	path := writeConfig(t, "")
	beside := filepath.Dir(path)

	for body, want := range map[string]string{
		"":                         filepath.Join(beside, "scans"),
		"scans = \"~/Paper\"\n":    filepath.Join(home, "Paper"),
		"scans = \"out\"\n":        filepath.Join(beside, "out"),
		"scans = \"/srv/scans\"\n": "/srv/scans",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}

		c, err := loadConfig(path)
		if err != nil {
			t.Fatal(err)
		}

		if c.Scans != want {
			t.Errorf("%q: scans in %s, want %s", body, c.Scans, want)
		}
	}

	c, err := loadConfig("")
	if err != nil {
		t.Fatal(err)
	}

	if want := filepath.Join(home, "Documents", "Scans"); c.Scans != want {
		t.Errorf("no --config: scans in %s, want %s", c.Scans, want)
	}

	if _, err := os.Stat(c.Scans); err == nil {
		t.Error("reading the config made the scans folder; the first scan should")
	}
}
