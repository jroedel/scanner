package pdf_test

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jroedel/scanner/foundation/pdf"
)

// Every page here is invented: a plain sheet in one shade, never a document.

func page(t *testing.T, dir, name string, img image.Image) string {
	t.Helper()

	path := filepath.Join(dir, name)

	var b bytes.Buffer
	var err error
	if strings.HasSuffix(name, ".png") {
		err = png.Encode(&b, img)
	} else {
		err = jpeg.Encode(&b, img, &jpeg.Options{Quality: 80})
	}
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func grey(w, h int, shade uint8) image.Image {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = shade
	}

	return img
}

func colour(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: 200, G: 120, B: 40, A: 255})
		}
	}

	return img
}

var at = time.Date(2026, 12, 5, 14, 32, 0, 0, time.UTC)

// The PDF holds every page, in order, at its size on paper; each JPEG is the
// scanner's own bytes; and the cross-reference table points at each object.
func TestPagesBecomeOnePDF(t *testing.T) {
	dir := t.TempDir()

	pages := []pdf.Page{
		{Path: page(t, dir, "1.jpg", grey(255, 330, 230)), DPI: 30}, // US Letter at 30 dpi: 612 by 792
		{Path: page(t, dir, "2.jpg", colour(300, 300)), DPI: 100},   // 3 inches square: 216
		{Path: page(t, dir, "3.png", grey(60, 60, 128)), DPI: 0},    // unsaid: 300 dpi, 14.4
		{Path: page(t, dir, "4.png", colour(72, 36)), DPI: 72},      // 72 by 36 points
	}

	out := filepath.Join(dir, "scan.pdf")
	if err := pdf.WriteFile(out, pages, at); err != nil {
		t.Fatal(err)
	}

	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}

	s := string(b)

	if !strings.HasPrefix(s, "%PDF-1.4") || !strings.HasSuffix(s, "%%EOF\n") || !strings.Contains(s, "/Count 4") {
		t.Fatalf("not a PDF of four pages:\n%.300s", s)
	}

	boxes := regexp.MustCompile(`/MediaBox \[0 0 ([0-9.]+) ([0-9.]+)\]`).FindAllStringSubmatch(s, -1)
	want := [][2]string{{"612", "792"}, {"216", "216"}, {"14.4", "14.4"}, {"72", "36"}}
	if len(boxes) != 4 {
		t.Fatalf("%d pages", len(boxes))
	}

	for i, w := range want {
		if boxes[i][1] != w[0] || boxes[i][2] != w[1] {
			t.Errorf("page %d is %s by %s points, want %s by %s", i+1, boxes[i][1], boxes[i][2], w[0], w[1])
		}
	}

	// The JPEGs are in as they came, byte for byte; the grey one as grey.
	for _, p := range pages[:2] {
		jb, _ := os.ReadFile(p.Path)
		if !bytes.Contains(b, jb) {
			t.Errorf("%s isn't in the PDF as it was", filepath.Base(p.Path))
		}
	}

	if !strings.Contains(s, "/ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /DCTDecode") {
		t.Error("the grey JPEG isn't grey in the PDF")
	}

	// Each offset in the table is where its object starts.
	at := strings.LastIndex(s, "startxref\n")
	xref, _ := strconv.Atoi(strings.TrimSpace(strings.Split(s[at+len("startxref\n"):], "\n")[0]))
	rows := strings.Split(s[xref:], "\n")[3:] // "xref", "0 N", the free entry

	for id := 1; id < 4+3*4; id++ {
		off, _ := strconv.Atoi(rows[id-1][:10])
		if !strings.HasPrefix(s[off:], strconv.Itoa(id)+" 0 obj\n") {
			t.Fatalf("object %d isn't at %d", id, off)
		}
	}

	// And what PDF readers think of it, where they are installed.
	if qpdf, err := exec.LookPath("qpdf"); err == nil {
		if out, err := exec.Command(qpdf, "--check", out).CombinedOutput(); err != nil {
			t.Errorf("qpdf --check: %v\n%s", err, out)
		}
	}
}

func TestNothingIsWrittenForNoPagesOrABadOne(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "scan.pdf")

	if err := pdf.WriteFile(out, nil, at); err == nil {
		t.Fatal("a PDF of no pages")
	}

	bad := filepath.Join(dir, "bad.jpg")
	os.WriteFile(bad, []byte("not a picture"), 0o600)

	if err := pdf.WriteFile(out, []pdf.Page{{Path: bad, DPI: 300}}, at); err == nil || !strings.Contains(err.Error(), "page 1") {
		t.Fatalf("a page that isn't a picture: %v", err)
	}

	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("a failed PDF left %d files", len(entries)-1)
	}
}
