package escl

// A scan job (docs/05-scanning.md, "One scan as an eSCL job"):
//
//	POST   …/eSCL/ScanJobs                  the settings; 201 Created, Location: the job
//	GET    <job>/NextDocument               one page; 404 when there are no more
//	DELETE <job>                            cancel
//
// This file is the only one here that changes anything on a scanner: it is
// what scans whatever lies on the glass or in the feeder. It is called only
// from a person's own click on a page (CLAUDE.md, section 6), and its tests
// run against escltest, never a real scanner.
//
// The settings are written as sane-airscan writes them, which is the shape
// the most scanners have been seen to accept: pwg:Version 2.0, the region
// in 300ths of an inch, InputSource, ColorMode, DocumentFormat (and
// DocumentFormatExt when the scanner lists it), X and YResolution, and
// Duplex for the feeder only.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// InputSource is where the paper is.
type InputSource string

const (
	Platen InputSource = "Platen" // the glass
	Feeder InputSource = "Feeder" // the document feeder
)

// Settings is what to scan, and how. Every value should be one the
// scanner's capabilities offer for that source; choosing them is the
// caller's (a profile is not this package's idea).
type Settings struct {
	Source InputSource
	Duplex bool // both sides; the feeder only

	ColorMode  string // as the scanner names it: BlackAndWhite1, Grayscale8, RGB24
	Resolution int    // dots per inch, the same across and down
	Format     string // the MIME type pages are sent as: image/jpeg
	FormatExt  bool   // name the format in DocumentFormatExt too (Source.FormatExt)

	// Intent is a hint to the scanner's own processing: Document, Photo,
	// TextAndGraphic. Empty leaves it out.
	Intent string

	// Width and Height are the area to scan, in 300ths of an inch: the
	// source's MaxWidth and MaxHeight for the whole of it.
	Width, Height int
}

// Job is a scan job the scanner accepted.
type Job struct {
	Scanner Scanner

	// Path is the job's path on the scanner, from its Location:
	// /eSCL/ScanJobs/1a2b. Only the path is kept; the host is the
	// scanner's own (send).
	Path string
}

// maxPage bounds one page. A page at 600 dpi in colour, as JPEG, is tens of
// megabytes; half a gigabyte is room for any page and still a bound on a
// scanner that sends without end.
const maxPage = 512 << 20

// pageTries is how many times NextPage asks while the scanner answers 503,
// "not ready yet": a page from the feeder can take several seconds to come,
// and a scanner waking up longer. sane-airscan asks 30 times, a second
// apart, for the same reason.
const pageTries = 30

// ErrNoMorePages is NextPage's answer when the job has given every page it
// will.
var ErrNoMorePages = errors.New("the scanner has no more pages")

// Start asks the scanner to scan. Over HTTPS it needs the pin. The scanner
// may be busy (Busy: someone at its panel, or another computer's job), or
// refuse the settings (Refused).
func (c *Client) Start(ctx context.Context, s Scanner, set Settings) (Job, error) {
	resp, _, err := c.send(ctx, s, http.MethodPost, "ScanJobs", settingsXML(set), true)
	if err != nil {
		return Job{}, err
	}
	defer resp.Body.Close()
	// The body says nothing the status doesn't; read so the connection
	// ends cleanly, and let it go.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponse))

	switch resp.StatusCode {
	case http.StatusCreated:
	case http.StatusConflict, http.StatusServiceUnavailable:
		return Job{}, Busy{URL: s.URL}
	default:
		return Job{}, Refused{URL: s.URL, Status: resp.Status}
	}

	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || strings.Trim(loc.Path, "/") == "" {
		return Job{}, NotESCL{URL: s.URL, Reason: "it accepted the scan without saying where to collect it"}
	}

	return Job{Scanner: s, Path: "/" + strings.Trim(loc.Path, "/")}, nil
}

// NextPage writes the job's next page to w and returns its MIME type. It
// returns ErrNoMorePages when the job has given every page: after the one
// page from the glass, or the last sheet from the feeder.
//
// While the scanner answers 503 ("not ready yet") it asks again, a second
// apart, up to pageTries times. A page that fails half way has written part
// of itself to w; the caller writes to a temporary file for that reason.
func (c *Client) NextPage(ctx context.Context, j Job, w io.Writer) (string, error) {
	wait := c.Wait
	if wait <= 0 {
		wait = time.Second
	}

	for try := 1; ; try++ {
		resp, _, err := c.send(ctx, j.Scanner, http.MethodGet, j.Path+"/NextDocument", nil, true)
		if err != nil {
			return "", err
		}

		switch resp.StatusCode {
		case http.StatusOK:
			defer resp.Body.Close()

			n, err := io.Copy(w, io.LimitReader(resp.Body, maxPage+1))
			if err != nil {
				return "", Unreachable{URL: j.Scanner.URL, Err: err}
			}

			if n > maxPage {
				return "", NotESCL{URL: j.Scanner.URL, Reason: "it sent a page far larger than a page can be"}
			}

			return strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]), nil

		case http.StatusNotFound, http.StatusGone:
			resp.Body.Close()
			return "", ErrNoMorePages

		case http.StatusServiceUnavailable:
			resp.Body.Close()

			if try >= pageTries {
				return "", Busy{URL: j.Scanner.URL}
			}

			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(wait):
			}

		default:
			resp.Body.Close()
			return "", Refused{URL: j.Scanner.URL, Status: resp.Status}
		}
	}
}

// Cancel asks the scanner to stop the job and keep nothing. A job the
// scanner has already forgotten is cancelled as far as anyone can tell.
func (c *Client) Cancel(ctx context.Context, j Job) error {
	resp, _, err := c.send(ctx, j.Scanner, http.MethodDelete, j.Path, nil, true)
	if err != nil {
		return err
	}
	resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound, http.StatusGone:
		return nil
	default:
		return Refused{URL: j.Scanner.URL, Status: resp.Status}
	}
}

// settingsXML is the job's settings as eSCL's ScanSettings.
func settingsXML(set Settings) []byte {
	var b strings.Builder

	el := func(name, value string) {
		fmt.Fprintf(&b, "<%s>%s</%s>\n", name, esc(value), name)
	}

	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<scan:ScanSettings xmlns:scan="http://schemas.hp.com/imaging/escl/2011/05/03" xmlns:pwg="http://www.pwg.org/schemas/2010/12/sm">` + "\n")
	el("pwg:Version", "2.0")

	if set.Intent != "" {
		el("scan:Intent", set.Intent)
	}

	b.WriteString("<pwg:ScanRegions><pwg:ScanRegion>\n")
	el("pwg:ContentRegionUnits", "escl:ThreeHundredthsOfInches")
	el("pwg:XOffset", "0")
	el("pwg:YOffset", "0")
	el("pwg:Width", strconv.Itoa(set.Width))
	el("pwg:Height", strconv.Itoa(set.Height))
	b.WriteString("</pwg:ScanRegion></pwg:ScanRegions>\n")

	el("pwg:InputSource", string(set.Source))
	el("scan:ColorMode", set.ColorMode)
	el("pwg:DocumentFormat", set.Format)

	if set.FormatExt {
		el("scan:DocumentFormatExt", set.Format)
	}

	el("scan:XResolution", strconv.Itoa(set.Resolution))
	el("scan:YResolution", strconv.Itoa(set.Resolution))

	// Duplex is the feeder's alone; some scanners refuse the job when it
	// is sent for the glass, even as false.
	if set.Source == Feeder {
		el("scan:Duplex", strconv.FormatBool(set.Duplex))
	}

	b.WriteString("</scan:ScanSettings>\n")

	return []byte(b.String())
}

// esc escapes a value for XML text. The values come from the scanner's own
// capabilities, which are not this program's to trust.
func esc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(s)
}
