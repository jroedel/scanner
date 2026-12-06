package profilefile_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jroedel/scanner/business/domain/profile/profilebus"
	"github.com/jroedel/scanner/business/domain/profile/stores/profilefile"
)

// The profiles go in and come back as they were, and every other key in the
// file is kept: the port, the scanners.
func TestProfilesSurviveTheFileAndLeaveTheRestAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")

	before := "port = 7490\n\n[[scanner]]\nid = \"office\"\nname = \"Office\"\nurl = \"http://192.0.2.10/eSCL\"\n"
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}

	f := profilefile.New(path)

	list, err := f.Load()
	if err != nil || len(list) != 0 {
		t.Fatalf("a file with no profiles: %v %v", list, err)
	}

	want := []profilebus.Profile{
		{ID: "document", Name: "Letters", Scanner: "office", Source: profilebus.FeederBothSides, Color: profilebus.Grey, Resolution: 300,
			Output: profilebus.PDF, OCR: true, Languages: []string{"eng", "deu"}, Folder: "/home/someone/Letters", LeaveOutBlank: true},
		{ID: "image", Name: "Image", Source: profilebus.Glass, Color: profilebus.Colour, Resolution: 600, Output: profilebus.Pictures, Hidden: true},
	}

	if err := f.Save(want); err != nil {
		t.Fatal(err)
	}

	got, err := f.Load()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v (%v)", got, want, err)
	}

	after, _ := os.ReadFile(path)
	for _, keep := range []string{"port = 7490", "[[scanner]]", `url = "http://192.0.2.10/eSCL"`, "[[profile]]", `source = "feeder-both-sides"`} {
		if !strings.Contains(string(after), keep) {
			t.Errorf("the file lost %q:\n%s", keep, after)
		}
	}

	// None at all takes the key away.
	if err := f.Save(nil); err != nil {
		t.Fatal(err)
	}

	if after, _ := os.ReadFile(path); strings.Contains(string(after), "[[profile]]") || !strings.Contains(string(after), "[[scanner]]") {
		t.Errorf("after saving none:\n%s", after)
	}
}
