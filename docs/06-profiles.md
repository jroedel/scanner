# 06 — Profiles

Status: outline.

A profile is a button: everything about a scan, so that scanning is one
click.

## What a profile holds (to write)

- Name, and its place on the Scan page.
- Scanner (the default, or a named one).
- Source: glass, feeder, feeder both sides.
- Colour: colour, grey, black and white.
- Resolution (DPI).
- Paper size: letter-or-longer (the default), letter, A4, legal, or the
  largest the scanner scans (doc 05, "Paper size").
- OCR: on or off, and the language(s) (doc 07).
- Output: PDF, or an image format (PNG, JPEG).
- Folder and file name pattern (doc 07).
- Start when paper is loaded (doc 05), if agreed.
- Leave out blank pages (doc 07, "Blank pages"): off unless chosen.

## The two preloaded (Jeff, 5 Dec 2026)

| | Document | Image |
|---|---|---|
| Source | feeder, both sides | glass |
| Colour | grey | colour |
| Resolution | 300 dpi | 600 dpi |
| OCR | on, if Tesseract is installed | off |
| Output | PDF | JPEG (Jeff, 5 Dec 2026; doc 07, "Images") |
| Blank pages | kept | kept |

Their settings can be changed ("set the defaults"); they can't be deleted,
and **Reset to defaults** puts them back.

Both can be renamed, and hidden from the Scan page (Jeff, 5 Dec 2026):
hidden isn't deleted, and Reset to defaults shows it again.

## The person's own

**New profile** (starting from a copy of one), edit, rename, reorder,
delete. Which profile is the default (the first button).

## Built so far

Kept in the config file as `[[profile]]` tables (`config.example.toml`), in
the order of the buttons; the first shown is the default, so reordering is
choosing it. A preloaded profile missing from the file is there with its
default values. Each holds its name, its scanner (or the default), source,
colour, resolution, its folder (or the scans folder), and whether it is
hidden; and what it makes (a searchable PDF, a PDF, or a picture a page)
and the languages a searchable PDF is read in; and whether it starts by
itself when paper is put in the feeder (doc 05), one per scanner; and
whether it leaves out blank pages (doc 07). A profile written before
outputs existed keeps making pictures, except Document, which becomes the
searchable PDF it was meant to be. A file name pattern and "start when paper is loaded" wait for
those to be decided (doc 07, doc 05).

The Scan page's buttons are the profiles shown, each saying what it scans,
on which scanner and into which folder. The Profiles page changes them: edit
(name, scanner, paper, colour, resolution, folder), move up and down, hide
and show, new from this, delete (asked twice), and reset to defaults.

## The scan form (Jeff, 11 Dec 2026)

A profile is what fills the scan form: pressing its button opens the form
with its settings, and the Scan button is on the form (doc 03). A **Manual
scan** tile opens it with the default profile's. Settings changed on the
form are for that scan only and never written to the profile; **JPEG
only** for pictures, so no PNG choice (doc 07, "Images"). The form has every
setting but a name and "start by itself", paper size among them.

## Open questions

1. The preloaded values above: right?
2. ~~Can Document and Image be renamed or hidden?~~ **Both**: renamed,
   changed and hidden, never deleted (Jeff, 5 Dec 2026).
3. Profiles per computer only, or exported/imported? **Per computer for
   now**; export and import later, if wanted (Jeff, 5 Dec 2026).
4. Scanning with a profile is now two presses, the profile and then Scan,
   so that its settings can be checked (Jeff, 11 Dec 2026). A profile that
   starts by itself (doc 05) still starts with none. If two presses prove
   too many for the usual document, a profile could choose to scan at once.
