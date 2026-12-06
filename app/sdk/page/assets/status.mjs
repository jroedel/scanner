// The Scan page's scanners, kept current (docs/04-scanners.md, "Status"):
// every ten seconds while the page is on screen, it asks the program how
// each scanner is and puts the program's words in place. The page was made
// with the same words, so without this script it is right as of loading.
//
// The words are the server's, as on every page here: the script decides
// only when to ask. It asks nothing while the page is hidden (another tab,
// a minimised window), and asks at once when the page comes back. The
// program doesn't count these requests as someone using it
// (app/sdk/presence, Ignore), so a page left open doesn't keep it running.

// A scan started without a click (the feeder watch, docs/05) shows up as
// a newer scan in the report than the page was made with: the page then
// loads again, to show it.

export const statusPath = "/scan/status"; // app/domain/scanapp, StatusPath
export const every = 10_000; // ms

// apply puts a status report in place. find returns a scanner's card by its
// ID, as { status, feeder } elements, or nothing for a scanner the page
// doesn't show (one added since it loaded: the next reload shows it).
export function apply(find, report) {
  for (const s of report?.scanners ?? []) {
    const card = find(s.id);
    if (!card) continue;

    card.status.textContent = s.words;
    card.status.dataset.readiness = s.readiness;
    card.feeder.textContent = s.feeder_words;
    card.feeder.hidden = !s.feeder_words;
  }
}

// newScan reports whether the report names a newest scan other than the
// one the page was made with ("" for none).
export function newScan(madeWith, report) {
  return typeof report?.latest === "string" && report.latest !== "" && report.latest !== madeWith;
}

if (typeof document !== "undefined" && document.querySelector("[data-scanner]")) {
  const madeWith = document.querySelector("[data-latest]")?.dataset.latest ?? "";

  const find = (id) => {
    const card = document.querySelector(`[data-scanner="${CSS.escape(id)}"]`);
    if (!card) return null;

    return { status: card.querySelector(".status"), feeder: card.querySelector(".feeder") };
  };

  let asking = false;

  const ask = async () => {
    if (asking || document.visibilityState !== "visible") return;
    asking = true;

    try {
      const r = await fetch(statusPath, { headers: { Accept: "application/json" }, cache: "no-store" });
      if (r.ok) {
        const report = await r.json();
        if (newScan(madeWith, report)) {
          location.reload();
          return;
        }
        apply(find, report);
      }
    } catch {
      // The program is away (restarting, or closed); the page's open
      // connection says so (app.mjs). Ask again next time.
    } finally {
      asking = false;
    }
  };

  setInterval(ask, every);
  document.addEventListener("visibilitychange", ask);
}
