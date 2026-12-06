# 01 — Overview

Status: outline.

## What it is for

Getting paper into this computer without fuss. Today a scan means an app on
the printer's screen, a destination set up on the printer, or a scanning
program with a dozen settings. Scanner is one window with a few buttons:
load the feeder, press **Document**, and a searchable PDF appears in the
scans folder.

## Who uses it

The person at an Ubuntu computer in an office with network scanners: not
necessarily technical. Jeff sets it up and looks after it; Claude builds it.

## One scan, end to end (to write)

1. Paper in the scanner's feeder.
2. Scanner is open (it may have been open all day, doc 03), or opened from
   its icon.
3. **Document**: the default scanner, the feeder, both sides, grey, 300 dpi.
4. Pages come in one by one, with progress (doc 05).
5. Tesseract makes it searchable (doc 07); the PDF is saved as
   `2026-12-05 14.32 Scan.pdf` (naming to decide), and the page offers to
   open it or its folder.

## The test the first version must pass

To write: a multi-page document from the feeder becomes one searchable PDF
with one click, on a computer where Scanner was never set up beyond adding
the scanner it found.

## In the first version

eSCL scanners found on the network or added by address; Document and Image;
the person's own profiles; OCR when Tesseract is there; stay open or close
when idle; first-run install and icon; self-update.

## Out of the first version

See doc 11.

## Order of work

1. **The skeleton and push to deploy** (doc 09): a program that installs
   itself, shows a page, and updates itself, with the whole release pipeline
   working, so that every later PR reaches the computers within about 25
   minutes.
   Built from reconcile-checks v0.1.7; releases start once the signing key
   is made (doc 09, "Set up once, by a person").
2. Finding and adding scanners (doc 04).
3. A scan to an image (doc 05), against the fake eSCL server.
4. Profiles (doc 06).
5. PDF and OCR (doc 07).
6. Starting when paper is loaded (doc 05): agreed, opt-in per profile
   (Jeff, 5 Dec 2026).

## Open questions

1. Is "start when paper is loaded" in the first version?
2. ~~Several computers at the Shrine, or one?~~ **At most five** (Jeff,
   5 Dec 2026); doc 08 sizes the update check for them.
