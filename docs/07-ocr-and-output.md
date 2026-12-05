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

An image profile saves one file per page (`…-1.png`, `…-2.png`).

## Folders and names

- The scans folder: `~/Documents/Scans` by default, settable per profile.
- Names: a date and time and the profile, e.g. `2026-12-05 14.32 Document.pdf`.
  Never overwrite: a second scan in the same minute gets ` (2)`.
- After a scan: **Open** and **Show in folder** on the Scan page.

## Open questions

1. OCR languages: English only by default, or English and Spanish?
2. Rename a scan from the Scan page right after scanning?
3. Keep the page images after making the PDF, or not?
