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

## Errors, in the person's words

Feeder empty; paper jam; scanner busy (someone at its panel); asleep (woken
by asking again); unreachable (network). Each says what to do.

## Start when paper is loaded (to decide)

A profile can be set to start by itself when paper goes into the feeder:
Scanner reads the feeder state every few seconds while "keep it open" is on
(doc 03). Shown clearly on the Scan page ("Waiting for paper in
OfficeJet…"), so nobody is surprised.

## Testing

Against a fake eSCL server in the tests (`make escl-fake`), serving invented
pages, never a real scanner (`CLAUDE.md`, section 6).

## Open questions

1. Feeder watch in the first version (doc 01)?
2. How often to poll the feeder, and only during working hours?
3. ~~Ask the scanner for PDF or JPEG pages and build the PDF ourselves?~~
   **JPEG pages, and the PDF built here** (milestone 5): the same pages
   whether or not the PDF is read, one PDF of every page whatever the
   scanner's own PDF does with duplex, and Tesseract reads JPEG. PNG when a
   scanner offers no JPEG.
4. A scan that stops half way (a jam after page 3): keep the pages that came,
   or keep nothing, as Cancel does? Read for now: keep them and say so ("The
   3 pages that came before it are saved"), since a person can put the rest
   in and scan again, but would have to re-feed everything otherwise.
