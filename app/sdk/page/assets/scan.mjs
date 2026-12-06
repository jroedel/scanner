// A scan's page, kept current while the scan runs (docs/05-scanning.md,
// "Progress and cancel"): every second it asks the program how the scan is
// going and puts the program's words in place, "Scanning on Office… 3 pages
// so far". When the scan is over it reloads the page once, which then shows
// the files with Open and Show in folder, or why it stopped; the server
// makes that page, so nothing about files is built here.
//
// It asks only while the page is on screen, and at once when it comes back.
// The program doesn't count these requests as someone using it
// (app/sdk/presence, Ignore); the scan holds it open anyway.

export const scanStatusPath = "/scans/status"; // app/domain/scanapp, ScanStatusPath
export const every = 1_000; // ms

// apply puts a report in place and says whether the page must reload: the
// scan was running when the page was made and is over now.
export function apply(card, report) {
  if (!report?.state) return false;

  card.status.textContent = report.words;

  return card.state === "scanning" && report.state !== "scanning";
}

if (typeof document !== "undefined") {
  const el = document.querySelector("[data-scan]");

  if (el && el.dataset.state === "scanning") {
    const card = { state: el.dataset.state, status: el.querySelector(".status") };
    const url = `${scanStatusPath}?id=${encodeURIComponent(el.dataset.scan)}`;

    let asking = false;
    let timer = 0;

    const ask = async () => {
      if (asking || document.visibilityState !== "visible") return;
      asking = true;

      try {
        const r = await fetch(url, { headers: { Accept: "application/json" }, cache: "no-store" });
        if (r.ok && apply(card, await r.json())) {
          clearInterval(timer);
          location.reload();
        }
      } catch {
        // The program is away; the page's open connection says so
        // (app.mjs). Ask again next time.
      } finally {
        asking = false;
      }
    };

    timer = setInterval(ask, every);
    document.addEventListener("visibilitychange", ask);
  }
}
