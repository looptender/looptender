import { document, errors, posted, text, until } from "./studio_page.mjs";

const { loop, rank, value } = JSON.parse(process.argv[3]);
const card = await until("the loop's switch-at field", () => {
  const found = document.querySelector(`[data-route-loop="${loop}"]`);
  return found?.querySelector(`[data-route-switch-input="${rank}"]`) && found;
});
const fields = [...card.querySelectorAll("[data-route-switch-input]")];
const saved = fields.map((field) => field.value);
fields.find((field) => field.dataset.routeSwitchInput === String(rank)).value = value;
card.querySelector(`[data-route-switch-save="${rank}"]`).click();
const confirm = document.getElementById("review-confirm");
await until("the review", () => !confirm.disabled);
const summary = text(document, "#review-summary");
confirm.click();
await until("the confirmation", () => posted.length === 2);
console.log(JSON.stringify({ saved, summary, posted, errors }));
process.exit(0);
