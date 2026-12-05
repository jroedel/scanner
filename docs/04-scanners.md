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
the fallback.

## Adding one

**Add** beside a found scanner: name it (the announced name, editable), and
it's added. The first one added is the default. **Add by address** for one
discovery can't see (another subnet): its capabilities are read to check it
speaks eSCL.

## Its certificate

Printers serve eSCL over HTTPS with self-signed certificates. The
certificate is **pinned when the scanner is added** (trust on first use) and
a change is shown, not silently accepted: "This scanner's identity changed.
If it was replaced or reset, accept the new one." Plain HTTP when it only
offers that.

## Status

From `ScannerStatus`: ready, busy, asleep, unreachable, and the feeder
(loaded or empty). Shown on the Scan page.

## Open questions

1. HTTPS first when a scanner offers both?
2. Remove a scanner that hasn't been seen for months, or keep it?
3. One default scanner, or a scanner per profile (doc 06)?
