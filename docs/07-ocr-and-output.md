# 07 — OCR and output

Status: outline.

## Tesseract

Found at start and on the Settings page: `tesseract --version` and
`tesseract --list-langs`. When missing, Settings says so with the line to
install it (`sudo apt install tesseract-ocr`, plus a language pack such as
`tesseract-ocr-spa`), and OCR'd profiles make a plain PDF meanwhile, saying
why. Scanner never installs packages itself.

## The searchable PDF

Each page through `tesseract <page> <out> -l <langs> pdf`, which makes a
PDF with the image and an invisible text layer; the pages are joined in
order into one PDF. Without OCR, the pages are put into a PDF directly.
Run in the background; the page shows "Making it searchable…".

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

Built so far (milestones 3 and 4): one folder for every scan, `scans` in the
config, Scans in the documents folder by default (`~/Documents/Scans` on an
English desktop, `~/Dokumente/Scans` on a German one, as `user-dirs.dirs`
names it), made at the first scan. The names as above, with the pages kept
as JPEG until the PDF arrives: `2026-12-05 14.32 Document-1.jpg`. Open and
Show in folder on the scan's page and in the Scan page's last scans; Show in
folder selects the files in the file manager. A profile may name a folder
of its own (doc 06), used instead of the scans folder.

## Open questions

1. OCR languages: English only by default, or English and Spanish?
2. Rename a scan from the Scan page right after scanning?
3. Keep the page images after making the PDF, or not?
