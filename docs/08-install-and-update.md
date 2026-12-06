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
the login entry if Scanner was kept open (doc 03), and leaves settings and
scans, saying where they are.

Only a release (a strict `vX.Y.Z`) installs itself; a development build, or
one run with `--config`, never does.

## Updating itself

**Every 20 minutes while it runs**, and at start (reconcile-checks: once a
day). That's what makes push to deploy take about 25 minutes (doc 09).

1. Ask GitHub for the latest release. Requests without a key are limited to
   60 an hour per public address, shared by every computer behind one
   router, and an unchanged answer (304, with the ETag of the last) is free
   only for a request that is signed in, which Scanner's is not
   ([GitHub's REST API best practices](https://docs.github.com/en/rest/using-the-rest-api/best-practices-for-using-the-rest-api)).
   So each check counts: three an hour per running copy, 15 of the 60 for
   the at most five computers (doc 01), which leaves room. Only this request
   counts; the downloads use the release's ordinary links. On 403 or 429, or
   GitHub not answering, back off: the wait doubles from 20 minutes up to an
   hour, and an answer resets it. A check answered less than 20 minutes
   before a start (the copy that restarted into this one) isn't asked again.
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

1. ~~Five minutes: right, or shorter during the working day only?~~
   **Decided (Jeff, 5 Dec 2026): every 20 minutes**, all day. Five minutes
   with five computers would have spent GitHub's whole limit.
2. With "close after idle", the copy may be closed when a release comes; it
   then updates at its next start. Enough?
3. ~~How many computers, and the API or the release page's redirect?~~
   **Decided (Jeff, 5 Dec 2026): at most five computers, on the API.** At
   20 minutes they use 15 of the 60 requests an hour. The API is GitHub's
   documented answer and says which files a release carries before any is
   fetched; the redirect is a web page's behaviour, which can change without
   notice. Revisit if Scanner goes on more computers behind one router.
