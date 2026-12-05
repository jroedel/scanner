# Working in this repository

**Scanner** is a local Go program for Ubuntu that finds the scanners on the
network, scans from them with one click, and, when Tesseract is installed,
turns a scan into a searchable PDF. It is one binary that installs itself on
its first run, puts its icon in Ubuntu's app list, serves its own pages to
this computer's browser on `127.0.0.1`, and updates itself from signed GitHub
releases.

**What the program does is decided in [`docs/`](docs/README.md).** A
question about behaviour is answered there, not by guessing; when the docs
don't answer it, add it to that doc's **Open questions** rather than
inventing a specific.

**This project is being specified.** Code starts with the first milestone in
[`docs/01-overview.md`](docs/01-overview.md), "Order of work": the skeleton
and push to deploy, so that every later pull request reaches the computers
within about ten minutes of its merge ([`docs/09`](docs/09-releases-and-ci.md)).

The rules below come from
[reconcile-checks](https://github.com/jroedel/reconcile-checks)
(`../reconcile-checks`), which imported them from drop-in forms and eumaeus.
Where a rule is about this repository rather than about Go, it says so. Much
of the program's plumbing is reconcile-checks' `foundation/` (install,
shortcut, selfupdate, lockfile, browser, web, paths, logger, mdns): **copy
and trim it rather than rewrite it**, and say in the pull request which
version it came from.

**How to write Go here** is section 0 and
`.claude/skills/writing-go/SKILL.md`, following
[ardanlabs/kronk](https://github.com/ardanlabs/kronk). **How to build the
local web server** is `.claude/skills/writing-go-web/SKILL.md`.

**How to move around this repository** is sections 1–5. When one of them
stops paying here, delete it rather than obey it out of habit.

**Who does what** is section 6, and it is the part that is enforced rather
than asked for.

## 0. Touching Go: load the skill, then run the check

**Before reading, writing or modifying any `.go` file**, load
`.claude/skills/writing-go/SKILL.md`: the modern-Go rules for the version in
`go.mod`. This is kronk's mandatory-skill rule and the one directive here
that is not negotiable. Before adding a route, a handler, a middleware, a
template or a script, load `.claude/skills/writing-go-web/SKILL.md` too.

**After modifying any `.go` file**, on the package you changed:

```sh
make go-check PKG=./business/domain/scan/scanbus
```

which is `gofmt -s -w`, `go vet`, `staticcheck`, `go build ./...` and the
package's tests. All must pass. **Fix the code; do not suppress the
diagnostic.** One package rather than `./...`, deliberately: start with
`staticcheck ./...` clean and keep it so.

`make dev-tools` installs `staticcheck` and `gopls`, both pinned.

Three things kronk says, worth repeating verbatim: be concise; verify an API
from the live toolchain or the docs rather than from recall; double-check the
arguments of a tool call before submitting it.

## 1. A diagnostic is an address. Go to it.

`go build`, `go vet`, `go test` and `gofmt` all report `file.go:line:col`.
Read the region around the reported line directly
(`sed -n '<line-8>,<line+8>p'`) rather than grepping for the identifier it
mentions.

## 2. Find a Go symbol with `make sym`, not with grep

```sh
make sym NAME=Profile
make outline FILE=business/domain/scan/scanbus/scanbus.go
```

Both are `gopls`, answering from the compiler's own type information. Where
the gopls MCP server is available (`mcp__gopls__go_search`,
`go_symbol_references`, `go_file_context`), it is the same answer without the
shell. **grep is still right** for everything that is not a Go symbol: a
config key, a string in a template, a word in `docs/`.

## 3. One verify command, and its output is already filtered

```sh
make test-unit      # the tests, with -race. No network, no real scanner.
make lint           # go vet + gofmt check
make test           # both
make vuln-check     # govulncheck. Needs the network.
make go-check PKG=  # the after-editing-Go loop, on one package
make escl-fake      # the eSCL client against a fake scanner on loopback. Never a real scanner.
make selfupdate-e2e # self-update end to end, in Docker, against a fake GitHub and a throwaway key
```

`make test-unit` counts passing packages instead of listing them, so there is
nothing to pipe it through. If pass-noise comes back, fix `scripts/go-test`,
not the command line.

(From reconcile-checks v0.1.7's `Makefile` and `scripts/`. `make escl-fake`
passes, saying so, until `foundation/escl` exists.)

## 4. Formatting is part of verifying, not a step of its own

`make lint` fails when something isn't gofmt-clean and names the files;
`make fmt` fixes them.

## 5. Where things live

Expected, from [`docs/02-architecture.md`](docs/02-architecture.md): the
Ardan Labs layering of the sibling projects.

```
cmd/scanner/                          main: the lock, wiring, serve, open the browser
app/domain/<x>app/                    handlers and view types. No business rules.
app/sdk/                              the plumbing under them: muxer, mid, page
business/domain/scan/scanbus/         a scan: a profile applied to a scanner, pages, the files made
business/domain/scanner/scannerbus/   the scanners added, found by UUID, their pinned certificates
business/domain/profile/profilebus/   the two preloaded profiles and the person's own
foundation/                           no domain knowledge: escl, mdns, ocr, pdf, selfupdate, web, install, shortcut
docs/                                 the reasoning that doesn't fit in a comment
scripts/                              how this is built, checked and released
```

**An App package never imports another App package, and nothing in
`foundation/` knows a domain word.** `foundation/escl` sends a scan job with
settings and reads pages back; it doesn't know what a profile is. Nothing
anywhere knows one make of scanner ([`docs/04`](docs/04-scanners.md)).

## 6. Who does what

**Here, and not negotiable.**

- **The human in the loop is the pull request, at a minimum.** Everything in
  `git` is a pull request on a branch. An agent opens it; a person reviews
  and merges it. Nothing is committed or pushed to `main` directly, and an
  agent never merges its own PR. GitHub enforces it: `main` is protected, and
  a pull request is the only way in, for everyone.
- **A merge to `main` is a deploy.** The release workflow turns every merge
  that changes the program into a signed release, and every running copy
  installs it within minutes ([`docs/09`](docs/09-releases-and-ci.md)). So
  the review is the last gate, and a PR description says what the change does
  for the person scanning, not only to the code.
- **Agents never start a scan on a real scanner.** Whatever lies on the glass
  or in the feeder is someone's document. No `scanimage`, `simple-scan`,
  `xsane` or `naps2`, and no request that creates a scan job
  (`POST …/eSCL/ScanJobs`). Asking a scanner for its status or capabilities
  (`GET …/eSCL/ScannerStatus`, `…/ScannerCapabilities`) and browsing mDNS are
  read-only and allowed. The program is only ever run with a development
  config whose scanners are the fake eSCL server
  ([`docs/05`](docs/05-scanning.md)). When a task needs a real scan, say what
  to scan and why, and let the person run it and report what came out.
- **Agents never touch the real config, data or scans.** Nothing under
  `~/.config/scanner/`, `~/.local/share/scanner/` or the person's scans folder
  is read, written or copied. Development uses `--config` pointing at a config
  in a temporary directory, which names its own data and output folders.
- **Nobody tags or publishes a release by hand**, agents least of all.
  Releases are made by the workflow, from a merge; `git tag`, pushing a tag,
  `gh release` and `gh workflow run` are not how anything reaches a computer.
  The self-update tests run against a fake GitHub, never the real one.
- **Agents never set GitHub secrets or variables**, and never read
  `secrets.env`. `secrets.env` at the root holds this project's secrets, kept
  in the person's password vault; today that is the release signing key's
  private half. Making it, sending it to GitHub and checking it are
  `make release-*` targets, a person's ([`docs/09`](docs/09-releases-and-ci.md),
  "The release signing key"); agents are denied them. Committing
  `release-key.pub`, the public half, is an ordinary pull request.

`.claude/settings.json` denies these commands and paths, so the rule holds
even when it is forgotten. It can deny `scanimage` and a `curl` to a scan
job, but not the program starting one itself; that half of the rule is kept
by the development config. Do not work around a denial: a denied command is
the answer.

## This repository is public

**Nothing about a real network or a real document is ever committed**: no
real addresses (examples use 192.0.2.x), host names, scanner serial numbers
or UUIDs, no config, and **no real scan**. Test pages are invented and
generated. Paths on the development machine are written relative to the
repository (`../reconcile-checks`), never absolute. Scanner models may be
named (the eSCL quirks of a model are knowledge worth keeping).

## House style, in one paragraph

Comments explain **why**, at length, and in prose, including what was tried
and rejected and what a reader would otherwise assume. Match the density of
the file being edited. Error sentences that reach a person say what to do
about it ("Load the paper in the feeder and press Scan again") and never name
a Go package; a scanner's own words are shown as the scanner wrote them.

## What was not imported from reconcile-checks

Named so that nobody goes looking for a rule that was left out by decision.

- **Windows and macOS**: Ubuntu only. No Windows job in CI, no `.exe`, no
  Start menu shortcut.
- **A database**: profiles, scanners and settings are a config file
  ([`docs/02`](docs/02-architecture.md)); there is no register, so its
  storage rules don't apply until one exists.
- **Signing in to a service**: there is none, so no OAuth client.
- **Printing, IPP and golden renders of paper**: nothing is printed.
- **Closing when the page closes**: Scanner stays up until its idle time, or
  for good if the person chose that ([`docs/03`](docs/03-the-local-app.md)).
