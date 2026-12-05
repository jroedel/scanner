package configfile_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jroedel/scanner/foundation/configfile"
)

// A rewrite keeps every key it wasn't asked to change.
func TestAnUpdateKeepsWhatItDidntTouch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")

	if err := os.WriteFile(path, []byte("port = 7490\nclose_after = \"0\"\n\n[later]\nkey = \"kept\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := configfile.Update(path, func(m map[string]any) error {
		m["scanner"] = []map[string]any{{"name": "Scanner A", "url": "https://192.0.2.10/eSCL"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var got struct {
		Port       int    `toml:"port"`
		CloseAfter string `toml:"close_after"`
		Later      struct {
			Key string `toml:"key"`
		} `toml:"later"`
		Scanner []struct {
			Name string `toml:"name"`
		} `toml:"scanner"`
	}

	if err := configfile.Read(path, &got); err != nil {
		t.Fatal(err)
	}

	if got.Port != 7490 || got.CloseAfter != "0" || got.Later.Key != "kept" || len(got.Scanner) != 1 || got.Scanner[0].Name != "Scanner A" {
		t.Errorf("after the update: %+v", got)
	}

	b, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(b), "# Scanner's settings.") {
		t.Errorf("no header:\n%s", b)
	}

	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600: it names the network's scanners", info.Mode().Perm())
	}
}

// Updates made at once, as two parts of the program might, all land.
func TestUpdatesAtOnceLoseNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")

	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			err := configfile.Update(path, func(m map[string]any) error {
				m[fmt.Sprintf("key%02d", i)] = int64(i)
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	got := map[string]any{}
	if err := configfile.Read(path, &got); err != nil {
		t.Fatal(err)
	}

	if len(got) != 20 {
		t.Errorf("%d keys after 20 updates at once: %v", len(got), got)
	}
}

// A change that fails writes nothing, and a missing file is made, with its
// folder.
func TestAFailedChangeWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "config.toml")

	refused := errors.New("refused")
	if err := configfile.Update(path, func(m map[string]any) error { m["x"] = 1; return refused }); !errors.Is(err, refused) {
		t.Fatalf("err = %v", err)
	}

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("a failed change wrote the file")
	}

	if err := configfile.Update(path, func(m map[string]any) error { m["x"] = int64(1); return nil }); err != nil {
		t.Fatal(err)
	}

	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("the folder holds %d files; a temporary one was left behind", len(entries))
	}
}

func TestAFileThatIsntTOMLIsSaidAndLeftAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(path, []byte("this is = = not toml"), 0o600)

	if err := configfile.Update(path, func(map[string]any) error { return nil }); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("err = %v, want it to name the file", err)
	}

	if b, _ := os.ReadFile(path); string(b) != "this is = = not toml" {
		t.Error("a file that couldn't be read was rewritten")
	}
}
