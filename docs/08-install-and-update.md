# 08 — Install and update

Status: outline. Follows reconcile-checks' doc 10, "Installing" and
"Updating itself"; only what differs is written here. Linux only.

## Installing

Download `scanner-linux-amd64` from the latest GitHub release, make it
executable, run it. On its first run it **installs itself**: copies itself
to `~/.local/bin/scanner`, writes `~/.local/share/applications/scanner.desktop`
and the icon in `~/.local/share/icons/hicolor/…/apps/`, starts the installed
copy, and opens the browser at the Scan page. No `sudo`, no package.
`scanner uninstall` removes the program, the desktop entry and the icon, and
leaves settings and scans, saying where they are.

Only a release (a strict `vX.Y.Z`) installs itself; a development build, or
one run with `--config`, never does.

## Updating itself

**Every 5 minutes while it runs**, and at start (reconcile-checks: once a
day). That's what makes push to deploy take about ten minutes (doc 09).

1. Ask GitHub for the latest release, **with the ETag of the last answer**:
   an unchanged release answers 304 and costs little of GitHub's limit for
   requests without a key (60 an hour per address, shared by every computer
   behind one router). On 403 or 429, back off.
2. Then as reconcile-checks: a strict newer `vX.Y.Z`; a writable folder;
   download beside the binary; SHA-256 against `SHA256SUMS`, and
   `SHA256SUMS.sig` against the Ed25519 key built in; run `version` on the
   new file; swap by rename.
3. **Restart when no scan is in progress** (never mid-scan, never while a
   PDF is being made, never while waiting on a feeder with paper in it); the
   open page reconnects by itself.
4. Probation and rollback, and the refused list, as reconcile-checks.

**Settings → Updates**: the version, last check, Update now, why this copy
doesn't update (if so).

## Open questions

1. Five minutes: right, or shorter during the working day only?
2. With "close after idle", the copy may be closed when a release comes; it
   then updates at its next start. Enough?
