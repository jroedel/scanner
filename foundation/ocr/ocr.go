// Package ocr makes a searchable PDF from page images with Tesseract
// (docs/07-ocr-and-output.md): each page's picture, with the words Tesseract
// read laid invisibly over it, so that the PDF can be searched and its text
// copied.
//
// Tesseract is a program the person may have installed, run as a process,
// never linked: the program stays pure Go, and installing Tesseract is the
// person's choice (`sudo apt install tesseract-ocr`), never this program's
// (docs/07, "Tesseract"). Find says whether it is there, which version, and
// which languages it can read.
//
// All the pages go to one run of Tesseract, given a list of the files, which
// writes one PDF of them all: nothing has to join PDFs afterwards. A JPEG
// page goes into Tesseract's PDF as it is, as foundation/pdf does without
// it.
//
// The resolution is given, not left to Tesseract to find: a scanner's JPEG
// often says none, and Tesseract then assumes 70 dpi, which reads small
// print badly and makes every page four times too big.
//
// This is a foundation leaf: it knows Tesseract, not scans.
package ocr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// ErrNotInstalled is no tesseract on this computer.
var ErrNotInstalled = errors.New("Tesseract isn't installed")

// Tesseract is the program, as found.
type Tesseract struct {
	Path      string
	Version   string   // "5.5.0"
	Languages []string // the language packs installed: "eng", "spa"; never "osd"
}

// Find looks for tesseract on the PATH and asks it its version and
// languages.
func Find(ctx context.Context) (Tesseract, error) {
	path, err := exec.LookPath("tesseract")
	if err != nil {
		return Tesseract{}, ErrNotInstalled
	}

	t := Tesseract{Path: path}

	out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
	if err != nil {
		return t, fmt.Errorf("Tesseract didn't say its version: %w", err)
	}

	// "tesseract 5.5.0\n leptonica-1.86.0\n …"
	if first, _, _ := strings.Cut(string(out), "\n"); strings.HasPrefix(first, "tesseract ") {
		t.Version = strings.TrimSpace(strings.TrimPrefix(first, "tesseract "))
	}

	out, err = exec.CommandContext(ctx, path, "--list-langs").CombinedOutput()
	if err != nil {
		return t, fmt.Errorf("Tesseract didn't list its languages: %w", err)
	}

	t.Languages = languages(string(out))

	return t, nil
}

// languages reads --list-langs: a heading, then a language a line. osd is
// the script and orientation pack, not a language to read.
func languages(out string) []string {
	var langs []string

	for line := range strings.Lines(out) {
		l := strings.TrimSpace(line)
		if l == "" || strings.Contains(l, " ") || l == "osd" {
			continue
		}

		langs = append(langs, l)
	}

	slices.Sort(langs)

	return langs
}

// Has reports whether the language pack lang is installed.
func (t Tesseract) Has(lang string) bool { return slices.Contains(t.Languages, lang) }

// PDF writes a searchable PDF of the pages, in order, to out, reading them
// in the languages langs (Tesseract's codes, "eng", "spa"), scanned at dpi.
// out is written whole or not at all.
func (t Tesseract) PDF(ctx context.Context, pages []string, langs []string, dpi int, out string) error {
	if len(pages) == 0 {
		return errors.New("there are no pages to read")
	}

	if len(langs) == 0 {
		return errors.New("no language to read the pages in")
	}

	work, err := os.MkdirTemp(filepath.Dir(out), ".ocr-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	list := filepath.Join(work, "pages.txt")
	if err := os.WriteFile(list, []byte(strings.Join(pages, "\n")+"\n"), 0o600); err != nil {
		return err
	}

	base := filepath.Join(work, "out") // Tesseract adds ".pdf"

	args := []string{list, base, "-l", strings.Join(langs, "+"), "--dpi", strconv.Itoa(dpi), "pdf"}
	cmd := exec.CommandContext(ctx, t.Path, args...)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		return fmt.Errorf("Tesseract couldn't read the pages: %s", said(stderr.String(), err))
	}

	return os.Rename(base+".pdf", out)
}

// said is what Tesseract wrote when it failed, its last lines, which say
// why; or the exit status when it wrote nothing.
func said(stderr string, err error) string {
	var lines []string
	for line := range strings.Lines(stderr) {
		if l := strings.TrimSpace(line); l != "" {
			lines = append(lines, l)
		}
	}

	if len(lines) == 0 {
		return err.Error()
	}

	return strings.Join(lines[max(0, len(lines)-3):], " ")
}

// names are the languages a person here is likely to install, by
// Tesseract's code, as a person says them.
var names = map[string]string{
	"eng": "English", "spa": "Spanish", "deu": "German", "fra": "French",
	"ita": "Italian", "por": "Portuguese", "nld": "Dutch", "pol": "Polish",
	"lat": "Latin", "chi_sim": "Chinese (simplified)", "chi_tra": "Chinese (traditional)",
	"jpn": "Japanese", "kor": "Korean", "rus": "Russian", "ukr": "Ukrainian",
	"vie": "Vietnamese", "tgl": "Tagalog",
}

// Name is a language's name, or its code for one not listed.
func Name(code string) string {
	if n, ok := names[code]; ok {
		return n
	}

	return code
}

// Package is the Ubuntu package with a language's data: tesseract-ocr-spa,
// tesseract-ocr-chi-sim.
func Package(code string) string {
	return "tesseract-ocr-" + strings.ReplaceAll(code, "_", "-")
}
