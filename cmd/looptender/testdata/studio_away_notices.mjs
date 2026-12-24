import { document, errors, text, until } from "./studio_page.mjs";

const open = document.createElement("button");
open.dataset.awayOpen = "summary";
document.body.append(open);
open.click();
await until("the away summary", () => document.querySelector("#away-summary-body .away-foot"));

const rows = (id) =>
  [...document.querySelectorAll(`#${id} .away-row-item`)].map((row) => ({
    main: text(row, ".away-row-main"),
    meta: text(row, ".away-row-meta"),
    note: text(row, ".note-pop"),
  }));
console.log(JSON.stringify({ title: text(document, "#away-summary-title"), heading: text(document, "#away-permissions h3"), notices: rows("away-permissions"), telegram: rows("away-telegram"), errors }));
process.exit(0);
