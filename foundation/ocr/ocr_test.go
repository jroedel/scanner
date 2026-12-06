package ocr

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLanguagesAreReadFromTheList(t *testing.T) {
	out := "List of available languages in \"/usr/share/tesseract-ocr/5/tessdata/\" (4):\nspa\neng\nosd\ndeu\n"

	if got := languages(out); !slices.Equal(got, []string{"deu", "eng", "spa"}) {
		t.Fatalf("languages %q", got)
	}
}

func TestWhatTesseractSaidIsItsLastLines(t *testing.T) {
	stderr := "Tesseract Open Source OCR Engine v5.5.0 with Leptonica\nError opening data file /x/kli.traineddata\n" +
		"Please make sure the TESSDATA_PREFIX environment variable is set\nFailed loading language 'kli'\n"

	if got := said(stderr, nil); !strings.HasPrefix(got, "Error opening data file") || !strings.HasSuffix(got, "Failed loading language 'kli'") {
		t.Fatalf("said %q", got)
	}
}

// The real thing, where Tesseract is installed with English (CI installs
// it): an invented page with one word on it becomes a PDF in which that
// word can be found.
func TestPagesBecomeASearchablePDF(t *testing.T) {
	tess, err := Find(t.Context())
	if err != nil || !tess.Has("eng") {
		t.Skip("Tesseract with English isn't installed here:", err)
	}

	if tess.Version == "" {
		t.Error("no version read")
	}

	dir := t.TempDir()
	pages := []string{word(t, dir, "1.jpg"), word(t, dir, "2.jpg")}
	out := filepath.Join(dir, "scan.pdf")

	if err := tess.PDF(t.Context(), pages, []string{"eng"}, 300, out); err != nil {
		t.Fatal(err)
	}

	b, err := os.ReadFile(out)
	if err != nil || !bytes.HasPrefix(b, []byte("%PDF-")) {
		t.Fatalf("no PDF: %v", err)
	}

	if entries, _ := os.ReadDir(dir); len(entries) != 3 {
		t.Errorf("the folder holds %d files, want the two pages and the PDF", len(entries))
	}

	if pdftotext, err := exec.LookPath("pdftotext"); err == nil {
		text, err := exec.Command(pdftotext, out, "-").Output()
		if err != nil {
			t.Fatal(err)
		}

		if !strings.Contains(strings.ToUpper(string(text)), "SCANNER") {
			t.Errorf("the PDF's text is %q, want it to hold SCANNER", text)
		}
	}

	// A language not installed fails, saying so, and leaves nothing.
	err = tess.PDF(t.Context(), pages, []string{"kli"}, 300, filepath.Join(dir, "other.pdf"))
	if err == nil || !strings.Contains(err.Error(), "kli") {
		t.Fatalf("a language not installed: %v", err)
	}

	if entries, _ := os.ReadDir(dir); len(entries) != 3 {
		t.Errorf("a failed reading left files: %d", len(entries))
	}
}

// word is an invented page: the word SCANNER in big black blocks on white,
// drawn with a 5×7 font of our own, so no font file is needed.
func word(t *testing.T, dir, name string) string {
	t.Helper()

	glyphs := map[rune][]string{
		'S': {".####", "#....", "#....", ".###.", "....#", "....#", "####."},
		'C': {".####", "#....", "#....", "#....", "#....", "#....", ".####"},
		'A': {".###.", "#...#", "#...#", "#####", "#...#", "#...#", "#...#"},
		'N': {"#...#", "##..#", "#.#.#", "#..##", "#...#", "#...#", "#...#"},
		'E': {"#####", "#....", "#....", "####.", "#....", "#....", "#####"},
		'R': {"####.", "#...#", "#...#", "####.", "#.#..", "#..#.", "#...#"},
	}

	const cell, margin = 12, 60

	text := "SCANNER"
	img := image.NewGray(image.Rect(0, 0, margin*2+len(text)*6*cell, margin*2+7*cell))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)

	for i, r := range text {
		for y, row := range glyphs[r] {
			for x, c := range row {
				if c == '#' {
					x0, y0 := margin+(i*6+x)*cell, margin+y*cell
					draw.Draw(img, image.Rect(x0, y0, x0+cell, y0+cell), image.NewUniform(color.Black), image.Point{}, draw.Src)
				}
			}
		}
	}

	path := filepath.Join(dir, name)

	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestLanguagesAreNamedAndPackaged(t *testing.T) {
	if Name("deu") != "German" || Name("xyz") != "xyz" {
		t.Error("names")
	}

	if Package("spa") != "tesseract-ocr-spa" || Package("chi_sim") != "tesseract-ocr-chi-sim" {
		t.Error("packages")
	}
}
