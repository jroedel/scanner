// Package blank tells whether a scanned page has nothing on it: the back
// of a one-sided sheet scanned on both sides, or a sheet put in by mistake.
//
// The method is NAPS2's (github.com/cyanfish/naps2,
// NAPS2.Images/Bitwise/BlankDetectionImageOp.cs), the open-source scanning
// program whose "exclude blank pages" has been used for years: a pixel
// darker than a fixed grey is ink, a thin margin is ignored, and a page with
// too little ink is blank. Its grey is kept as it is, 179 of 255 (its
// default "white threshold" of 70%), because that is what makes it work:
// the other side's print showing through the paper, the paper's own tint
// and the scanner's noise are all lighter than that, and any pen or toner
// is darker.
//
// Two things differ, both towards keeping a page, because a blank page kept
// costs a page to scroll past and a page left out costs whatever was
// written on it, unseen.
//
//   - NAPS2 counts dark pixels, and calls a page blank under 0.15% of them
//     (its default coverage of 15%). On a letter page at 300 dpi that is
//     12,600 pixels, more than a line of printed text has: "Page 2", or a
//     signature alone on a back, would be left out. Here the dark pixels are
//     counted in cells about a thirtieth of an inch across, a cell being
//     inked when at least a stroke's worth of it is dark, and a page is
//     blank under a twentieth of NAPS2's figure in cells: about 7 of the
//     91,500 cells of a letter page. A speck of dust inks none, or one; one
//     printed letter inks about 15, a handwritten initial about 25, where
//     NAPS2's figure would be 137.
//   - NAPS2 ignores 1% at each edge. Here it is 3%, a quarter of an inch on
//     letter paper: a feeder shows its dark backing along an edge of a
//     sheet fed a little crooked, and the shadow of a sheet's leading edge,
//     wider than 1%. Nothing is printed that close to an edge; what a
//     person writes there alone is lost, and that was judged rarer than
//     the shadow.
//
// The cells are sized from the page's width, not from its resolution: an
// image is judged the same whatever dpi it says, or doesn't.
package blank

import (
	"image"
	"image/color"
	"os"

	// The formats a scanner sends (eSCL's image/jpeg and image/png).
	_ "image/jpeg"
	_ "image/png"
)

const (
	// dark is the grey below which a pixel is ink: NAPS2's default white
	// threshold, 70% of 1 to 255.
	dark = 179

	// margin is the fraction of each edge ignored.
	margin = 0.03

	// across is how many cells span the page's width: on letter paper,
	// about 30 to the inch.
	across = 256

	// blankBelow is how few cells, as a fraction of those looked at, a
	// blank page has inked: 0.0075%, a twentieth of NAPS2's 0.15%. About 7
	// cells on letter paper; one printed letter inks about 15.
	blankBelow = 0.000075
)

// Look is what a page was seen to have.
type Look struct {
	Inked int  // cells with ink in them
	Cells int  // cells looked at, the margin left out
	Blank bool // too few inked to be anything
}

// File decodes the picture at path and looks at it.
func File(path string) (Look, error) {
	f, err := os.Open(path)
	if err != nil {
		return Look{}, err
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return Look{}, err
	}

	return Image(img), nil
}

// Image looks at a picture already decoded.
func Image(img image.Image) Look {
	b := img.Bounds()
	luma := lumaOf(img)

	cell := max(2, b.Dx()/across)

	x0 := b.Min.X + int(float64(b.Dx())*margin)
	y0 := b.Min.Y + int(float64(b.Dy())*margin)
	x1 := b.Max.X - int(float64(b.Dx())*margin)
	y1 := b.Max.Y - int(float64(b.Dy())*margin)

	var look Look

	look.Inked, look.Cells = count(luma, cell, x0, y0, x1, y1)

	// A picture too small to have a cell has nothing to judge, and is
	// kept.
	look.Blank = look.Cells > 0 && float64(look.Inked) < float64(look.Cells)*blankBelow

	return look
}

// count is the cells of the area that have ink in them, and how many were
// looked at.
func count(luma func(x, y int) uint8, cell, x0, y0, x1, y1 int) (inked, cells int) {
	for cy := y0; cy+cell <= y1; cy += cell {
		for cx := x0; cx+cell <= x1; cx += cell {
			cells++

			// A stroke's worth: a line one pixel wide across the cell. A
			// speck smaller than that, or the lone dark pixel of a JPEG's
			// noise, doesn't ink it.
			n := 0
			for y := cy; y < cy+cell && n < cell; y++ {
				for x := cx; x < cx+cell; x++ {
					if luma(x, y) < dark {
						n++
					}
				}
			}

			if n >= cell {
				inked++
			}
		}
	}

	return inked, cells
}

// edge is the fraction of the width, and of the bottom, InkBelow ignores: a
// third of what Image does, because a legal sheet's last line, a page
// number, is printed closer to the edge than the shadow of a feeder is wide,
// and a page wrongly kept long costs white space where one wrongly cut costs
// writing.
const edge = 0.01

// InkBelow is how many cells have ink in them in the part of the picture
// from row y down, the edges aside: not a verdict, a count, for a caller
// that must not lose anything printed there (cutting a letter page from a
// legal-length scan). Any ink at all means something may be written there:
// there is no allowance for dust, because the caller's mistake in that
// direction is a longer page, not a lost word.
func InkBelow(img image.Image, y int) int {
	b := img.Bounds()
	luma := lumaOf(img)

	cell := max(2, b.Dx()/across)

	inked, _ := count(luma, cell,
		b.Min.X+int(float64(b.Dx())*edge), max(b.Min.Y+y, b.Min.Y),
		b.Max.X-int(float64(b.Dx())*edge), b.Max.Y-int(float64(b.Dy())*edge))

	return inked
}

// lumaOf reads a pixel's grey. A scanner's JPEG decodes as YCbCr (colour)
// or Gray (grey), whose Y is the grey itself, so neither is converted; the
// rest (PNG's, black and white) through the colour model, slower and rare.
func lumaOf(img image.Image) func(x, y int) uint8 {
	switch m := img.(type) {
	case *image.Gray:
		return func(x, y int) uint8 { return m.Pix[m.PixOffset(x, y)] }
	case *image.YCbCr:
		return func(x, y int) uint8 { return m.Y[m.YOffset(x, y)] }
	}

	return func(x, y int) uint8 { return color.GrayModel.Convert(img.At(x, y)).(color.Gray).Y }
}
