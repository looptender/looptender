import { createRequire } from "node:module";
import { readFileSync } from "node:fs";

const require = createRequire(import.meta.url);
const { JSDOM, VirtualConsole } = require(process.env.DOCK_JSDOM_DIR);
const { page, script, url, now, replies } = JSON.parse(readFileSync(process.argv[2], "utf8"));
export const errors = [];
export const posted = [];

const tag = '<script src="assets/studio.js" defer></script>';
if (!page.includes(tag) || !page.includes("</body>")) throw new Error("the Studio page no longer loads assets/studio.js as this test expects");
const inline = `<script>${script.replaceAll("</script", "<\\/script")}</script></body>`;
const html = page.replace(tag, "").replace("</body>", () => inline);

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
    window.fetch = async (target, init = {}) => {
      const { pathname } = new URL(target, url);
      const posting = init.method === "POST";
      if (posting) posted.push({ path: pathname, body: JSON.parse(init.body) });
      const body = replies[posting ? `POST ${pathname}` : pathname];
      return { ok: body !== undefined, status: body === undefined ? 404 : 200, headers: new Headers(), json: async () => JSON.parse(JSON.stringify(body)), text: async () => JSON.stringify(body) };
    };
  },
});

export const { document } = dom.window;
export const until = async (what, ready) => {
  for (let i = 0; i < 500; i++) {
    const found = ready();
    if (found) return found;
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
  throw new Error(`${what} did not appear: ${errors.join("; ")}\n${document.querySelector("main, body")?.textContent}`);
};
export const text = (root, selector) => root.querySelector(selector)?.textContent ?? "";

await until("the page", () => document.readyState === "complete");
