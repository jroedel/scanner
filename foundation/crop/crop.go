// Package crop cuts the bottom off a scanned page.
//
// A scanner asked for more than the sheet hands back all of it: a letter
// sheet scanned as 14 inches comes with 3 inches of white (docs/05, "Paper
// size"). Which pages to cut, and where, is the caller's; this only cuts.
//
// A JPEG is decoded and encoded again, at a quality high enough (95) that it
// isn't seen: Go's library has no lossless crop, which only whole blocks of
// 16 pixels could have, and which would cut where a block ends and not where
// the caller said. A page that isn't cut isn't touched.
package crop

import (
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
)

// quality is the JPEG quality a cut page is written at.
const quality = 95

// Bottom is a function from a decoded page to the number of rows to keep,
// from the top; zero, or any number at or beyond the page's height, keeps the
// page as it is.
type Bottom func(img image.Image) (rows int)

// File decodes the picture at path, asks keep how many rows to keep, and, if
// that is fewer than it has, writes it back with only those. It returns
// whether it did, and the page's height before.
func File(path string, keep Bottom) (cut bool, height int, err error) {
	f, err := os.Open(path)
	if err != nil {
		return false, 0, err
	}

	img, format, err := image.Decode(f)
	f.Close()

	if err != nil {
		return false, 0, err
	}

	b := img.Bounds()
	height = b.Dy()

	rows := keep(img)
	if rows <= 0 || rows >= height {
		return false, height, nil
	}

	sub, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return false, height, nil
	}

	out, err := os.CreateTemp(filepath.Dir(path), ".cropping-*.part")
	if err != nil {
		return false, height, err
	}

	defer os.Remove(out.Name())

	cropped := sub.SubImage(image.Rect(b.Min.X, b.Min.Y, b.Max.X, b.Min.Y+rows))

	switch format {
	case "png":
		err = png.Encode(out, cropped)
	default:
		err = jpeg.Encode(out, cropped, &jpeg.Options{Quality: quality})
	}

	if cerr := out.Close(); err == nil {
		err = cerr
	}

	if err != nil {
		return false, height, err
	}

	return true, height, os.Rename(out.Name(), path)
}
