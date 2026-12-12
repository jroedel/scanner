# 04 — Scanners

Status: outline.

## Finding them

Scanners announce themselves by mDNS (DNS-SD): `_uscan._tcp` (eSCL over
HTTP) and `_uscans._tcp` (over HTTPS). The announcement carries the name,
the model, the UUID, the sources (`is=platen,adf`), duplex, colour modes and
the formats offered. Scanner browses while the Scanners page is open, and
briefly at start to find the added ones again.

Seen on the development network (5 Dec 2026): two HP LaserJet and OfficeJet
models answered eSCL with the feeder and duplex; one older HP answered only
WSD (doc 11).

## Knowing one again

By its **UUID**, not its address: DHCP moves addresses. Each start, and
before each scan, the added scanner is looked up by UUID; its last address is
the fallback. The UUID comes from its mDNS announcement or its capabilities;
many scanners give it in only one of the two (a Brother MFC-J985DW gives none
in its capabilities), and one added by address may give neither. So each
scanner has an ID of its own, its UUID when known, and one without a UUID is
reached at the address it was added with. A scanner is followed to a new
address only in the scheme it was added with (see "Its certificate").

## Adding one

**Add** beside a found scanner: name it (the announced name, editable), and
it's added. The first one added is the default. **Add by address** for one
discovery can't see (another subnet): its capabilities are read to check it
speaks eSCL.

## Its certificate

Printers serve eSCL over HTTPS with self-signed certificates. The
certificate is **pinned when the scanner is added** (trust on first use) and
a change is shown, not silently accepted: "This scanner's identity changed.
If it was replaced or reset, accept the new one", with the remembered and the
new fingerprints side by side. Plain HTTP only when it offers nothing else,
and the Scanners page says so.

**HTTPS first, HTTP the fallback** (Jeff, 5 Dec 2026). A scanner that
announces both is added over HTTPS; added by address, HTTPS is tried first.
The choice is made once, when it is added: a scanner added over HTTPS is
never moved to HTTP later because HTTPS stopped answering, which is what
someone answering in its place would arrange.

**Older TLS** (found 5 Dec 2026, adding an HP OfficeJet Pro 9010): some
scanners speak only TLS 1.2 with DHE or RSA key exchange and no ECDHE. Go
has no DHE and stopped offering RSA by default in 1.22, so the handshake
was refused ("tls: handshake failure"). Such a scanner is asked again with
RSA key exchange offered as well, and remembered for the rest of the run;
every other scanner still gets the usual offer first. RSA key exchange has
no forward secrecy, but the certificate is still pinned and the traffic
still encrypted, where the scanner's other offer, plain HTTP, has neither.
A scanner that refuses even that is said to have answered and refused,
not to be unreachable.

## What the models seen do

Read-only (a GET of the capabilities and the status, and a TLS handshake;
never a scan), 12 Dec 2026; the capture is in `foundation/escl/testdata`, with
invented values for what identifies it.

- **HP OfficeJet Pro 9010** (the development scanner until 12 Dec 2026): TLS
  1.2 with DHE or RSA key exchange only; reports Stopped and `ScannerAdfJam`
  whenever its feeder is empty while its printhead is faulty.
- **HP Color LaserJet Pro MFP M479fdw** (announced as "M478f-9f"): eSCL 2.63,
  over HTTP on 8080 and HTTPS on 443, both announced; **TLS 1.2 with DHE or
  RSA key exchange only, and no ECDHE**, so the RSA fallback above is for
  HP's scanners and not for one device; its certificate expired in 2010, which
  the pin doesn't mind. The glass scans to 1200 dpi, its feeder to 300; one
  setting profile per way in (three colours, JPEG, PDF and
  `application/octet-stream`, each format listed both as `DocumentFormat` and
  `DocumentFormatExt`); width letter's (2550), the glass A4 long (3508) and
  the feeder legal long (4200); duplex feeder of 50 sheets; at rest
  `Idle` and `ScannerAdfEmpty`.

Measured with one scan (12 Dec 2026): asked for 4200 on a letter sheet its
feeder returns a 14-inch page, white below the sheet (doc 05, "Paper size").
Not known until another scan: whether black and white comes as a JPEG.

**A negative serial number** (found 11 Dec 2026, adding an HP Color LaserJet
Pro MFP M479fdw): its certificate's serial number is negative, which Go has
refused to read since 1.23, before the pin is checked, so the scanner was
"unreachable" though it answered. The program sets `x509negativeserial=1`
(`cmd/scanner/main.go`), for the whole program: Go has no switch for one
connection. The pin still says which device answered; only a rule about how a
certificate is written is relaxed.

## Status

From `ScannerStatus`: ready, busy, asleep, unreachable, and the feeder
(loaded or empty). Shown on the Scan page (built): asked when the page is
made, then every ten seconds while it is on screen, and not while it is
hidden. Two more states for what a person must look at: **stopped** (the
scanner says so, in its own word) and **identity changed** (see "Its
certificate"). A scanner that doesn't answer at its address and has a UUID
is looked for on the network at most once a minute, so that one switched
off for the night isn't searched for all night. The status requests don't
count as someone using the program (doc 03, "When it closes").

## Open questions

1. ~~HTTPS first when a scanner offers both?~~ **Yes, HTTP only as the
   fallback** (Jeff, 5 Dec 2026); see "Its certificate".
2. Remove a scanner that hasn't been seen for months, or keep it?
3. ~~One default scanner, or a scanner per profile (doc 06)?~~ **Per
   profile**: each names one, or none for the default scanner (Jeff, 5 Dec
   2026). Removing a scanner sends the profiles that named it to the
   default.
