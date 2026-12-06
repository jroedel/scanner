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
