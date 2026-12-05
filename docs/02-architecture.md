# 02 — Architecture

Status: outline.

## One program

One static Go binary (`CGO_ENABLED=0`) for Linux amd64 (arm64 too?), that
serves its own pages on `127.0.0.1` and opens the browser at them, as
reconcile-checks does. No runtime, no installer, no service.

## Talking to scanners: eSCL in Go

Network scanners advertise **eSCL** ("AirScan", Mopria scan): HTTP(S) and
XML. `GET /eSCL/ScannerCapabilities`, `GET /eSCL/ScannerStatus` (which
includes the feeder: empty or loaded), `POST /eSCL/ScanJobs`, then
`GET …/NextDocument` per page.

- **Recommended: speak eSCL directly in Go** (`foundation/escl`): no SANE,
  nothing to install, the same on every Ubuntu, and testable against a fake
  server.
- The alternative, driving SANE's `scanimage` with the `sane-airscan`
  backend, also reaches WSD-only scanners, but depends on what's installed
  and is hard to test. Kept for doc 11.

## OCR: Tesseract outside

Tesseract is an external program, used when it's installed
(`tesseract` on the `PATH`), called as a process. Never linked, never
bundled. Doc 07.

## Libraries (to decide)

A PDF writer (pages into one PDF when there's no OCR, and joining
Tesseract's per-page PDFs), DNS-SD (reconcile-checks' `foundation/mdns`), and
the standard library for the rest.

## Where files live

XDG, as reconcile-checks on Linux:

- `~/.local/bin/scanner`: the program (doc 08).
- `~/.config/scanner/config.toml`: settings, scanners, profiles.
- `~/.local/share/scanner/`: the lock, `runtime.json`, logs, update state.
- The scans: `~/Documents/Scans` by default, per profile (doc 07).

## The config, sketched

To write: `[app]` (keep open or idle minutes, update interval), `[[scanner]]`
(name, UUID, address, pinned certificate), `[[profile]]` (doc 06).

## The code, expected

As `CLAUDE.md` section 5. Copied from reconcile-checks' `foundation/`:
`install`, `shortcut`, `selfupdate`, `lockfile`, `browser`, `web`, `paths`,
`logger`, `mdns`. New: `escl`, `ocr`, `pdf`.

## On the command line

`scanner` (open), `scanner version`, `scanner update`, `scanner install`,
`scanner uninstall`; `--config` and `--no-browser` for development.

## Open questions

1. eSCL in Go (recommended) or SANE?
2. arm64 builds too (a Raspberry Pi desktop)?
3. Config as TOML (as reconcile-checks) or JSON?
