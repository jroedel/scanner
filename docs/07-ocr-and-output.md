# 07 — OCR and output

Status: outline.

## Tesseract

Found at start and on the Settings page: `tesseract --version` and
`tesseract --list-langs`. When missing, Settings says so with the line to
install it (`sudo apt install tesseract-ocr`, plus a language pack such as
`tesseract-ocr-spa`), and OCR'd profiles make a plain PDF meanwhile, saying
why. Scanner never installs packages itself.

## The searchable PDF

All the pages through one run of `tesseract <list of pages> <out> -l
<langs> --dpi <resolution> pdf`, which makes one PDF of them in order, each
page's image with an invisible text layer: nothing has to join PDFs
afterwards. The resolution is given because a scanner's JPEG often says
none, and Tesseract would assume 70 dpi. Without OCR, the pages are put into
a PDF directly, each JPEG as the scanner sent it (`foundation/pdf`). Run in
the background; the page shows "Making it searchable…". Once the PDF is
written, the page images are deleted: a Document scan is one PDF (Jeff, 5
Dec 2026).

The languages read by default: **English, Spanish and German**,
`eng+spa+deu` (Jeff, 5 Dec 2026). A pack not installed is left out and the
scan says so; Settings gives the line to install it
(`sudo apt install tesseract-ocr-spa tesseract-ocr-deu`).

## Blank pages

A profile may **leave out blank pages** (Jeff, 5 Dec 2026): the empty backs
of one-sided sheets in a two-sided scan, mostly. Off unless chosen, in both
preloaded profiles too, because a page left out is a page nobody sees
again. The pages are looked at once they have all come, before the PDF is
made or Tesseract reads them; the page says "Looking for blank pages…".

How a page is judged is NAPS2's method (the open-source scanning program,
whose "exclude blank pages" has been used for years), in
`foundation/blank`: a pixel darker than 179 of 255 is ink, the edges are
ignored, and a page with too little ink is blank. The grey is NAPS2's, and
is what makes it work: the other side's print showing through, the paper's
tint and the scanner's noise are lighter, and pen, pencil and toner darker.
Two changes, both towards keeping a page:

- NAPS2 calls a page blank under 0.15% of its pixels dark, which on a
  letter page at 300 dpi is more than a short line of print: "Page 2", or a
  signature alone on a back, would go. Here the ink is counted in cells a
  thirtieth of an inch across, so that a speck of dust counts for nothing,
  and the page is blank under about 7 inked cells of 91,500. One printed
  letter inks about 15; a handwritten initial about 25.
- NAPS2 ignores 1% at each edge; here 3%, a quarter of an inch, for the
  feeder's dark backing along a sheet fed crooked, and the shadow of its
  leading edge.

Checked against NAPS2's own sample pages (two blank backs with specks,
hairs and a dark edge, and a sheet with four lines of small print over
heavy show-through): no cell inked on either blank, 516 on the other.

A page that can't be looked at is kept. When every page looks blank, all
are kept and the scan says so: that is more likely paper in the wrong way
up than a stack of empty sheets (from one side, it says to turn the paper
over). Otherwise the scan says which pages were left out, by their number
as scanned: "Pages 2 and 4 were blank, and were left out." The rest keep
their order and are numbered without gaps.

## Images

An image profile saves one file per page (`…-1.jpg`, `…-2.jpg`), as the
scanner sent it: JPEG, not PNG (Jeff, 5 Dec 2026). Scanners send JPEG, so a
PNG would be the same picture re-encoded at about ten times the size. PNG
stays a choice in a profile, kept as it comes from a scanner that sends it.

## Folders and names

- The scans folder: `~/Documents/Scans` by default; a profile may name its
  own.
- Names: a date and time and the profile, e.g. `2026-12-05 14.32 Document.pdf`.
  Never overwrite: a second scan in the same minute gets ` (2)`.
- After a scan: **Open** and **Show in folder** on the Scan page.

Built so far (milestones 3 to 5): one folder for every scan, `scans` in the
config, Scans in the documents folder by default (`~/Documents/Scans` on an
English desktop, `~/Dokumente/Scans` on a German one, as `user-dirs.dirs`
names it), made at the first scan. The names as above: one PDF,
`2026-12-05 14.32 Document.pdf`, or a picture a page,
`2026-12-05 14.32 Image.jpg`. A PDF that couldn't be read (Tesseract
missing, a language pack missing, Tesseract failing) is still made, without
text, and the scan says why; Settings shows Tesseract's version, the
languages it reads, and the line to install what is missing. A jam keeps
the pages that came as the profile makes them. Open and
Show in folder on the scan's page and in the Scan page's last scans; Show in
folder selects the files in the file manager. A profile may name a folder
of its own (doc 06), used instead of the scans folder.

## Open questions

1. ~~OCR languages: English only by default, or English and Spanish?~~
   **English, Spanish and German** (Jeff, 5 Dec 2026).
2. Rename a scan from the Scan page right after scanning? **Later** (Jeff,
   5 Dec 2026).
3. ~~Keep the page images after making the PDF, or not?~~ **Not**: just the
   PDF (Jeff, 5 Dec 2026).
