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

1. Ask GitHub for the latest release. Requests without a key are limited to
   60 an hour per public address, shared by every computer behind one
   router, and an unchanged answer (304, with the ETag of the last) is free
   only for a request that is signed in, which Scanner's is not
   ([GitHub's REST API best practices](https://docs.github.com/en/rest/using-the-rest-api/best-practices-for-using-the-rest-api)).
   So each check counts: twelve an hour per running copy. On 403 or 429, or
   GitHub not answering, back off: the wait doubles from 5 minutes up to an
   hour, and an answer resets it. A check answered less than 5 minutes
   before a start (the copy that restarted into this one) isn't asked again.
   See Open questions 3.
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
3. **How many computers?** (doc 01, Open questions 2.) Five copies open
   behind one router use the whole 60 an hour, and anything else on that
   network asking GitHub without a key shares it. The skeleton asks the API,
   as reconcile-checks does. Recommended for more than two or three
   computers: find the latest version from the release page's redirect
   (`github.com/<repo>/releases/latest` answers with the tag in `Location`)
   and download `SHA256SUMS` and its signature from the release's download
   links, none of which is an API request. The signature and the version
   check stay exactly as they are.
