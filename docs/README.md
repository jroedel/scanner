# Scanner documentation

What the program does, decided before it is built. The order is the order of
dependency: the program and its shape first, then the scanners and a scan,
then what it makes, then how it reaches a computer and stays current.

Started 5 December 2026 from Jeff's requirements: one click from a network
scanner to a file on this computer; the computer pulls the scan (nothing set
up on the scanner); two preloaded profiles, Document and Image, and the
person's own; OCR into a searchable PDF when Tesseract is installed; stays
open, or closes itself after an idle time; installs itself on its first run
with an icon; updates itself from signed GitHub releases, a merge reaching
every computer within about ten minutes. Ubuntu only. Super simple.

| Doc | What it decides | Status |
|---|---|---|
| **Foundation** | | |
| [01 Overview](01-overview.md) | What it is for, one scan end to end, in and out, the order of work | outline |
| [02 Architecture](02-architecture.md) | One Go binary, eSCL in Go, Tesseract outside, where files live, the config, the code's layout | outline |
| [03 The local web app](03-the-local-app.md) | Opening it, one at a time, when it closes, the port, security, the screens | outline |
| **Scanning** | | |
| [04 Scanners](04-scanners.md) | Finding scanners on the network, adding them, their certificates, their status | outline |
| [05 Scanning](05-scanning.md) | One scan as an eSCL job, the feeder, progress, errors, starting when paper is loaded | outline |
| [06 Profiles](06-profiles.md) | Document and Image, their defaults, the person's own profiles | outline |
| [07 OCR and output](07-ocr-and-output.md) | Tesseract, the searchable PDF, images, folders and file names | outline |
| **Delivery** | | |
| [08 Install and update](08-install-and-update.md) | First run installs it; the icon; self-update every few minutes; rollback | outline |
| [09 Releases and CI](09-releases-and-ci.md) | Push to deploy in about ten minutes: PR, checks, merge, release, computers | outline |
| **Look and voice** | | |
| [10 Look and voice](10-look-and-voice.md) | The pages, the icon, the words | outline |
| **Later** | | |
| [11 Later](11-later.md) | What was considered and left out of the first version | outline |

Status is one of **outline** (headings and what is known), **drafting**
(being worked through), or **agreed** (signed off by Jeff).

A document with questions still open ends with its **Open questions**. A
question the documents do not answer goes there, rather than being decided
in code.

The model throughout is [reconcile-checks](https://github.com/jroedel/reconcile-checks)
(`../../reconcile-checks/docs/`), whose docs 03 (the local web app) and 10
(install, update and releases) this program follows. These docs cite them and
say only what differs.
