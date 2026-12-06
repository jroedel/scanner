import { test } from "node:test";
import assert from "node:assert/strict";

import { apply, scanStatusPath } from "./scan.mjs";

const card = (state) => ({ state, status: { textContent: "" } });

test("a running scan's words are put in place, and the page stays", () => {
  const c = card("scanning");

  assert.equal(apply(c, { state: "scanning", pages: 2, words: "Scanning on Office… 2 pages so far." }), false);
  assert.equal(c.status.textContent, "Scanning on Office… 2 pages so far.");
});

test("the page reloads once the scan is over, however it ended", () => {
  for (const state of ["done", "failed", "cancelled"]) {
    assert.equal(apply(card("scanning"), { state, words: "…" }), true, state);
  }
});

test("a page made after the scan ended never reloads", () => {
  assert.equal(apply(card("done"), { state: "done", words: "Done." }), false);
});

test("an answer that isn't a report changes nothing", () => {
  const c = card("scanning");
  c.status.textContent = "as it was";

  for (const report of [null, undefined, {}, { words: "no state" }]) {
    assert.equal(apply(c, report), false);
  }

  assert.equal(c.status.textContent, "as it was");
});

test("the path is the server's", () => {
  assert.equal(scanStatusPath, "/scans/status");
});
