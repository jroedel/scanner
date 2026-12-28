# 03 — The local web app

Status: outline. Follows reconcile-checks' doc 03 (opening it, only one at a
time, the port, security of a server on localhost); only what differs is
written here.

## Opening it

From its icon in Ubuntu's app list (doc 08), or `scanner` in a terminal. It
starts its server and opens the default browser at it. A second start hands
over to the running copy, which opens a fresh tab (reconcile-checks' launch
key and `/launch`).

## When it closes (Jeff, 5 Dec 2026)

A setting, with two choices:

- **Keep it open**: it runs until Quit or logout. Needed for "start when
  paper is loaded" (doc 05).
- **Close after an idle time**: default **2 hours**, configurable.

Unlike reconcile-checks, **closing the page doesn't close the program**.
Idle means: no scan, and no request from a page, for that long. Never while a
scan is running or a file is being made. When the page loses its server it
says so plainly: "Scanner has closed. Open it again from its icon."

**Kept open, it starts at login** (Jeff, 5 Dec 2026): an autostart entry,
`~/.config/autostart/scanner.desktop`, which starts it without opening a
page (`--no-browser`), ten seconds after login for the network to be up;
its icon then opens a page through the copy already running. The installed
copy adds the entry at each start when `close_after = "0"` and removes it
otherwise; a development run never touches it. So a computer restarted
overnight is watching its feeder again by morning (doc 05).

## The port and security

As reconcile-checks: a fixed port by default (**7470**, not
reconcile-checks' 7461, so both can run on one computer), any free one if
taken;
`127.0.0.1` only; the launch secret traded for a cookie; the `Host` check;
writes only from our own pages; a strict CSP with nothing from the internet.
Here the writes are: start or cancel a scan, add or remove a scanner, save a
profile or a setting, quit.

## The screens (to write)

- **Scan**: one big button per profile, the default first; the scanner each
  uses and whether it's ready (feeder loaded?); the last scans, each with
  Open and Show in folder. Built so far: a button per profile shown (doc
  06), each saying what it scans, on which scanner and into which folder; the last scans this run, each with Open and Show in folder; each
  scanner added, the default first, with whether it is ready and what is in
  its feeder, kept current by the page's script (doc 04, "Status"). A
  scan's own page counts its pages and offers Cancel, and Scan again once
  it is over (doc 05).
  **Pressing a button opens the scan form** (Jeff, 11 Dec 2026), with every
  setting of that profile filled in (scanner, paper, colour, resolution, what
  it makes, languages, blank pages, folder), to be checked or changed; the
  **Scan** button is the last thing on it. A **Manual scan** tile beside the
  buttons opens the same form with the default profile's settings. What is
  changed on the form is for that scan only: the profile is as it was, and
  changing it is the Profiles page's job. A scan refused is said on the form,
  with what was chosen kept.
- **Scanners** (built): the added ones, each asked then and there whether
  it is still the one added, with rename, make default, remove, and accept a
  changed identity; those found on the network, each with **Add** and its
  announced name to edit; **Add by address**.
- **Profiles** (built): Document, Image and the person's own, in the order
  of the buttons, the first shown the default; each with Edit, Move up and
  down, Hide or Show, New from this (a new profile is always a copy), and
  Delete, or Reset to defaults for the two that came with Scanner.
- **Settings**: keep open or idle time; the scans folder (shown; set in the
  config file for now); Tesseract found or not, its languages, and the
  line to install what is missing (built); updates (version, last check,
  Update now).

## Open questions

1. ~~Autostart at login when "keep it open" is chosen?~~ **Yes** (Jeff, 5
   Dec 2026); see "When it closes".
2. A desktop notification when a scan finishes (the page may be closed)?
3. Does "idle" count a page just left open on screen? The skeleton says
   no, taking "no request from a page" literally: a page left open doesn't
   keep Scanner up, and says "Scanner has closed" when it goes.
