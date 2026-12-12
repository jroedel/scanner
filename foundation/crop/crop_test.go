package crop_test

import (
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/jroedel/scanner/foundation/crop"
)

func write(t *testing.T, name string, encode func(f *os.File, img image.Image) error) string {
	t.Helper()

	img := image.NewGray(image.Rect(0, 0, 40, 100))
	for y := range 100 {
		for x := range 40 {
			img.SetGray(x, y, color.Gray{Y: uint8(y * 2)}) // each row its own grey, so which rows were kept shows
		}
	}

	path := filepath.Join(t.TempDir(), name)

	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	if err := encode(f, img); err != nil {
		t.Fatal(err)
	}

	f.Close()

	return path
}

func size(t *testing.T, path string) (int, int) {
	t.Helper()

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		t.Fatal(err)
	}

	return cfg.Width, cfg.Height
}

func TestTheBottomOfAPictureIsCutAndNothingElseIsLeftBehind(t *testing.T) {
	t.Parallel()

	for name, encode := range map[string]func(*os.File, image.Image) error{
		"page.jpg": func(f *os.File, img image.Image) error { return jpeg.Encode(f, img, nil) },
		"page.png": func(f *os.File, img image.Image) error { return png.Encode(f, img) },
	} {
		path := write(t, name, encode)

		cut, height, err := crop.File(path, func(image.Image) int { return 60 })
		if err != nil || !cut || height != 100 {
			t.Fatalf("%s: cut %v, was %d tall, %v", name, cut, height, err)
		}

		if w, h := size(t, path); w != 40 || h != 60 {
			t.Errorf("%s is %d × %d, want 40 × 60", name, w, h)
		}

		if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
			t.Errorf("%s: the folder holds %d files, want the picture alone", name, len(entries))
		}
	}
}

func TestAPictureIsLeftAloneWhenNothingNeedsCutting(t *testing.T) {
	t.Parallel()

	path := write(t, "page.jpg", func(f *os.File, img image.Image) error { return jpeg.Encode(f, img, nil) })

	before, _ := os.ReadFile(path)

	for _, rows := range []int{0, -1, 100, 250} {
		if cut, _, err := crop.File(path, func(image.Image) int { return rows }); err != nil || cut {
			t.Fatalf("rows %d: cut %v, %v", rows, cut, err)
		}
	}

	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("a picture that needed no cut was written again")
	}
}

func TestAFileThatIsNoPictureIsAnError(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "x.jpg")
	os.WriteFile(path, []byte("not a picture"), 0o600)

	if _, _, err := crop.File(path, func(image.Image) int { return 10 }); err == nil {
		t.Fatal("no error")
	}
}
