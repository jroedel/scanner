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
5. A job asks for the scanner's largest area, 14 inches long from the
   M479fdw's feeder. Does a feeder crop a letter or A4 sheet to its own
   length, or hand back a legal-length page with white at the bottom? Needs
   one real scan of a letter sheet and its page size (doc 04, "What the
   models seen do"); if it doesn't crop, the region should come from the
   paper size.

