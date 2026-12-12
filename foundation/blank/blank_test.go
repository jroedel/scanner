package blank

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

// The pages are invented: a letter sheet at 300 dpi, 2550 by 3300, its
// paper a little grey and noisy as a scanner sees it, with whatever each
// test draws on it.
const w, h = 2550, 3300

func paper(t *testing.T) *image.Gray {
	t.Helper()

	r := rand.New(rand.NewPCG(1, 2))
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(228 + r.IntN(28))
	}

	return img
}

func fill(img *image.Gray, r image.Rectangle, grey uint8) {
	draw.Draw(img, r, &image.Uniform{color.Gray{Y: grey}}, image.Point{}, draw.Src)
}

// glyph is a letter's worth of strokes, 3 px wide (a quarter of a
// millimetre, a fine pen or 12 pt print), as the outline of a box.
func glyph(img *image.Gray, x, y, gw, gh int, grey uint8) {
	fill(img, image.Rect(x, y, x+gw, y+3), grey)
	fill(img, image.Rect(x, y+gh-3, x+gw, y+gh), grey)
	fill(img, image.Rect(x, y, x+3, y+gh), grey)
	fill(img, image.Rect(x+gw-3, y, x+gw, y+gh), grey)
}

// word is n letters of 12 pt print, about 25 by 35 px each at 300 dpi.
func word(img *image.Gray, x, y, n int, grey uint8) {
	for i := range n {
		glyph(img, x+i*30, y, 24, 34, grey)
	}
}

func TestBlank(t *testing.T) {
	cases := []struct {
		name  string
		draw  func(*image.Gray)
		blank bool
	}{
		{"paper alone", func(*image.Gray) {}, true},
		{
			// The other side's text showing through: lighter than any ink.
			"show-through", func(img *image.Gray) {
				for line := range 40 {
					word(img, 300, 300+line*70, 60, 200)
				}
			}, true,
		},
		{
			// Specks of dust, each a pixel or two.
			"dust", func(img *image.Gray) {
				for i := range 40 {
					x, y := 200+i*53, 250+i*71
					fill(img, image.Rect(x, y, x+2, y+2), 40)
				}
			}, true,
		},
		{
			// A feeder's dark backing along a crooked sheet's edge, and the
			// shadow of its leading edge.
			"edge shadows", func(img *image.Gray) {
				fill(img, image.Rect(0, 0, 60, h), 20)
				fill(img, image.Rect(0, 0, w, 50), 90)
			}, true,
		},
		{"a printed word", func(img *image.Gray) { word(img, 1100, 1600, 6, 40) }, false},
		{"one letter", func(img *image.Gray) { word(img, 1100, 1600, 2, 40) }, false},
		{
			// A handwritten initial, a third of an inch tall.
			"an initial", func(img *image.Gray) {
				fill(img, image.Rect(1200, 1500, 1204, 1600), 60)
				fill(img, image.Rect(1170, 1596, 1204, 1600), 60)
			}, false,
		},
		{
			// A signature: a pen's wave an inch and a half long.
			"a signature", func(img *image.Gray) {
				for x := range 450 {
					y := 2800 + int(25*math.Sin(float64(x)/18))
					fill(img, image.Rect(1500+x, y, 1501+x, y+3), 30)
				}
			}, false,
		},
		{
			"a page of text", func(img *image.Gray) {
				for line := range 40 {
					word(img, 300, 300+line*70, 60, 30)
				}
			}, false,
		},
		{
			// Faint pencil is darker than the cut-off: kept.
			"pencil", func(img *image.Gray) { word(img, 1100, 1600, 6, 150) }, false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			img := paper(t)
			c.draw(img)

			got := Image(img)
			t.Logf("%d of %d cells inked", got.Inked, got.Cells)

			if got.Blank != c.blank {
				t.Fatalf("Blank = %v, want %v (%d of %d cells inked)", got.Blank, c.blank, got.Inked, got.Cells)
			}
		})
	}
}

// TestFile reads the pages as a scanner sends them: JPEG in grey and in
// colour, and a black-and-white PNG, which decodes through the colour model.
func TestFile(t *testing.T) {
	dir := t.TempDir()

	blankPage := paper(t)

	written := paper(t)
	word(written, 1100, 1600, 6, 40)

	asColour := func(g *image.Gray) image.Image {
		c := image.NewRGBA(g.Bounds())
		draw.Draw(c, c.Bounds(), g, image.Point{}, draw.Src)

		return c
	}

	asBW := func(g *image.Gray) image.Image {
		p := image.NewPaletted(g.Bounds(), color.Palette{color.Black, color.White})
		for y := range h {
			for x := range w {
				if g.GrayAt(x, y).Y < 128 {
					p.SetColorIndex(x, y, 0)
				} else {
					p.SetColorIndex(x, y, 1)
				}
			}
		}

		return p
	}

	encJPEG := func(img image.Image) []byte {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 75}); err != nil {
			t.Fatal(err)
		}

		return b.Bytes()
	}

	encPNG := func(img image.Image) []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}

		return b.Bytes()
	}

	cases := []struct {
		name  string
		data  []byte
		blank bool
	}{
		{"grey JPEG, blank", encJPEG(blankPage), true},
		{"grey JPEG, a word", encJPEG(written), false},
		{"colour JPEG, blank", encJPEG(asColour(blankPage)), true},
		{"colour JPEG, a word", encJPEG(asColour(written)), false},
		{"black and white PNG, blank", encPNG(asBW(blankPage)), true},
		{"black and white PNG, a word", encPNG(asBW(written)), false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(dir, "page")
			if err := os.WriteFile(path, c.data, 0o600); err != nil {
				t.Fatal(err)
			}

			got, err := File(path)
			if err != nil {
				t.Fatal(err)
			}

			if got.Blank != c.blank {
				t.Fatalf("Blank = %v, want %v (%d of %d cells inked)", got.Blank, c.blank, got.Inked, got.Cells)
			}
		})
	}
}

func TestNotAPicture(t *testing.T) {
	path := filepath.Join(t.TempDir(), "page")
	if err := os.WriteFile(path, []byte("%PDF-1.4"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := File(path); err == nil {
		t.Fatal("a file that isn't a picture was judged")
	}
}

// A picture too small to have a cell is never called blank.
func TestTiny(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 1, 1))
	fill(img, img.Bounds(), 255)

	if Image(img).Blank {
		t.Fatal("a 1 px picture was called blank")
	}
}

// InkBelow counts what is printed from a row down, for a caller that must not
// cut it off: a legal sheet's last line is found, plain white and a speck of
// dust are not.
func TestInkBelowFindsWhatIsWrittenLowOnAPage(t *testing.T) {
	t.Parallel()

	page := func(ink func(img *image.Gray)) *image.Gray {
		img := image.NewGray(image.Rect(0, 0, 850, 1400))
		for i := range img.Pix {
			img.Pix[i] = 254
		}

		if ink != nil {
			ink(img)
		}

		return img
	}

	line := func(y int) func(*image.Gray) {
		return func(img *image.Gray) {
			for yy := y; yy < y+6; yy++ {
				for x := 200; x < 600; x++ {
					img.SetGray(x, yy, color.Gray{Y: 20})
				}
			}
		}
	}

	if n := InkBelow(page(nil), 1100); n != 0 {
		t.Errorf("white paper has %d inked cells", n)
	}

	if n := InkBelow(page(line(500)), 1100); n != 0 {
		t.Errorf("writing above the line counted: %d", n)
	}

	if n := InkBelow(page(line(1300)), 1100); n == 0 {
		t.Error("a line on the last inches was not found")
	}

	// Writing close to the bottom edge, where a page number is.
	if n := InkBelow(page(line(1380)), 1100); n == 0 {
		t.Error("a line near the bottom edge was not found")
	}
}
