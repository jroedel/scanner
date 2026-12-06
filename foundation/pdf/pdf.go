// Package pdf puts page images into one PDF, a page each, at their real size
// (docs/07-ocr-and-output.md, "The searchable PDF": "Without OCR, the pages
// are put into a PDF directly").
//
// A JPEG goes in as it is: PDF reads JPEG itself (the DCTDecode filter), so
// the scanner's own bytes are the page, with nothing lost to decoding and
// encoding again, and the PDF is barely bigger than the pictures. A PNG,
// which PDF can't read as a file, is decoded and its pixels stored
// compressed (FlateDecode), losslessly.
//
// Written here rather than with a PDF library: a PDF of whole-page pictures
// is a catalogue, a page tree, and per page an image and the one line that
// draws it, which is less code than any library's setup, and keeps the
// program pure Go with nothing to vet (.claude/skills/writing-go). A PDF
// with text on the pages, the searchable one, is Tesseract's to write
// (foundation/ocr).
//
// This is a foundation leaf: it knows images and PDF, not scans.
package pdf

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg" // DecodeConfig reads a JPEG's size and colours
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Page is one page: its image, and the resolution it was scanned at, which
// gives its size on paper.
type Page struct {
	Path string
	DPI  int
}

// Write writes the PDF of pages to w, in order.
func Write(w io.Writer, pages []Page, made time.Time) error {
	if len(pages) == 0 {
		return errors.New("there are no pages to put in a PDF")
	}

	pw := &writer{w: bufio.NewWriterSize(w, 1<<16)}

	// Objects: 1 the catalogue, 2 the page tree, 3 the information, then
	// three per page: the page, its picture, its drawing.
	const first = 4

	pw.printf("%%PDF-1.4\n%%\xe2\xe3\xcf\xd3\n")

	pw.object(1, "<< /Type /Catalog /Pages 2 0 R >>")

	kids := new(bytes.Buffer)
	for i := range pages {
		fmt.Fprintf(kids, "%d 0 R ", first+3*i)
	}

	pw.object(2, fmt.Sprintf("<< /Type /Pages /Count %d /Kids [ %s] >>", len(pages), kids))
	pw.object(3, fmt.Sprintf("<< /Producer (Scanner) /CreationDate (D:%s) >>", made.UTC().Format("20060102150405Z")))

	for i, p := range pages {
		page, img, draw := first+3*i, first+3*i+1, first+3*i+2

		if err := pw.picture(img, p); err != nil {
			return fmt.Errorf("page %d: %w", i+1, err)
		}

		width, height := pw.size(p)

		pw.object(page, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %s %s] "+
			"/Resources << /XObject << /Im0 %d 0 R >> >> /Contents %d 0 R >>", num(width), num(height), img, draw))

		drawing := fmt.Sprintf("q %s 0 0 %s 0 0 cm /Im0 Do Q", num(width), num(height))
		pw.object(draw, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(drawing), drawing))
	}

	pw.trailer(first + 3*len(pages))

	if pw.err != nil {
		return pw.err
	}

	return pw.w.Flush()
}

// WriteFile writes the PDF to path, whole or not at all: a temporary file
// beside it, renamed over it once written.
func WriteFile(path string, pages []Page, made time.Time) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".pdf-*.part")
	if err != nil {
		return err
	}

	tmp := f.Name()
	defer os.Remove(tmp) // gone once renamed; left only by a failure

	if err := Write(f, pages, made); err != nil {
		f.Close()
		return err
	}

	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}

	if err := f.Close(); err != nil {
		return err
	}

	return os.Rename(tmp, path)
}

// --- the writing --------------------------------------------------------------------

// writer counts what it writes, since the cross-reference table at the end
// names each object by where it starts; and keeps the first error.
type writer struct {
	w       *bufio.Writer
	n       int64
	offsets map[int]int64

	// sizes is each picture's size in pixels, by its page's Path, for size.
	sizes map[string][2]int

	err error
}

func (pw *writer) Write(b []byte) (int, error) {
	if pw.err != nil {
		return 0, pw.err
	}

	n, err := pw.w.Write(b)
	pw.n += int64(n)
	pw.err = err

	return n, err
}

func (pw *writer) printf(format string, args ...any) { fmt.Fprintf(pw, format, args...) }

func (pw *writer) start(id int) {
	if pw.offsets == nil {
		pw.offsets = map[int]int64{}
	}

	pw.offsets[id] = pw.n
	pw.printf("%d 0 obj\n", id)
}

func (pw *writer) object(id int, body string) {
	pw.start(id)
	pw.printf("%s\nendobj\n", body)
}

// picture writes a page's image as an XObject: a JPEG as it is, a PNG
// decoded and compressed.
func (pw *writer) picture(id int, p Page) error {
	f, err := os.Open(p.Path)
	if err != nil {
		return err
	}
	defer f.Close()

	cfg, format, err := image.DecodeConfig(f)
	if err != nil {
		return fmt.Errorf("the page isn't a picture this can read: %w", err)
	}

	if pw.sizes == nil {
		pw.sizes = map[string][2]int{}
	}

	pw.sizes[p.Path] = [2]int{cfg.Width, cfg.Height}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}

	switch format {
	case "jpeg":
		space, decode := "/DeviceRGB", ""

		switch cfg.ColorModel {
		case color.GrayModel:
			space = "/DeviceGray"
		case color.CMYKModel:
			// Go reads every four-channel JPEG as Adobe's inverted CMYK,
			// which PDF draws inverted unless told.
			space, decode = "/DeviceCMYK", " /Decode [1 0 1 0 1 0 1 0]"
		}

		st, err := f.Stat()
		if err != nil {
			return err
		}

		pw.start(id)
		pw.printf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace %s /BitsPerComponent 8%s "+
			"/Filter /DCTDecode /Length %d >>\nstream\n", cfg.Width, cfg.Height, space, decode, st.Size())

		if _, err := io.Copy(pw, f); err != nil {
			return err
		}

		pw.printf("\nendstream\nendobj\n")

		return pw.err

	case "png":
		img, err := png.Decode(f)
		if err != nil {
			return err
		}

		space, pixels := raw(img)

		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		zw.Write(pixels)
		zw.Close()

		pw.start(id)
		pw.printf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace %s /BitsPerComponent 8 "+
			"/Filter /FlateDecode /Length %d >>\nstream\n", cfg.Width, cfg.Height, space, z.Len())
		pw.Write(z.Bytes())
		pw.printf("\nendstream\nendobj\n")

		return pw.err
	}

	return fmt.Errorf("the page is %s, which can't go in a PDF yet", format)
}

// raw is an image's pixels, row by row: one byte each for grey, three for
// colour. A grey scan stays grey, a third of the size.
func raw(img image.Image) (string, []byte) {
	b := img.Bounds()

	if g, ok := img.(*image.Gray); ok {
		out := make([]byte, 0, b.Dx()*b.Dy())
		for y := b.Min.Y; y < b.Max.Y; y++ {
			i := g.PixOffset(b.Min.X, y)
			out = append(out, g.Pix[i:i+b.Dx()]...)
		}

		return "/DeviceGray", out
	}

	out := make([]byte, 0, 3*b.Dx()*b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			out = append(out, byte(r>>8), byte(g>>8), byte(bl>>8))
		}
	}

	return "/DeviceRGB", out
}

// size is a page's size in points, from its pixels and resolution: a 300
// dpi scan of US Letter, 2550 by 3300 pixels, is 612 by 792 points.
func (pw *writer) size(p Page) (float64, float64) {
	px := pw.sizes[p.Path]

	dpi := float64(p.DPI)
	if dpi <= 0 {
		dpi = 300 // a resolution unsaid: the usual one for paper
	}

	return float64(px[0]) * 72 / dpi, float64(px[1]) * 72 / dpi
}

func (pw *writer) trailer(objects int) {
	xref := pw.n

	pw.printf("xref\n0 %d\n0000000000 65535 f \n", objects)
	for id := 1; id < objects; id++ {
		pw.printf("%010d 00000 n \n", pw.offsets[id])
	}

	pw.printf("trailer\n<< /Size %d /Root 1 0 R /Info 3 0 R >>\nstartxref\n%d\n%%%%EOF\n", objects, xref)
}

// num is a number as PDF writes one: no exponent, no trailing zeros.
func num(f float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.3f", f), "0"), ".")
}
