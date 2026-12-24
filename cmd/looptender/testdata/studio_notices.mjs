import { readFileSync } from "node:fs";
import { document, errors, until } from "./studio_page.mjs";

const window = document.defaultView;
const { later } = JSON.parse(readFileSync(process.argv[2], "utf8"));
const posted = [];
window.Notification = class {
  static permission = "granted";
  constructor(title, { body }) {
    posted.push(body);
  }
  addEventListener() {}
};
const rows = () => [...document.querySelectorAll("[data-notify-notices] li")].map((row) => row.firstChild.textContent);

await until("the recent notices", () => rows().length > 0);
const before = posted.length;
const next = new window.DOMParser().parseFromString(later, "text/html").getElementById("board-meta");
window.noteNotices(next);
await until("the new notification", () => posted.length > 0);
await until("the recent notices", () => rows().length > 0);
console.log(JSON.stringify({ before, posted, recent: rows(), errors }));
process.exit(0);
