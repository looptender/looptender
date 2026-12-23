import { createRequire } from "node:module";
import { readFileSync } from "node:fs";

const require = createRequire(import.meta.url);
const { JSDOM, VirtualConsole } = require(process.env.DOCK_JSDOM_DIR);
const { page, script, url, now, replies } = JSON.parse(readFileSync(process.argv[2], "utf8"));

const tag = '<script src="assets/studio.js" defer></script>';
if (!page.includes(tag) || !page.includes("</body>")) throw new Error("the Studio page no longer loads assets/studio.js as this test expects");
const inline = `<script>${script.replaceAll("</script", "<\\/script")}</script></body>`;
const html = page.replace(tag, "").replace("</body>", () => inline);

const errors = [];
const virtualConsole = new VirtualConsole();
virtualConsole.on("jsdomError", (err) => errors.push(String(err.detail || err.message || err)));

const dom = new JSDOM(html, {
  url,
  runScripts: "dangerously",
  pretendToBeVisual: true,
  virtualConsole,
  beforeParse(window) {
    const RealDate = window.Date;
    window.Date = class extends RealDate {
      constructor(...args) {
        super(...(args.length ? args : [now]));
      }
      static now() {
        return RealDate.parse(now);
      }
    };
    window.AbortSignal.timeout ||= () => new window.AbortController().signal;
    window.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
    window.EventSource = class {
      addEventListener() {}
      close() {}
    };
    window.HTMLDialogElement.prototype.showModal = function () {
      this.setAttribute("open", "");
    };
    window.fetch = async (target) => {
      const { pathname } = new URL(target, url);
      const body = replies[pathname];
      return { ok: body !== undefined, status: body === undefined ? 404 : 200, headers: new Headers(), json: async () => JSON.parse(JSON.stringify(body)), text: async () => JSON.stringify(body) };
    };
  },
});

const { document } = dom.window;
const until = async (what, ready) => {
  for (let i = 0; i < 500; i++) {
    const found = ready();
    if (found) return found;
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
  throw new Error(`${what} did not appear: ${errors.join("; ")}\n${document.getElementById("away-summary-body")?.textContent}`);
};

await until("the page", () => document.readyState === "complete");
const open = document.createElement("button");
open.dataset.awayOpen = "summary";
document.body.append(open);
open.click();
await until("the away summary", () => document.querySelector("#away-summary-body .away-foot"));

const text = (root, selector) => root.querySelector(selector)?.textContent ?? "";
const rows = (id) =>
  [...document.querySelectorAll(`#${id} .away-row-item`)].map((row) => ({
    main: text(row, ".away-row-main"),
    meta: text(row, ".away-row-meta"),
    note: text(row, ".note-pop"),
  }));
console.log(JSON.stringify({ title: text(document, "#away-summary-title"), heading: text(document, "#away-permissions h3"), notices: rows("away-permissions"), telegram: rows("away-telegram"), errors }));
process.exit(0);
