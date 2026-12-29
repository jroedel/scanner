# 05 — Scanning

Status: outline.

## One scan as an eSCL job (to write)

1. Check the scanner's status (ready? feeder loaded, if the profile uses it).
2. `POST /eSCL/ScanJobs` with the profile's settings: input source (platen,
   feeder; duplex), colour mode, resolution, region (the page size), format
   (JPEG or PDF from the scanner, or raw).
3. `GET …/NextDocument` until the scanner says there are no more pages; each
   page saved as it arrives.
4. Hand the pages to doc 07 (OCR, PDF, file).

Only what the scanner's capabilities offer is sent; a profile asking for
more (600 dpi on a 300 dpi scanner) uses the nearest offered and says so.

## Progress and cancel

Pages received so far, shown live; **Cancel** deletes the job on the
scanner and keeps nothing.

Built (milestone 3): a button starts the scan and opens that scan's own page,
which counts the pages as they arrive ("Scanning on Office… 3 pages so
far.") and offers Cancel; when the scan is over it shows the files. A
scanner that refuses before the first page (feeder empty, busy, out of
reach, its identity changed) is said on the Scan page, and nothing is
started. One scan at a time on a scanner; while one runs, Scanner neither
closes for being idle nor restarts into an update.

Built (manual scan, 11 Dec 2026): a scan starts from the settings on the
scan form (doc 03), not from the saved profile: the profile gives the form
its first values and its name, so a change made there, such as one-sided
instead of both sides, applies to that scan only. The settings are checked as
a profile's are (`profilebus.Check`). The feeder watch below starts a saved
profile directly, with no form.

## Scan again (Jeff, 28 Dec 2026)

A scan that is over, whether done, stopped or cancelled, offers **Scan
again** on its page: one press repeats it with exactly the settings it was
started with, on the same scanner, with no form between. It is for the glass
above all, where each page is a scan of its own; it is there for the feeder
too. What was changed on the scan form is repeated as well, and a profile or
default scanner changed since makes no difference. Each repeat makes files of
its own. A refusal (feeder empty) is said on that same page, with the button
still there; reloading that page never starts a scan. Pressed twice, it
starts one scan. Where a profile starts by itself when that feeder is loaded
(below), the page says so, since loading the paper would start that profile
with its own settings. **Scan something else** goes back to the Scan page. Scans are
remembered while Scanner runs, the last ten, so an older one can't be
repeated.

## Paper size (Jeff, 12 Dec 2026)

A scanner given more than the sheet hands back all of it. An HP Color
LaserJet Pro MFP M479fdw, asked for its feeder's largest area (14 inches),
returned pages 8.5 × 14 in for letter sheets, white below the sheet's end
(measured: every pixel of the extra 3 inches was 253 or 254 of 255; its
own edge detection, listed in its capabilities, was not found documented and
isn't used). So how much of the paper to scan is the profile's to say, a
**Paper size** on every profile and on the scan form (doc 06):

- **Letter, longer when the sheet is** (the default, and what a profile
  written before the choice gets): the scanner is asked for a legal-length
  page, and each page is cut to 11 inches when **nothing is printed below the
  11th inch**. A page with anything below it, a legal sheet with writing low
  on it, keeps its whole length, and the scan says which pages: "kept whole",
  when other pages were cut. What is cut is white paper, never ink. A legal
  sheet with nothing on its last 3 inches becomes a letter page; that loses
  nothing.
- **Letter only** (cut at 11 inches, as the scanner is asked), **A4**,
  **Legal**, and **The largest the scanner scans** (as it was).

What counts as ink is `foundation/blank`'s (a stroke's worth of dark in a
cell), with a thinner margin at the edges than the blank-page check: a legal
sheet's page number sits closer to the bottom than a feeder's shadow is wide,
and a page wrongly kept long costs white space where one wrongly cut costs
writing. A cut JPEG is written again at quality 95, since Go has no lossless
crop; a page that isn't cut is not touched. On the glass the same applies,
to its A4-length bed.

## Errors, in the person's words

Feeder empty; paper jam; scanner busy (someone at its panel); asleep (woken
by asking again); unreachable (network). Each says what to do.

## Start when paper is loaded (Jeff, 5 Dec 2026)

A profile can be set to start by itself when paper goes into the feeder:
off unless chosen, for a feeder profile only, one per scanner, and only
while it is shown on the Scan page. Scanner asks the scanner's status
**every 10 seconds** while it is open, and only about scanners a profile
watches. It starts on paper being **put in**, the feeder seen empty and then
loaded: paper already in the feeder when Scanner starts isn't scanned, nor
what is left after a jam, nor paper a person pressed a button for. A scanner
asleep says nothing of its feeder, and what was last seen stands.

Built (milestone 6): the profile's button says "Starts by itself when paper
is put in the feeder"; a scan the watch starts appears on the Scan page by
itself, and in the last scans. When Scanner would close after its idle
time, the Scan page says the watch stops then, and how to keep it open
(doc 03).

## Testing

Against a fake eSCL server in the tests (`make escl-fake`), serving invented
pages, never a real scanner (`CLAUDE.md`, section 6).

## Open questions

1. ~~Feeder watch in the first version (doc 01)?~~ **Yes, opt-in per
   profile** (Jeff, 5 Dec 2026).
2. ~~How often to poll the feeder, and only during working hours?~~ **Every
   10 seconds, at any hour** (Jeff, 5 Dec 2026).
3. ~~Ask the scanner for PDF or JPEG pages and build the PDF ourselves?~~
   **JPEG pages, and the PDF built here** (milestone 5): the same pages
   whether or not the PDF is read, one PDF of every page whatever the
   scanner's own PDF does with duplex, and Tesseract reads JPEG. PNG when a
   scanner offers no JPEG.
4. ~~A scan that stops half way (a jam after page 3): keep the pages that
   came, or keep nothing, as Cancel does?~~ **Keep them** and say so ("The 3
   pages that came before it are saved"), as the profile makes them (Jeff, 5
   Dec 2026): a person can put the rest in and scan again.
5. ~~A job asks for the scanner's largest area, 14 inches long from the
   M479fdw's feeder. Does a feeder crop a letter sheet to its own length?~~
   **No**: it returns 14 inches. See "Paper size" (Jeff, 12 Dec 2026).
6. Should several pages from the glass go into one PDF ("add another page")?
   Scan again makes a file for each.
