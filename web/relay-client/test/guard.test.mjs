import { test } from "node:test";
import assert from "node:assert/strict";
import { refusal } from "../guard.js";

const page = ({ top, workers = [], throwsOnTop = false } = {}) => {
  const win = { navigator: { serviceWorker: { getRegistrations: async () => workers } } };
  win.self = win;
  if (throwsOnTop) {
    Object.defineProperty(win, "top", { get() { throw new Error("blocked"); } });
  } else {
    win.top = top ?? win;
  }
  return win;
};

test("a top-level page with no service worker runs", async () => {
  assert.equal(await refusal(page()), null);
});

test("a framed page refuses to run", async () => {
  assert.equal(await refusal(page({ top: {} })), "framed");
});

test("a page whose top cannot be read refuses to run", async () => {
  assert.equal(await refusal(page({ throwsOnTop: true })), "framed");
});

test("a page with a registered service worker refuses to run", async () => {
  assert.equal(await refusal(page({ workers: [{ scope: "https://client.example.test/" }] })), "service-worker");
});
