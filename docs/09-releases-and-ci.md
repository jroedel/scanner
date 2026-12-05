# 09 — Releases and CI

Status: outline. Follows reconcile-checks' doc 10, "Push to deploy",
"How the release is built", "Checks on every pull request" and "The release
signing key", brought over as they are unless written otherwise here.

## Push to deploy in about 25 minutes (Jeff, 5 Dec 2026)

Claude Code opens a pull request; **the engineer's only act is to merge
it**; within about 25 minutes every running Scanner has it. (Ten, at first;
25 since the check every 20 minutes that keeps five computers well inside
GitHub's limit, doc 08.)

| Step | Time | Measured on |
|---|---|---|
| PR opened → checks pass | 2–4 min | reconcile-checks CI, Dec 2026; before the review, so not on the clock |
| A person reviews and merges | | the one human step |
| Merge → release published | 4–5 min | reconcile-checks release runs, Dec 2026 |
| Release → a running copy finds it | up to 20 min | the check interval (doc 08) |
| Download, verify, swap, restart | about 1 min | |

## The path

1. **A pull request**, opened by an agent or a person; `main` is protected:
   a PR is the only way in, no force push, conversations resolved.
2. **CI** (`ci.yml`): lint and vulnerability scan; race tests; the fake
   eSCL scanner tests; the builds; self-update end to end in Docker. Side by
   side, cached, skipped for docs-only PRs, a stale run cancelled.
3. **A person merges.** The PR says what changes for the person scanning.
4. **The release workflow** (`release.yml`), on the push to `main`: the
   `ready` gate (nothing until `release-key.pub` is on `main`); the next
   version from the last release and the PR's `release: minor` / `release:
   major` label (`scripts/releaseversion`); the checks again; build;
   `SHA256SUMS` and `SHA256SUMS.sig` (`scripts/releasekey sign`); the gates
   (the signature verifies against the committed key; the binary carries the
   key; self-update e2e; **the previous release updates to this one**);
   a draft carrying every file; publish. Queued, never cancelled; a failed
   gate leaves a draft and nothing reaches a computer.
5. **The computers** find it within 20 minutes (doc 08).

Undoing is forward: a revert PR becomes the next version. Pausing: a person
disables the release workflow on GitHub.

## Brought from reconcile-checks (in the skeleton milestone)

- `.github/workflows/ci.yml`, `release.yml`, `go-version.yml`;
  `.github/dependabot.yml` (weekly, grouped, a person merges).
- `Makefile`: `go-check`, `lint`, `fmt`, `test-unit`, `test`, `vuln-check`,
  `sym`, `outline`, `dev-tools`, `build`, `checksums`, `release-all`,
  `selfupdate-e2e`; the person's `release-keygen`, `release-public-key`,
  `release-send-secret`, `release-status`.
- `scripts/`: `go-test`, `sym`, `releasekey`, `releaseversion`,
  `selfupdate-e2e/`.
- Dropped: the Windows job, IPP interop, golden renders, browser and
  JavaScript tests until there are scripts worth testing.
- New: `make escl-fake`, the eSCL client against a fake scanner.

## Set up once, by a person

- The GitHub repository (public), `main` protected.
- The release signing key: `make release-keygen`, save `secrets.env` in the
  vault, commit `release-key.pub` by PR, `make release-send-secret`,
  `make release-status`. Agents never make, read or set it.

## Open questions

1. Is a second reviewer ever needed, or is Jeff's merge enough?
2. Should a PR that only changes docs skip the review queue entirely?
