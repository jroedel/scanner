import { test } from "node:test";
import assert from "node:assert/strict";

import { apply, newScan } from "./status.mjs";

// card is a stand-in for a scanner's card: what apply touches.
function card() {
  return { status: { textContent: "", dataset: {} }, feeder: { textContent: "", hidden: true } };
}

test("each scanner's words are put in place", () => {
  const cards = { a: card(), b: card() };

  apply((id) => cards[id], {
    scanners: [
      { id: "a", readiness: "ready", words: "Ready.", feeder: "loaded", feeder_words: "Paper is in the feeder." },
      { id: "b", readiness: "unreachable", words: "Can't be reached.", feeder: "", feeder_words: "" },
    ],
  });

  assert.equal(cards.a.status.textContent, "Ready.");
  assert.equal(cards.a.status.dataset.readiness, "ready");
  assert.equal(cards.a.feeder.textContent, "Paper is in the feeder.");
  assert.equal(cards.a.feeder.hidden, false);

  assert.equal(cards.b.status.dataset.readiness, "unreachable");
  assert.equal(cards.b.feeder.hidden, true, "a scanner that says nothing of its feeder shows no feeder line");
});

test("a scanner the page doesn't show, and a report with nothing, change nothing", () => {
  const cards = { a: card() };

  apply((id) => cards[id], { scanners: [{ id: "new", readiness: "ready", words: "Ready." }] });
  apply((id) => cards[id], null);
  apply((id) => cards[id], {});

  assert.equal(cards.a.status.textContent, "");
});

test("a scan newer than the page loads the page again, nothing else does", () => {
  assert.equal(newScan("", { latest: "abc" }), true, "the first scan, started by the feeder watch");
  assert.equal(newScan("abc", { latest: "def" }), true);
  assert.equal(newScan("abc", { latest: "abc" }), false);
  assert.equal(newScan("abc", { latest: "" }), false);
  assert.equal(newScan("abc", {}), false);
  assert.equal(newScan("abc", null), false);
});
