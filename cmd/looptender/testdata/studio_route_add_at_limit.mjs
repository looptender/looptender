import { document, errors, posted, text, until } from "./studio_page.mjs";

const { account, model, limit, at } = JSON.parse(process.argv[3]);
const open = await until("Add route", () => document.querySelector('[data-route-add-open="standard"]'));
open.click();
const form = document.querySelector('[data-route-add-form="standard"]');
form.elements.account.value = account;
form.elements.model.value = model;
form.elements.limit.value = limit;
form.elements.at.value = at;
form.querySelector('[data-route-add-review="standard"]').click();
await until("the review", () => !document.getElementById("review-confirm").disabled);

const section = document.getElementById("review-at-limit");
const rows = [...section.querySelectorAll("#review-at-limit-loops > li")].map((row) => ({
  loop: text(row, ".review-at-limit-loop"),
  line: text(row, ".chip"),
  note: text(row, ".note-pop"),
  problem: text(row, ".review-at-limit-problem"),
}));
console.log(JSON.stringify({ heading: text(section, "h3"), hidden: section.hidden, rows, posted, errors }));
process.exit(0);
