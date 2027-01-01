// Runs the real dock.js in jsdom against the data the panel server sends, with
// every loop state and optional field the server can send put into it, and
// fails on any exception while rendering any page.
//
//   node dock_page_check.mjs <dir>     (dir holds dock.js, index.html and fixture.json)
//
// jsdom comes from DOCK_JSDOM_DIR, the directory of the jsdom package.
import { createRequire } from "node:module";
import { readFileSync } from "node:fs";
import http from "node:http";

const require = createRequire(import.meta.url);
const { JSDOM, VirtualConsole } = require(process.env.DOCK_JSDOM_DIR);
const dir = process.argv[2];
// The page catches a render exception and shows a banner; the test records the
// exception itself so a failure says what threw.
const source = readFileSync(`${dir}/dock.js`, "utf8");
const marker = "} catch (err) {\n      retainedRouteEditor = null;";
if (!source.includes(marker)) throw new Error("dock.js no longer has the render catch this test records the exception from: update the test");
const js = source.replace(marker, "} catch (err) {\n      window.__renderError = err;\n      retainedRouteEditor = null;");
const html = readFileSync(`${dir}/index.html`, "utf8");
const fixture = JSON.parse(readFileSync(`${dir}/fixture.json`, "utf8"));
fixture.server = { ...fixture.server, personActions: true };

const clone = (x) => JSON.parse(JSON.stringify(x));

// The loop fields the variants below set or delete. Each must be listed in
// dock_page_variant_keys.json, which a Go test checks against dockLoop's JSON
// tags, so a renamed field cannot leave a variant testing nothing.
const listed = new Set(JSON.parse(readFileSync(new URL("./dock_page_variant_keys.json", import.meta.url), "utf8")));
const unlisted = new Set();
function paths(prefix, v, out) {
  out.push(prefix);
  const items = Array.isArray(v) ? v : [v];
  for (const it of items) if (it && typeof it === "object") for (const [k, x] of Object.entries(it)) paths(`${prefix}.${k}`, x, out);
}
function track(l) {
  return new Proxy(l, {
    set(o, k, v) { const p = []; paths(String(k), v, p); for (const x of p) if (!listed.has(x)) unlisted.add(x); o[k] = v; return true; },
    deleteProperty(o, k) { if (!listed.has(String(k))) unlisted.add(String(k)); delete o[k]; return true; },
  });
}
const failures = [];
const long = "A note that goes on. ".repeat(60);

// Variants of one loop: each is the loop as the server can send it.
const STATES = ["supervising", "waiting_for_you", "waiting_on_limit", "waiting_on_network", "checks_failing", "not_checked_recently", "outside_hours", "paused", "stopped", "finished", "off", "unknown"];
const variants = [];
for (const s of STATES) variants.push([`state ${s}`, (l) => { l.state = s; l.phrase = s; }]);
variants.push(["failed lane", (l) => { l.lanesFailed = "2 lanes failed"; }]);
variants.push(["finished with a failed lane and a provider and model", (l) => { l.state = "finished"; l.phrase = "Finished"; l.lanesFailed = "2 lanes failed"; l.provider = "claude-code"; l.model = "example-model"; }]);
variants.push(["finished with a provider and no model", (l) => { l.state = "finished"; l.phrase = "Finished"; l.provider = "codex"; delete l.model; }]);
variants.push(["failed lane with a provider", (l) => { l.lanesFailed = "1 lane failed"; l.provider = "codex"; l.model = "m"; }]);
variants.push(["no provider, no model", (l) => { delete l.provider; delete l.model; }]);
variants.push(["provider without model", (l) => { l.provider = "claude-code"; delete l.model; }]);
variants.push(["provider and model", (l) => { l.provider = "claude-code"; l.model = "example-model"; }]);
variants.push(["moved and held", (l) => { l.state = "waiting_for_you"; l.phrase = "Moved: resume to start"; l.moved = { held: true, text: "Moved to its new thread. Resuming it is the one action needed." }; }]);
variants.push(["moved, not held", (l) => { l.moved = { held: false, text: "Moved to its new thread; its first check there has not run yet." }; }]);
variants.push(["unsupervised", (l) => { l.state = "not_checked_recently"; l.phrase = "Not checked recently"; }]);
variants.push(["limit wait, not passed", (l) => { l.limitWait = { passed: false, resetsAt: "2030-01-05T12:00:00Z", text: [{ t: "Provider limit resets in 5 days" }] }; }]);
variants.push(["limit wait, passed", (l) => { l.limitWait = { passed: true, resetsAt: "2030-01-01T12:00:00Z", text: [{ t: "Provider limit reset" }] }; }]);
variants.push(["no limit wait", (l) => { delete l.limitWait; }]);
variants.push(["next check unknown with detail", (l) => { l.nextCheck = { availability: "unknown", detail: "the last check ran 9 min ago" }; }]);
variants.push(["next check known", (l) => { l.nextCheck = { availability: "known", text: [{ t: "in 5 minutes" }] }; }]);
variants.push(["next check in progress", (l) => { l.nextCheck = { availability: "in_progress", phrase: "A check is running" }; }]);
variants.push(["checked by ticks, paused", (l) => { l.state = "paused"; l.phrase = "Paused"; l.checkedBy = { kind: "ticks", text: "Checked by ticks from a scheduler that is not recorded." }; }]);
variants.push(["checked by nothing", (l) => { l.checkedBy = { kind: "none", text: "Nothing is on record to check it." }; }]);
variants.push(["fresh: updated", (l) => { l.buildFreshness = { state: "updated", text: "Updated 2 h ago", detail: "Installed 22 Nov 10:00 \u00B7 was v0.1.0 \u00B7 now v0.2.0" }; }]);
variants.push(["fresh: pending", (l) => { l.buildFreshness = { state: "pending", text: "Update pending \u00B7 switches at next check" }; }]);
variants.push(["fresh: older, paused", (l) => { l.state = "paused"; l.phrase = "Paused"; l.buildFreshness = { state: "older", text: "Older build \u00B7 restart the supervisor to update", detail: "Runs v0.1.0.", action: "Run this, then start supervision again the way it was started.", command: "looptender daemon-shutdown -c CONFIG" }; }]);
variants.push(["fresh: different, no command", (l) => { l.buildFreshness = { state: "different", text: "Different build from the installed one", detail: "Runs v0.1.0; installed v0.2.0.", action: "Stop its process, then start supervision again." }; }]);
variants.push(["fresh: none", (l) => { delete l.buildFreshness; }]);
variants.push(["observed never woken", (l) => { l.observed = true; l.observedWakes = false; l.observedNote = "Observed, never woken: looptender reads this session's tier-0 sessionpipe events and never sends to, wakes, re-prompts or stops it."; l.can = ["pause"]; }]);
variants.push(["observed wake_only with held wake", (l) => { l.observed = true; l.observedWakes = true; l.observedNote = "Observed, woken only when idle: looptender wakes it through sessionpipe ask when idle."; l.can = ["pause", "resume"]; l.sessionpipeWake = { since: "2030-01-01T00:00:00Z", forSeconds: 0, held: true, outcome: "refused", code: "folder", until: "2030-01-01T01:00:00Z", text: "last wake refused: folder, next attempt after 2030-01-01T01:00:00Z or the session's next turn; nothing is sent until then" }; }]);
variants.push(["long detail", (l) => { l.detail = long; }]);
variants.push(["cortex linked", (l) => { l.cortex = { slug: "example-app", state: "linked", linkedCount: 3, targetCount: 3, changedAt: "2030-01-01T00:00:00Z" }; }]);
variants.push(["cortex drifted", (l) => { l.cortex = { slug: "example-app", state: "drifted", linkedCount: 1, driftedCount: 1, targetCount: 2, changedAt: "2030-01-01T00:00:00Z" }; }]);
variants.push(["cortex unlinked", (l) => { l.cortex = { slug: "example-app", state: "unlinked" }; }]);
variants.push(["cortex missing", (l) => { l.cortex = { slug: "example-app", state: "missing" }; }]);
variants.push(["cortex absent", (l) => { delete l.cortex; }]);
const timingView = (over) => ({ switch: "on", own: "on", active: true, reservePercent: 15, reserve: "15%",
  preview: { hours: 168, up: 2, down: 1, back: 2, stepHours: 9, now: "stay", caveats: ["From recorded readings only, as if timing had been on, on the first route, with nothing holding the loop."] },
  changes: [{ setting: "reserve", from: "10%", to: "15%", caller: "person", via: "panel", at: "2030-01-01T00:00:00Z" }, { setting: "switch", from: "off", to: "on", caller: "bb_thread", via: "command", at: "2029-12-31T00:00:00Z" }], ...over });
variants.push(["timing on", (l) => { l.timing = timingView({}); }]);
variants.push(["timing off by the switch", (l) => { l.timing = timingView({ switch: "off", active: false }); }]);
variants.push(["timing switch unreadable, can't tell", (l) => { l.timing = timingView({ switch: "unreadable", active: false, preview: { cantTell: "no_reading", hours: 0, up: 0, down: 0, back: 0, stepHours: 0, caveats: ["No reading of a named window is recorded yet."] }, changes: [], changesUnreadable: true }); }]);
variants.push(["timing without readings", (l) => { l.timing = timingView({ own: "off", active: false, preview: undefined, changes: [] }); }]);
variants.push(["timing absent", (l) => { delete l.timing; }]);

function scenario(mutateData) {
  const d = clone(fixture.dock);
  mutateData(d);
  return d;
}
const scenarios = [["the data as served", (d) => d]];
// All variants at once, as separate loops of one report.
scenarios.push(["every variant at once", (d) => {
  const base = d.loops[0];
  variants.forEach(([name, fn], i) => {
    const l = clone(base);
    l.key = "l" + (0xa00000000000 + i).toString(16);
    l.name = `variant-${i}`;
    fn(track(l));
    d.loops.push(l);
  });
}]);
// Each variant on every real loop, one report each.
for (const [name, fn] of variants) {
  scenarios.push([`${name} on every loop`, (d) => { for (const l of d.loops) fn(track(l)); }]);
}
// Long and awkward need notes.
scenarios.push(["long and awkward notes", (d) => {
  for (const n of d.needsYou || []) { n.note = long + " docs/reference/FILE.md http://localhost:8080/x " + "x".repeat(400); n.noteMasked = true; }
}]);
scenarios.push(["no needs", (d) => { d.needsYou = []; d.needsLine = "Nothing needs you"; d.allClear = true; }]);

const routes = ["#/", "#/versions", "#/usage", "#/routes", "#/accounts"];

async function render(name, data, checks = [], server = fixture.server, pages = routes) {
  const errors = [];
  const vc = new VirtualConsole();
  vc.on("jsdomError", (e) => errors.push(String(e.detail && e.detail.stack || e.message || e)));
  vc.on("error", (e) => errors.push(String(e)));
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1:1/s/token/", virtualConsole: vc });
  const w = dom.window;
  const body = { "api/v1/dock": data, "api/v1/server": server, "api/v1/usage": fixture.usage };
  w.fetch = async (url) => {
    const path = String(url).split("?")[0].replace(/^.*\/s\/[^/]+\//, "");
    const found = body[path];
    return { ok: found !== undefined, status: found !== undefined ? 200 : 404, json: async () => clone(found), text: async () => JSON.stringify(found) };
  };
  w.TextEncoder = TextEncoder;
  w.scrollTo = () => {};
  w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  w.Element.prototype.scrollIntoView = () => {};
  w.addEventListener("error", (e) => errors.push(String(e.error && e.error.stack || e.message)));
  w.addEventListener("unhandledrejection", (e) => errors.push(String(e.reason && e.reason.stack || e.reason)));
  w.eval(js);
  const tick = () => new Promise((r) => setTimeout(r, 15));
  await tick(); await tick();
  const keys = (data.loops || []).map((l) => l.key);
  for (const hash of [...pages, ...keys.map((k) => "#/loop/" + k)]) {
    w.__renderError = null;
    w.location.hash = hash;
    w.dispatchEvent(new w.Event("hashchange"));
    await tick();
    const pane = w.document.getElementById("pane");
    if (w.__renderError) errors.push(`${hash}: ${String(w.__renderError.stack || w.__renderError).split("\n").slice(0, 2).join(" | ")}`);
    else if (pane && /could not show the reply/.test(pane.textContent)) errors.push(`${hash}: the pane shows the render failure`);
    else if (pane && pane.children.length === 0) errors.push(`${hash}: the pane is empty`);
    for (const c of checks) {
      if (c.hash !== hash && !(c.hash === "loop" && hash.startsWith("#/loop/"))) continue;
      const bad = c.fn(w, hash);
      if (bad) errors.push(`${hash}: ${bad}`);
    }
  }
  w.close();
  for (const e of new Set(errors)) failures.push(`${name}: ${e.split("\n").slice(0, 3).join(" | ")}`);
}

const studioKey = fixture.dock.loops[0].key;
const studioLinks = new Map([
  ["#/", "studio/"],
  ["#/loop/" + studioKey, "studio/?loop=" + studioKey],
  ["#loop/" + studioKey, "studio/?loop=" + studioKey],
  ["#/loop/l000000000000", "studio/"],
  ["#/loop/" + studioKey + "?action=stop", "studio/"],
  ["#/accounts/" + "a".repeat(32), "studio/accounts"],
  ["#/accounts", "studio/accounts"],
  ["#/routes/r0123456789ab", "studio/routes"],
  ["#/versions", "studio/"],
  ["#/usage", "studio/"],
  ["#//example.com", "studio/"],
]);
const studioData = scenario(d => { d.loops = d.loops.slice(0, 1); });
await render("embedded Studio", studioData, [...studioLinks].map(([hash, path]) => ({hash, fn(w) {
  const a = w.document.querySelector("header a#open-studio");
  if (!a || a.hidden || a.href !== "http://127.0.0.1:1/s/token/" + path || a.target) return "incorrect Studio link";
}})), {...fixture.server, servedBy: "panel", embeddedStudio: true}, [...studioLinks.keys()]);
for (const server of [{servedBy: "dock"}, {servedBy: "panel"}, {servedBy: "dock", embeddedStudio: true}]) {
  await render("without embedded Studio", studioData, [{hash:"#/", fn(w) {
    const a = w.document.querySelector("#open-studio");
    if (a && (!a.hidden || a.hasAttribute("href"))) return "unexpected Studio link";
  }}], {...fixture.server, ...server}, ["#/"]);
}

for (const [name, fn] of scenarios) await render(name, scenario(fn));

// Measurement labels and source text remain readable without becoming HTML.
const originalMeasurement = fixture.usage.loops[0].measurement;
fixture.usage.loops[0].measurement = { details: ["Measured export <img src=x onerror=alert(1)>"], trend: ["example-model: input 100; cached input 60; uncached input 40"], avoided: "Observed avoided redundant actions: 1", estimate: ["Estimated mean 10 tokens per accepted unit; n=2; subscription quota unknown"] };
await render("usage measurement evidence", fixture.dock, [{hash:"#/usage", fn(w) {
  const p = w.document.querySelector("#pane");
  if (!p.textContent.includes("uncached input 40") || !p.textContent.includes("Observed avoided redundant actions: 1") || !p.textContent.includes("subscription quota unknown")) return "measurement evidence missing";
  if (p.querySelector("img[src=x]")) return "measurement source interpreted as markup";
}}]);
fixture.usage.loops[0].measurement = originalMeasurement;

// Lane disk tiles and a lane cleanup request card (fictional numbers).
await render("lane disk", scenario((d) => {
  d.laneDisk = { usedBytes: 16106127360, reclaimableBytes: 12884901888, used: "15 GiB", reclaimable: "12 GiB", loops: 2, measuredAt: "2030-03-04T11:00:00Z" };
  d.handoffRequests = [{ id: "hreq_" + "0".repeat(32), kind: "lane-cleanup", predecessor: "Example loop", predecessorSlug: "example-loop", createdAt: "2030-03-04T11:00:00Z", expiresAt: "2030-03-05T11:00:00Z", digest: "0".repeat(64), summary: "Free 12 GiB from Example loop's finished lanes: 3 worktrees, 4 caches.", actionNote: "Approving re-checks each item." }];
}), [{ hash: "#/", fn(w) {
  const tiles = [...w.document.querySelectorAll(".stat-tile")].map((n) => n.textContent).join(" | ");
  if (!tiles.includes("15 GiBlane disk") || !tiles.includes("12 GiBreclaimable")) return "lane disk tiles missing: " + tiles;
  if (!w.document.querySelector("#pane").textContent.includes("Free lane disk \u00B7 Example loop")) return "lane cleanup card heading missing";
}}]);

// What the page shows, not only that it renders.
const text = (w, sel) => [...w.document.querySelectorAll(sel)].map((n) => n.textContent).join(" | ");
const outsideDetails = (w, re) => [...w.document.querySelectorAll("#pane p, #pane div")].some((n) => re.test(n.textContent) && !n.closest("details"));
const target = (d, fn) => { const l = d.loops[0]; fn(track(l)); return l; };
const expectations = [
  ...[
    ["permission_observed", "The runner saw a permission request or a question during this turn. No request is saved for a reply. Cancellation delivery and the turn result are unknown."],
    ["unavailable", "Permission history for this turn is unavailable."],
    ["private-permission-canary", ""],
    [undefined, ""],
  ].map(([history, expected]) => ["historical permission " + history, (d) => target(d, (l) => { l.permissionHistory = history; }),
    [{ hash: "loop", fn: (w, h) => {
      if (!h.endsWith(fixture.dock.loops[0].key)) return null;
      const line = w.document.querySelector("#pane .permission-history");
      return (line?.textContent || "") === expected && !line?.querySelector("button,a") && !text(w, "#pane").includes("private-permission-canary") ? null : "incorrect historical permission detail";
    } }]]),
  ["a paused loop's long limit wait, with the deadline and hold notes, is shown outside the folds", (d) => target(d, (l) => {
    l.state = "paused"; l.phrase = "Paused";
    l.limitWait = { passed: false, text: [{ t: "Provider limit resets in 5 days" }], note: [{ t: "The reset falls after this loop's deadline: the loop will be held by the deadline on its first check after it, before this wait can end. The loop is held (paused), so it observes and sends nothing." }] };
  }), [{ hash: "loop", fn: (w, h) => h.endsWith(target(clone(fixture.dock), () => {}).key) ? (outsideDetails(w, /reset falls after this loop's deadline/) ? null : "the deadline note is not shown outside the folds") : null }]],
  ["a wake-policy warning is shown", (d) => target(d, (l) => { l.wakePolicy = [{ t: "Its prompt file is hand-edited, so it is sent exactly as written. `looptender prompt-policy show` says more." }]; }),
    [{ hash: "loop", fn: (w, h) => h.endsWith(fixture.dock.loops[0].key) ? (/hand-edited/.test(text(w, "#pane .wake-policy")) ? null : "the wake-policy warning is not shown") : null }]],
  ["the provider header says the model is not configured", (d) => target(d, (l) => { l.provider = "claude-code"; delete l.model; }),
    [{ hash: "loop", fn: (w, h) => h.endsWith(fixture.dock.loops[0].key) ? (/Configured provider: claude-code · model not configured/.test(text(w, "#pane .build-line")) ? null : "the provider header is not the agreed wording") : null }]],
  ["a wait that is in effect is not tagged Reached", (d) => target(d, (l) => { l.limitWait = { passed: false, text: [{ t: "Provider limit resets in 5 days" }] }; l.limits = [{ label: "Time without Git progress", text: [{ t: "26 h of 24 h" }], reached: true }]; l.noProgress = { availability: "clear", text: "Progress: Clear", lines: [] }; l.hold = { state: "held", phrase: "Held" }; }),
    [{ hash: "loop", fn: (w, h) => { if (!h.endsWith(fixture.dock.loops[0].key)) return null; const t = text(w, "#pane"); return /In effect/.test(t) && /no-progress limit is reached/.test(t) ? null : "the wait tag or the progress note is wrong: " + t.slice(0, 200); } }]],
  ["a paused loop checked by ticks says how it is checked on its page and in the tree", (d) => target(d, (l) => { l.state = "paused"; l.phrase = "Paused"; l.checkedBy = { kind: "ticks", text: "Checked by ticks from a scheduler not on record." }; }),
    [{ hash: "loop", fn: (w, h) => h.endsWith(fixture.dock.loops[0].key) ? (/Checked by ticks/.test(text(w, "#pane .checked-by")) ? null : "the loop page does not say how the loop is checked") : null },
     { hash: "#/", fn: (w) => (/Checked by ticks/.test(text(w, "#pane .work-tree")) ? null : "the Overview tree does not say how the loop is checked") }]],
  ["a paused loop that still waits for a person has the needs-you pill on its page and in the picker", (d) => target(d, (l) => { l.state = "paused"; l.phrase = "Paused \u00B7 also waiting for you"; l.alsoWaiting = "A question is open."; }),
    [{ hash: "loop", fn: (w, h) => h.endsWith(fixture.dock.loops[0].key) ? (w.document.querySelector("#pane .state.tone-attn") ? null : "the loop page's pill is not the needs-you tone") : null },
     { hash: "#/", fn: (w) => (w.document.querySelector("#picker .dot-attn") ? null : "the picker row is not the attention dot") }]],
  ["an older daemon's loop shows the state, the detail and the command as text, with no button", (d) => { d.buildFreshness = { text: "Build v0.2.0 installed 3 h ago \u00B7 1 supervisor on it \u00B7 1 older", onIt: 1, notOnIt: 1 }; return target(d, (l) => { l.buildFreshness = { state: "older", text: "Older build \u00B7 restart the supervisor to update", detail: "Runs v0.1.0.", action: "Run this, then start supervision again the way it was started.", command: "looptender daemon-shutdown -c CONFIG" }; }); },
    [{ hash: "loop", fn: (w, h) => h.endsWith(fixture.dock.loops[0].key) ? (/Older build \u00B7 restart the supervisor to update/.test(text(w, "#pane .fresh-line")) && /looptender daemon-shutdown -c CONFIG/.test(text(w, "#pane .fresh-command code")) && /start supervision again/.test(text(w, "#pane .fresh-action")) && !/Restart|Resume|Update now/i.test(text(w, "#pane button")) ? null : "the older build is not worded, or a button offers a restart: " + text(w, "#pane")) : null },
     { hash: "#/", fn: (w) => (/Build v0.2.0 installed 3 h ago/.test(w.document.getElementById("build-pill")?.title || "") && /Older build/.test(text(w, "#pane .work-tree .fresh")) ? null : "the version badge's tooltip lacks the build line, or the loop lacks its chip") }]],
  ["an up-to-date loop's chip is just the version, and a loop with no state shows no chip", (d) => target(d, (l) => { l.buildFreshness = { state: "current", text: "v0.2.0" }; }),
    [{ hash: "#/", fn: (w) => (text(w, "#pane .work-tree .fresh") === "v0.2.0" ? null : "the chip is not just the version: " + text(w, "#pane .work-tree .fresh")) }]],
  ["no freshness, no chip and no summary", (d) => target(d, (l) => { delete l.buildFreshness; }),
    [{ hash: "#/", fn: (w) => (!w.document.querySelector("#pane .fresh") && !w.document.querySelector("#pane .fresh-summary") ? null : "a chip or summary appeared with nothing known") }]],
  ["a waiting kind or by that is an Object.prototype name says nothing, not a function's source", (d) => {
    for (const [i, name] of ["constructor", "toString", "__proto__", "hasOwnProperty", "valueOf"].entries()) {
      const l = d.loops[i % d.loops.length];
      l.waiting = { kind: i % 2 ? "held" : name, by: i % 2 ? name : "terminal", reason: "r", since: "2030-01-01T00:00:00Z", sinceEvidence: "hold_recorded" };
    }
    return d;
  },
    [{ hash: "#/", fn: (w) => { const t = text(w, "#pane .work-tree"); return /function|\[object|native code|\{\s*\}|undefined|NaN/.test(t) ? "a prototype name printed garbage: " + t.match(/.{0,40}(function|\[object|native code|undefined|NaN).{0,40}/)[0] : null; } }]],
  ["the Overview tree names an unsupervised loop", (d) => target(d, (l) => { l.state = "not_checked_recently"; l.phrase = "Not supervised"; }),
    [{ hash: "#/", fn: (w) => (/Not supervised/.test(text(w, "#pane .work-tree")) ? null : "no 'Not supervised' row in the Overview tree") }]],
  ["an observed never-woken loop renders its plain label, observedNote and checking action labels", (d) => target(d, (l) => {
    l.observed = true; l.observedWakes = false;
    l.observedNote = "Observed, never woken: looptender reads this session's tier-0 sessionpipe events and never sends to, wakes, re-prompts or stops it.";
    l.can = ["pause", "resume"];
  }),
    [{ hash: "#/", fn: (w) => (/Observed, never woken/.test(text(w, "#pane .work-tree .work-observed")) && /never sends to, wakes/.test(text(w, "#pane .work-tree .observed-note")) ? null : "the Overview row lacks the observed label or note") },
     { hash: "loop", fn: (w, h) => {
       if (!h.endsWith(fixture.dock.loops[0].key)) return null;
       const head = text(w, "#pane .pane-head .work-observed");
       const note = text(w, "#pane .observed-note");
       const acts = [...w.document.querySelectorAll("#pane .change-buttons button")].map((b) => b.textContent);
       if (head !== "Observed, never woken") return "loop page heading lacks 'Observed, never woken': " + head;
       if (!/never sends to, wakes/.test(note)) return "loop page lacks observedNote near routes: " + note;
       if (!acts.includes("Pause checking\u2026") || !acts.includes("Resume checking\u2026") || acts.some((a) => /Stop/.test(a))) return "unexpected observed buttons: " + JSON.stringify(acts);
       return null;
     } }], { ...fixture.server, changes: "on", form: "form-value" }],
  ["an observed wake_only loop renders its wake_only label and outstanding wake line", (d) => target(d, (l) => {
    l.observed = true; l.observedWakes = true;
    l.observedNote = "Observed, woken only when idle: looptender wakes it through sessionpipe ask when it is between turns.";
    l.sessionpipeWake = { since: "2030-01-01T00:00:00Z", forSeconds: 0, held: true, outcome: "refused", code: "folder", until: "2030-01-01T01:00:00Z", text: "last wake refused: folder, next attempt after 2030-01-01T01:00:00Z or the session's next turn; nothing is sent until then" };
  }),
    [{ hash: "#/", fn: (w) => (/Observed, woken only when idle/.test(text(w, "#pane .work-tree .work-observed")) && /Wake: last wake refused: folder/.test(text(w, "#pane .work-tree .sessionpipe-wake")) ? null : "the Overview row lacks the wake_only label or wake line") },
     { hash: "loop", fn: (w, h) => h.endsWith(fixture.dock.loops[0].key) ? (/Observed, woken only when idle/.test(text(w, "#pane .pane-head .work-observed")) && /Wake: last wake refused: folder/.test(text(w, "#pane .sessionpipe-wake")) ? null : "loop page lacks wake_only label or wake line") : null }]],
  ["3-day inactive and archived loops fold into a collapsible group with archive and unarchive controls", (d) => {
    const old = d.loops[0];
    old.inactive = true;
    old.can = ["pause", "stop", "archive"];
    const arch = d.loops[1];
    arch.state = "archived";
    arch.phrase = "Archived";
    arch.pickerState = "Archived";
    arch.archived = { at: "2030-01-01T00:00:00Z", hold: "paused" };
    arch.can = ["unarchive"];
    return d;
  },
    [{ hash: "#/", fn: (w) => {
      // Inactive and Archived are separate collapsed sections, in that order.
      const secs = [...w.document.querySelectorAll("#pane .work-older")];
      const inactive = secs.find((x) => x.dataset.section === "inactive-folded"), archived = secs.find((x) => x.dataset.section === "archived-folded");
      if (!inactive || !archived || secs.indexOf(inactive) > secs.indexOf(archived)) return "inactive and archived are not separate sections in order";
      const sums = secs.map((x) => x.querySelector(".work-older-summary").textContent);
      const btns = (x) => [...x.querySelectorAll(".work-quick-actions button")].map((b) => b.textContent);
      return sums.includes("Inactive (1)") && sums.includes("Archived (1)") && btns(inactive).includes("Archive\u2026") && btns(archived).includes("Unarchive\u2026")
        ? null : "sections missing expected summary or buttons: " + JSON.stringify(sums) + " " + JSON.stringify(btns(inactive)) + JSON.stringify(btns(archived));
    } },
     { hash: "loop", fn: (w, h) => {
       if (h.endsWith(fixture.dock.loops[0].key)) {
         const acts = [...w.document.querySelectorAll("#pane .change-buttons button")].map((b) => b.textContent);
         return acts.includes("Archive\u2026") && /Auto-folded/.test(text(w, "#pane .work-inactive-note")) ? null : "inactive loop detail missing Archive or note";
       }
       if (h.endsWith(fixture.dock.loops[1].key)) {
         const acts = [...w.document.querySelectorAll("#pane .change-buttons button")].map((b) => b.textContent);
         return JSON.stringify(acts) === JSON.stringify(["Unarchive\u2026"]) ? null : "archived loop detail buttons: " + JSON.stringify(acts);
       }
       return null;
     } }], { ...fixture.server, changes: "on", form: "form-value" }],
  ["unconfigured router renders nothing on the Overview", (d) => { delete d.router; return d; },
    [{ hash: "#/", fn: (w) => (!w.document.querySelector("#pane .router-card") ? null : "router card appeared when report.router was absent") }]],
  ["null router renders nothing on the Overview", (d) => { d.router = null; return d; },
    [{ hash: "#/", fn: (w) => (!w.document.querySelector("#pane .router-card") ? null : "router card appeared when report.router was null") }]],
  ["configured answering router renders status, counts, and service without warning", (d) => {
    d.router = { directory: "private", answering: true, enabled: true, pointedCount: 2, service: "loaded" };
    return d;
  },
    [{ hash: "#/", fn: (w) => {
      const card = w.document.querySelector("#pane .router-card");
      if (!card) return "router card missing when configured";
      if (card.classList.contains("is-attn") || card.querySelector(".router-warning")) return "unexpected warning when router is answering";
      const t = card.textContent;
      return /Account Router/.test(t) && /Answering/.test(t) && /Enabled/.test(t) && /2 pointed/.test(t) && /service loaded/.test(t)
        ? null : "answering router card missing expected fields: " + t;
    } }]],
  ["configured router enabled/pointed while not answering renders advisory warning", (d) => {
    d.router = { directory: "private", answering: false, enabled: true, pointedCount: 1, service: "not_installed" };
    return d;
  },
    [{ hash: "#/", fn: (w) => {
      const card = w.document.querySelector("#pane .router-card");
      if (!card) return "router card missing when configured";
      if (!card.classList.contains("is-attn")) return "missing is-attn class on not-answering router card";
      const warn = text(w, "#pane .router-card .router-warning");
      const t = card.textContent;
      return /Not answering/.test(t) && /Enabled/.test(t) && /1 pointed/.test(t) && /service not installed/.test(t) && /socket is not answering/.test(warn)
        ? null : "not-answering router card missing expected fields or warning: " + t;
    } }]],
  ["loop detail renders neutral Cortex Linked pill, leaves Overview untouched, and leaks zero paths", (d) => target(d, (l) => {
    l.cortex = { slug: "example-app", state: "linked", linkedCount: 3, targetCount: 3, changedAt: "2030-01-01T00:00:00Z" };
  }),
    [{ hash: "#/", fn: (w) => (!w.document.querySelector("#pane .now-cortex") && !/\bCortex\b/.test(text(w, "#pane")) ? null : "Overview unexpectedly rendered Cortex UI") },
     { hash: "loop", fn: (w, h) => {
       if (!h.endsWith(fixture.dock.loops[0].key)) return null;
       const row = w.document.querySelector("#pane .now-cortex");
       if (!row) return "loop detail missing .now-cortex row";
       const pill = row.querySelector(".cortex-pill");
       if (!pill || !pill.classList.contains("ui-badge-plain") || pill.classList.contains("ui-badge-good")) return "linked Cortex pill must be neutral (ui-badge-plain), not green";
       const t = row.textContent;
       if (!/Cortex/.test(t) || !/Linked \(3 targets\)/.test(t) || !/Project example-app/.test(t)) return "unexpected linked Cortex copy: " + t;
       if (/\/Users\/|\/home\/|registry\.json/.test(t)) return "Cortex row leaked filesystem path or filename: " + t;
       return null;
     } }]],
  ["loop detail renders calm Cortex Drifted pill with link hint and omits row when absent", (d) => {
    target(d, (l) => { l.cortex = { slug: "example-app", state: "drifted", linkedCount: 1, driftedCount: 1, targetCount: 2, changedAt: "2030-01-01T00:00:00Z" }; });
    if (d.loops[1]) delete track(d.loops[1]).cortex;
    return d;
  },
    [{ hash: "#/", fn: (w) => (!w.document.querySelector("#pane .now-cortex") ? null : "Overview unexpectedly rendered Cortex row on drifted loop") },
     { hash: "loop", fn: (w, h) => {
       if (h.endsWith(fixture.dock.loops[0].key)) {
         const row = w.document.querySelector("#pane .now-cortex");
         if (!row) return "drifted loop missing .now-cortex row";
         const pill = row.querySelector(".cortex-pill");
         if (!pill || !pill.classList.contains("ui-badge-attn")) return "drifted Cortex pill missing calm warning tone (ui-badge-attn)";
         const t = row.textContent;
         if (!/Drifted \(1 unlinked\)/.test(t) || !/Run looptender cortex link/.test(t)) return "unexpected drifted Cortex copy: " + t;
         return null;
       }
       if (fixture.dock.loops[1] && h.endsWith(fixture.dock.loops[1].key)) {
         return !w.document.querySelector("#pane .now-cortex") ? null : "loop without cortex unexpectedly rendered .now-cortex";
       }
       return null;
     } }]],
  ["timing reads as numbers with caveats in tooltips, and a read-only page offers no timing control", (d) => target(d, (l) => { l.timing = timingView({}); }),
    [{ hash: "loop", fn: (w, h) => {
      if (!h.endsWith(fixture.dock.loops[0].key)) return null;
      const box = w.document.querySelector("#pane .timing-panel");
      if (!box) return "loop page missing the timing panel";
      const t = box.textContent;
      if (!/Device/.test(t) || !/15%/.test(t) || !/\u2191 2 \u00B7 \u2193 1 \u00B7 \u21A9 2/.test(t) || !/9 h off first route/.test(t)) return "timing numbers missing: " + t;
      const tips = [...box.querySelectorAll(".timing-now > div")].map((x) => x.title).join(" ");
      if (!/as if timing had been on/.test(tips)) return "preview caveat not in a tooltip: " + tips;
      if (!/Reserve 10% \u2192 15% \u00B7 person \u00B7 panel/.test(t) || !/Switch off \u2192 on \u00B7 BB thread/.test(t)) return "changes not listed: " + t;
      if (box.querySelector("button, input")) return "a read-only page offers a timing control";
      return null;
    } }]],
  ["an agent's panel turns timing off and raises the reserve; on and lowering are a person's", (d) => target(d, (l) => { l.timing = timingView({ switch: "off", active: false }); }),
    [{ hash: "loop", fn: (w, h) => {
      if (!h.endsWith(fixture.dock.loops[0].key)) return null;
      const box = w.document.querySelector("#pane .timing-panel");
      const on = box && [...box.querySelectorAll("button")].find((b) => /Turn timing on/.test(b.textContent));
      if (!on || !on.disabled || !/Only a person/.test(on.title)) return "timing on is not held for a person";
      const range = box.querySelector('input[type="range"]');
      const review = [...box.querySelectorAll("button")].find((b) => /Review reserve/.test(b.textContent));
      if (!range || range.value !== "15" || !review || !review.disabled) return "reserve slider missing or not at the current value";
      range.value = "10"; range.dispatchEvent(new w.Event("input"));
      if (!review.disabled || !/Only a person can lower/.test(review.title)) return "lowering not held for a person";
      range.value = "25"; range.dispatchEvent(new w.Event("input"));
      if (review.disabled || !/25%/.test(box.querySelector(".timing-reserve output").textContent)) return "raising not offered";
      return null;
    } }], { ...fixture.server, changes: "on", form: "form-value", timing: "raise" }],
  ["a person's panel turns timing on; a controls-only panel offers off alone", (d) => target(d, (l) => { l.timing = timingView({ switch: "off", active: false }); }),
    [{ hash: "loop", fn: (w, h) => {
      if (!h.endsWith(fixture.dock.loops[0].key)) return null;
      const on = [...w.document.querySelectorAll("#pane .timing-panel button")].find((b) => /Turn timing on/.test(b.textContent));
      return on && !on.disabled ? null : "a person's panel holds timing on";
    } }], { ...fixture.server, changes: "on", form: "form-value", timing: "person" }],
  ["a controls-only panel offers timing off alone", (d) => target(d, (l) => { l.timing = timingView({}); }),
    [{ hash: "loop", fn: (w, h) => {
      if (!h.endsWith(fixture.dock.loops[0].key)) return null;
      const box = w.document.querySelector("#pane .timing-panel");
      const btns = [...box.querySelectorAll("button")].map((b) => b.textContent);
      return JSON.stringify(btns) === JSON.stringify(["Turn timing off\u2026"]) && !box.querySelector("input") ? null : "controls-only timing controls: " + JSON.stringify(btns);
    } }], { ...fixture.server, changes: "on", form: "form-value", timing: "off" }],
];
for (const [name, mutate, checks, server] of expectations) await render(name, scenario(mutate), checks, server || fixture.server);

// A failed render's banner ends with the next render that works: the Overview
// is made to throw (as it did on real data), then a page that renders is opened
// without a new read in between.
{
  const errors = [];
  const vc = new VirtualConsole(); vc.on("jsdomError", () => {});
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1:1/s/token/", virtualConsole: vc });
  const w = dom.window;
  w.fetch = async (url) => {
    const path = String(url).split("?")[0].replace(/^.*\/s\/[^/]+\//, "");
    const found = { "api/v1/dock": fixture.dock, "api/v1/server": fixture.server, "api/v1/usage": fixture.usage }[path];
    return { ok: found !== undefined, status: found !== undefined ? 200 : 404, json: async () => clone(found), text: async () => JSON.stringify(found) };
  };
  w.TextEncoder = TextEncoder; w.scrollTo = () => {}; w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} }); w.Element.prototype.scrollIntoView = () => {};
  const create = w.document.createElement.bind(w.document);
  let breakHome = true;
  w.document.createElement = (tag, ...rest) => {
    if (breakHome && w.location.hash.replace(/^#\/?/, "") === "" && ["details", "li", "dl"].includes(tag)) throw new Error("injected Overview failure");
    return create(tag, ...rest);
  };
  w.eval(js);
  const tick = () => new Promise((r) => setTimeout(r, 15));
  await tick(); await tick();
  const banner = () => w.document.getElementById("banner");
  if (banner().hidden || !/could not show the reply/.test(banner().textContent)) errors.push("the failed Overview did not raise the banner (the test needs it)");
  w.location.hash = "#/versions"; w.dispatchEvent(new w.Event("hashchange")); await tick();
  if (!banner().hidden) errors.push("the failure banner outlived the page that rendered");
  w.close();
  for (const e of errors) failures.push("banner: " + e);
}

// Notifications: the first read is a baseline, a later read adds each new id once,
// a repeat adds nothing, many that share a group are one line with the group's real
// total, an ended hold is listed, no browser notification is made without the person's
// click, the choices are the server's shared ones (they survive a reload and are saved
// through the notify route), a menu that is already notifying keeps the browser quiet,
// an opened list stays open, and a click on a notification focuses the loop.
async function notifyScenario(label, setup) {
  const errors = [];
  const vc = new VirtualConsole(); vc.on("jsdomError", () => {});
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1:1/s/token/", virtualConsole: vc });
  const w = dom.window;
  const n = (id, kind, text, extra = {}) => ({ id, kind, severity: "high", loop: "l000000000001", name: "example-api", text, since: "2030-01-01T00:00:00Z", group: kind, groupText: "{n} loops are held for you.", ...extra });
  const env = { notices: [n("a", "needs_you", "example-api is held for you.")], complete: true, shared: { kinds: { needs_you: true, limit: true, supervisor_gone: true, lane_failed: false, hold: false, install: false, disk: false, bound: false }, browser: false, menu: { notifying: false } }, saved: [], made: [] };
  w.fetch = async (url, opts) => {
    const path = String(url).split("?")[0].replace(/^.*\/s\/[^/]+\//, "");
    if (opts && opts.method === "POST" && path === "api/v1/notify") {
      const b = JSON.parse(opts.body); env.saved.push(b);
      if (b.browser !== undefined) env.shared.browser = b.browser; else env.shared.kinds[b.kind] = b.on;
      return { ok: true, status: 200, json: async () => clone(env.shared), text: async () => "" };
    }
    const d = clone(fixture.dock); d.notices = clone(env.notices); d.complete = env.complete; d.notify = clone(env.shared);
    const server = { ...clone(fixture.server), notifyForm: "form-value" };
    const found = { "api/v1/dock": d, "api/v1/server": server, "api/v1/usage": fixture.usage }[path];
    return { ok: found !== undefined, status: found !== undefined ? 200 : 404, json: async () => clone(found), text: async () => JSON.stringify(found) };
  };
  w.Notification = function (title, o) { this.title = title; this.body = o && o.body; this.close = () => {}; env.made.push(this); };
  w.Notification.permission = "default";
  w.Notification.requestPermission = async () => { w.Notification.permission = "granted"; return "granted"; };
  w.TextEncoder = TextEncoder; w.scrollTo = () => {}; w.focus = () => {}; w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} }); w.Element.prototype.scrollIntoView = () => {};
  if (setup) setup(env, w);
  w.eval(js);
  const tick = () => new Promise((r) => setTimeout(r, 25));
  const settle = async () => { await tick(); await tick(); await tick(); await tick(); };
  const read = async () => { w.document.getElementById("refresh").click(); await settle(); };
  const area = () => w.document.querySelector("#pane .notices");
  const button = (text) => [...w.document.querySelectorAll("#pane .notices button")].find((b) => b.textContent === text);
  await settle();
  return { w, env, n, read, area, button, settle, errors, fail: (m) => errors.push(`${label}: ${m}`) };
}

{
  const t = await notifyScenario("notices");
  const { w, env, n, read, area, button, settle } = t;
  if (!area()) t.fail("the Overview has no notifications area");
  else if (/\d new/.test(area().textContent) || w.document.title.includes("new")) t.fail("the first read was not a baseline: " + w.document.title);
  button("Notify me").click(); await settle();
  if (JSON.stringify(env.saved) !== '[{"browser":true}]' || !env.shared.browser) t.fail("the browser choice was not saved through the server: " + JSON.stringify(env.saved));
  env.notices = [n("a", "needs_you", "example-api is held for you."), n("b", "limit", "example-docs stopped: usage limit until Fri 04:00.", { loop: "l000000000002" })];
  await read();
  if (env.made.length !== 1 || env.made[0].body !== "example-docs stopped: usage limit until Fri 04:00.") t.fail("one browser notification for the new event expected: " + JSON.stringify(env.made.map((x) => x.body)));
  if (!w.document.title.includes("1 new")) t.fail("the title does not count the unread event: " + w.document.title);
  // A click on it focuses the page on that loop.
  env.made[0].onclick(); if (w.location.hash !== "#/loop/l000000000002") t.fail("a click did not focus the loop: " + w.location.hash);
  w.location.hash = "#/"; w.dispatchEvent(new w.Event("hashchange")); await settle();
  await read(); await read();
  if (env.made.length !== 1) t.fail("a repeat read notified again");
  // One loop joins four already on one cause: the group is told by its real total.
  const g = (i) => n("g" + i, "limit", "example-" + i + " stopped.", { group: "limit.x", groupText: "{n} loops stopped: usage limit." });
  env.notices = env.notices.concat([1, 2, 3, 4].map(g)); await read();
  env.notices = env.notices.concat([g(5)]); await read();
  if (env.made.length !== 3 || env.made[1].body !== "4 loops stopped: usage limit." || env.made[2].body !== "5 loops stopped: usage limit.") t.fail("a group's count should be its real total: " + JSON.stringify(env.made.map((x) => x.body)));
  env.notices = env.notices.concat([n("c", "lane_failed", "example-api has a failed lane.")]); await read();
  if (env.made.length !== 3 || !/failed lane/.test(area().textContent)) t.fail("a quiet kind is listed and not pushed");
  env.notices = env.notices.concat([n("h", "hold", "example-api was held.", { endText: "example-api is no longer held." })]); await read();
  env.notices = env.notices.filter((x) => x.id !== "h"); env.complete = false; await read();
  if (/no longer held/.test(area().textContent)) t.fail("a cut-off read ended a hold");
  env.complete = true; await read();
  if (!/no longer held/.test(area().textContent)) t.fail("a complete read did not list the hold lifted");
  if ([...w.document.querySelectorAll("#pane .notices li")].length > 10) t.fail("more than ten listed");
  // A list the person opened stays open through the next read; it is not closed for them.
  area().open = true; area().dispatchEvent(new w.Event("toggle")); await read();
  if (!area().open) t.fail("a read closed the list the person had opened");
  area().open = false; area().dispatchEvent(new w.Event("toggle")); await read();
  if (area().open) t.fail("a read reopened a list the person closed with nothing new");
  // A choice is saved to the server, and a reload (a new page on the same server) shows it.
  const box = [...area().querySelectorAll("input[type=checkbox]")].find((c) => /disk/i.test(c.parentNode.textContent));
  box.checked = true; box.dispatchEvent(new w.Event("change")); await settle();
  if (!env.saved.some((x) => x.kind === "disk" && x.on === true)) t.fail("the choice was not saved: " + JSON.stringify(env.saved));
  // The host kind (this computer's session or load) is offered and on by default; it can be turned off.
  const hostBox = [...area().querySelectorAll("input[type=checkbox]")].find((c) => /session or load/.test(c.parentNode.textContent));
  if (!hostBox) t.fail("the host kind is not offered in the settings");
  else if (!hostBox.checked) t.fail("the host kind is not on by default");
  else if (![...area().querySelectorAll("input[type=checkbox]")].some((c) => /another model/.test(c.parentNode.textContent))) t.fail("the model step kind is not offered in the settings");
  else { hostBox.checked = false; hostBox.dispatchEvent(new w.Event("change")); await settle(); if (!env.saved.some((x) => x.kind === "host" && x.on === false)) t.fail("the host choice was not saved"); }
  w.close();
  for (const e of t.errors) failures.push("notices: " + e);
  // The reload: a new page against the same shared state remembers the choice and the browser opt-in.
  const again = await notifyScenario("reload", (e, win) => { e.shared = clone(env.shared); win.Notification.permission = "granted"; });
  const diskBox = [...again.area().querySelectorAll("input[type=checkbox]")].find((c) => /disk/i.test(c.parentNode.textContent));
  if (!diskBox || !diskBox.checked) again.fail("a reload lost the choice");
  if (!/Browser notifications are on/.test(again.area().textContent)) again.fail("a reload lost the browser opt-in");
  again.w.close();
  for (const e of again.errors) failures.push("notices: " + e);
}

{
  // The menu on this computer is notifying: the browser stays quiet and says why.
  const t = await notifyScenario("menu notifying", (e) => { e.shared.browser = true; e.shared.menu = { notifying: true }; });
  const { w, env, n, read, area } = t;
  w.Notification.permission = "granted";
  await read();
  env.notices = env.notices.concat([n("b", "limit", "example-docs stopped: usage limit.")]); await read();
  if (env.made.length !== 0) t.fail("the browser notified while the menu does: " + JSON.stringify(env.made.map((x) => x.body)));
  if (!/menu on this computer is already notifying/.test(area().textContent)) t.fail("the page does not say the menu is notifying");
  if (!/usage limit/.test(area().textContent)) t.fail("the list stopped filling");
  w.close();
  for (const e of t.errors) failures.push("notices: " + e);
}

{
  // Quick actions inside folded .work-older on #/ prepare, render review UI inline, and confirm cleanly.
  const vc = new VirtualConsole(); vc.on("jsdomError", () => {});
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1:1/s/token/", virtualConsole: vc });
  const w = dom.window;
  const d = clone(fixture.dock);
  const old = d.loops[0];
  old.inactive = true;
  old.can = ["pause", "stop", "archive"];
  const key = old.key;
  const formHex = "a".repeat(64);
  w.fetch = async (url, opts) => {
    const path = String(url).split("?")[0].replace(/^.*\/s\/[^/]+\//, "");
    if (opts && opts.method === "POST" && path === `api/v1/loops/${key}/prepare`) {
      return { ok: true, status: 200, json: async () => ({ schemaVersion: 1, preview: { action: "archive", key, title: `Archive ${old.name}?`, lines: [[{ t: "Moves this loop into the archived list without deleting files." }]], confirm: `Archive ${old.name}`, form: formHex, expiresAt: "2030-01-01T12:02:00Z", lost: "Lost.", refused: "Refused." } }), text: async () => "" };
    }
    if (opts && opts.method === "POST" && path === `api/v1/loops/${key}/confirm`) {
      return { ok: true, status: 200, json: async () => ({ schemaVersion: 1, result: { outcome: "done", text: "Archived: moved into the archived list without deleting files." } }), text: async () => "" };
    }
    const server = { ...clone(fixture.server), changes: "on", form: "form-value" };
    const found = { "api/v1/dock": d, "api/v1/server": server, "api/v1/usage": fixture.usage }[path];
    return { ok: found !== undefined, status: found !== undefined ? 200 : 404, json: async () => clone(found), text: async () => JSON.stringify(found) };
  };
  w.TextEncoder = TextEncoder; w.scrollTo = () => {}; w.focus = () => {}; w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} }); w.Element.prototype.scrollIntoView = () => {};
  w.eval(js);
  const tick = () => new Promise((r) => setTimeout(r, 25));
  const settle = async () => { await tick(); await tick(); await tick(); await tick(); };
  await settle();
  const quickBtn = w.document.querySelector(`#pane .work-older [data-loop="${key}"] .work-quick-actions [data-focus="act-archive"]`);
  if (!quickBtn) failures.push("folded quick action button missing on #/");
  else {
    quickBtn.click();
    await settle();
    const review = w.document.querySelector(`#pane .work-older [data-loop="${key}"] .change.is-review`);
    const cancel = review && review.querySelector('[data-focus="change-cancel"]');
    const confirm = review && review.querySelector('[data-focus="change-confirm"]');
    if (!review || !cancel || !confirm) failures.push("clicking Archive in folded row on #/ did not render inline review box with Cancel/Confirm buttons");
    else {
      confirm.click();
      await settle();
      const res = w.document.querySelector(`#pane .work-older [data-loop="${key}"] [data-focus="change-result"]`);
      if (!res || !/Archived: moved into the archived list/.test(res.textContent)) failures.push("confirming inline Archive on #/ did not render result: " + (res && res.textContent));
    }
  }
  w.close();
}

for (const personActions of [false, true]) {
  const vc = new VirtualConsole(); vc.on("jsdomError", () => {});
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1:1/s/token/", virtualConsole: vc });
  const w = dom.window;
  const d = clone(fixture.dock);
  const old = d.loops[0];
  old.inactive = true;
  old.can = ["pause", "stop", "archive", "resume"];
  const key = old.key;
  const posts = [];
  w.fetch = async (url, opts) => {
    const path = String(url).split("?")[0].replace(/^.*\/s\/[^/]+\//, "");
    if (opts && opts.method === "POST") { posts.push(path); return { ok: false, status: 403, json: async () => ({}), text: async () => "refused" }; }
    const server = { ...clone(fixture.server), changes: "on", form: "form-value", personActions };
    const found = { "api/v1/dock": d, "api/v1/server": server, "api/v1/usage": fixture.usage }[path];
    return { ok: found !== undefined, status: found !== undefined ? 200 : 404, json: async () => clone(found), text: async () => JSON.stringify(found) };
  };
  w.TextEncoder = TextEncoder; w.scrollTo = () => {}; w.focus = () => {}; w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} }); w.Element.prototype.scrollIntoView = () => {};
  w.eval(js);
  const tick = () => new Promise((r) => setTimeout(r, 25));
  const settle = async () => { await tick(); await tick(); await tick(); await tick(); };
  await settle();
  const tag = "person-only (personActions " + personActions + "): ";
  if (!personActions) {
    const row = w.document.querySelector(`#pane .work-older [data-loop="${key}"] .work-quick-actions`);
    if (!row) failures.push(tag + "folded row missing");
    else if (row.querySelector('[data-focus="act-archive"]') || row.querySelector('[data-focus="act-resume"]')) failures.push(tag + "a session no person opened is offered resume or archive");
  }
  w.location.hash = "#/loop/" + key;
  await settle();
  const pane = w.document.getElementById("pane");
  for (const a of ["pause", "stop"]) if (!pane.querySelector(`[data-focus="act-${a}"]`)) failures.push(tag + "loop page does not offer " + a);
  for (const a of ["resume", "archive"]) if (!!pane.querySelector(`[data-focus="act-${a}"]`) !== personActions) failures.push(tag + "loop page offers " + a + " wrongly");
  const click = async (a) => {
    const b = pane.querySelector(`[data-focus="act-${a}"]`);
    if (!b) return null;
    b.click();
    await settle();
    return w.document.querySelector('#pane [data-focus="change-result"]');
  };
  const paused = await click("pause");
  if (!paused || !/the panel did not answer/.test(paused.textContent) || /only a person/.test(paused.textContent) || !pane.querySelector('[data-focus="change-retry"]')) failures.push(tag + "a refused pause did not keep the old message and retry: " + (paused && paused.textContent));
  if (personActions) {
    const resumed = await click("resume");
    if (!resumed || !/only a person can do this/.test(resumed.textContent) || pane.querySelector('[data-focus="change-retry"]')) failures.push(tag + "a refused resume did not say only a person can: " + (resumed && resumed.textContent));
  }
  if (!posts.length || posts.some((p) => !p.endsWith("/prepare"))) failures.push(tag + "unexpected posts: " + posts.join(","));
  w.close();
}

// Account catalog removal: hidden unless --allow-changes sets accountRemove; when enabled,
// Remove opens a reviewed confirmation mentioning accounts.json and untouched disk logins,
// and confirming removes the card on reload and keeps a confirmation notice visible.
{
  const errors = [];
  const vc = new VirtualConsole(); vc.on("jsdomError", () => {});
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1:1/s/token/", virtualConsole: vc });
  const w = dom.window;
  const acctA = { id: "0123456789abcdef0123456789abcdef", label: "Example primary", provider: "claude-code", selection: "inherited", auth: { text: "Selected CLI reports login", state: "reported_present", freshness: "fresh" }, plan: { text: "Max", state: "reported", freshness: "fresh" }, routes: "none", configuredModel: { missing: "not_recorded" }, observedModel: { missing: "not_recorded" } };
  const acctB = { id: "fedcba9876543210fedcba9876543210", label: "Example extra", provider: "claude-code", selection: "explicit_directory", auth: { text: "No login reported", state: "reported_absent", freshness: "fresh" }, plan: { text: "Unavailable", state: "unavailable", freshness: "fresh" }, routes: "none", configuredModel: { missing: "not_recorded" }, observedModel: { missing: "not_recorded" } };
  let cards = [clone(acctA), clone(acctB)];
  let ref = "ref-initial";
  let allowRemove = false;
  const calls = [];
  w.fetch = async (url, opts) => {
    const path = String(url).split("?")[0].replace(/^.*\/s\/[^/]+\//, "");
    if (opts && opts.method === "POST" && path === `api/v1/account-remove/${acctB.id}/prepare`) {
      calls.push("prepare");
      return { ok: true, status: 200, json: async () => ({
        schemaVersion: 1,
        preview: {
          action: "remove_account",
          key: acctB.id,
          title: `Remove ${acctB.label} from catalog?`,
          confirm: "Remove from catalog",
          form: "b".repeat(64),
          expiresAt: "2035-01-01T00:00:00Z",
          lines: [
            [{ t: `Removes only this entry from accounts.json: Claude Code \u00B7 ${acctB.label}.` }],
            [{ t: "Provider credentials and files on disk are untouched." }],
            [{ t: "Warning: registered loop routes still reference this account (loop example-loop, route spare)." }]
          ],
          lost: "lost",
          refused: "refused"
        }
      }) };
    }
    if (opts && opts.method === "POST" && path === `api/v1/account-remove/${acctB.id}/confirm`) {
      calls.push("confirm");
      cards = [clone(acctA)];
      ref = "ref-after-remove";
      return { ok: true, status: 200, json: async () => ({
        schemaVersion: 1,
        result: { outcome: "done", text: `Removed ${acctB.label} from the account catalog. Provider logins and files on disk were left untouched.` }
      }) };
    }
    if (path.startsWith("api/v1/saved-accounts")) {
      const payload = { schemaVersion: 1, reference: ref, accounts: { state: "available", complete: true, cards: clone(cards) } };
      return { ok: true, status: 200, json: async () => payload, text: async () => JSON.stringify(payload) };
    }
    const baseDock = clone(fixture.dock);
    baseDock.accountsReference = ref;
    baseDock.selectedAccounts = cards.length;
    baseDock.accounts = { state: "available", complete: true, cards: clone(cards) };
    const server = allowRemove ? { ...clone(fixture.server), changes: "on", accountRemove: true, form: "a".repeat(64) } : clone(fixture.server);
    const found = { "api/v1/dock": baseDock, "api/v1/server": server, "api/v1/usage": fixture.usage }[path];
    return { ok: found !== undefined, status: found !== undefined ? 200 : 404, json: async () => clone(found), text: async () => JSON.stringify(found) };
  };
  w.TextEncoder = TextEncoder; w.scrollTo = () => {}; w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} }); w.Element.prototype.scrollIntoView = () => {};
  w.eval(js);
  const tick = () => new Promise((r) => setTimeout(r, 25));
  await tick(); await tick();
  w.location.hash = "#/accounts"; w.dispatchEvent(new w.Event("hashchange"));
  await tick(); await tick();
  if (w.document.querySelector(".account-remove")) errors.push("Remove button rendered without accountRemove enabled");
  allowRemove = true;
  w.document.querySelector("#refresh").click();
  await tick(); await tick(); await tick();
  const removeBtn = w.document.querySelector(`[data-focus="account-remove-${acctB.id}"]`);
  if (!removeBtn) errors.push("Remove from catalog button missing when accountRemove is enabled");
  else {
    removeBtn.click();
    await tick(); await tick();
    const review = w.document.querySelector(".account-remove-review");
    const reviewText = review ? review.textContent : "";
    if (!review || !/accounts\.json/.test(reviewText) || !/untouched/.test(reviewText) || !/loop example-loop, route spare/.test(reviewText)) {
      errors.push("remove review did not render safety note and route reference warning: " + reviewText);
    } else {
      const confirmBtn = w.document.querySelector(`[data-focus="remove-confirm-${acctB.id}"]`);
      if (!confirmBtn) errors.push("confirm button missing inside remove review");
      else {
        confirmBtn.click();
        await tick(); await tick(); await tick();
        const cardCount = w.document.querySelectorAll("#pane .account-card").length;
        const doneBanner = w.document.querySelector("#pane .account-remove-result");
        if (cardCount !== 1) errors.push(`expected 1 account card after remove, got ${cardCount}`);
        if (!doneBanner || !/left untouched/.test(doneBanner.textContent)) errors.push("confirmation banner missing after removed card disappeared");
      }
    }
  }
  if (calls.join(",") !== "prepare,confirm") errors.push("expected prepare,confirm calls, got " + calls.join(","));
  w.close();
  for (const e of errors) failures.push("account-remove: " + e);
}

if (unlisted.size) failures.push(`the variants set loop fields that dock_page_variant_keys.json does not list (add them, and they will be checked against dockLoop's JSON tags): ${[...unlisted].join(", ")}`);

// Accounts: each context mismatch offers the step that clears it. Only an
// unbound selection (status needs_review) offers Review selection; a check
// recorded elsewhere offers Check again (also for Antigravity), and quota
// saved before the latest revision offers Refresh quota. A periodic read with
// a new snapshot reference keeps the cards in place while it loads.
{
  const errs = [];
  const vc = new VirtualConsole(); vc.on("jsdomError", (e) => errs.push(String(e.message || e)));
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1:1/s/token/#/accounts", virtualConsole: vc });
  const w = dom.window;
  const posts = [];
  const nowIso = new Date(Date.now() - 60000).toISOString().replace(/\.\d+Z$/, "Z");
  const resetIso = new Date(Date.now() + 3600000).toISOString().replace(/\.\d+Z$/, "Z");
  const base = (id, label, provider) => ({
    id, label, provider, selection: "explicit_directory",
    auth: { text: "Selected CLI reports login", state: "reported_present", freshness: "fresh", observedAt: nowIso, source: provider + " status" },
    plan: { text: "Pro", state: "reported", value: "pro", freshness: "fresh", observedAt: nowIso, source: provider + " status" },
    configuredModel: { missing: "not_recorded" }, observedModel: { missing: "not_recorded" },
    uses: "unavailable", identity: "selected_context_only", routes: "none",
    status: { state: "signed_in", text: "Signed in · Pro plan." },
    usageUpdating: { state: "off" },
    quota: { state: "unavailable", reason: "not_checked" }
  });
  const reported = { state: "reported", source: "codex account/rateLimits/read", observedAt: nowIso, freshness: "fresh", rows: [{ name: "5-hour", text: "37.5% used", usedPercent: 37.5, remainingPercent: 62.5, resetsAt: resetIso }] };
  const checkCard = Object.assign(base("a0000000000000000000000000000001", "Fictional Check Codex", "codex"), {
    attention: "context_changed", reason: "context_changed", needsPerson: true,
    // Over a day old: opening Accounts must still not check it by itself.
    auth: { text: "Unavailable", state: "unavailable", freshness: "unavailable", checkAgain: true },
    usageUpdating: { state: "backoff" },
    status: { state: "not_checked", text: "The last check ran in a different environment.", action: "check", actionText: "Check again." },
    quota: { state: "reported", reason: "", summary: reported }
  });
  const quotaCard = Object.assign(base("a0000000000000000000000000000002", "Fictional Revised Codex", "codex"), {
    usageUpdating: { state: "default_pending" },
    quota: { state: "unavailable", reason: "context_changed" }
  });
  const reviewCard = Object.assign(base("a0000000000000000000000000000003", "Fictional Unbound Claude", "claude-code"), {
    attention: "context_changed", reason: "context_changed", needsPerson: true,
    status: { state: "needs_review", text: "Needs review: its selection was recorded in a different environment.", action: "review_selection", actionText: "Review the selection once." },
    quota: { state: "unavailable", reason: "selection_review_required" }
  });
  const agyCard = Object.assign(base("a0000000000000000000000000000004", "Fictional Check Antigravity", "antigravity"), {
    attention: "context_changed", reason: "context_changed", needsPerson: true,
    auth: { text: "Externally managed or unsupported", state: "unavailable", freshness: "unavailable" },
    plan: { text: "Unavailable", state: "unavailable", freshness: "unavailable" },
    status: { state: "not_checked", text: "The last check ran in a different environment.", action: "check", actionText: "Check again." }
  });
  // The check ran here, but the selected executable is gone (a CLI
  // upgrade): a check and a review are refused, only accounts update works.
  const goneCard = Object.assign(base("a0000000000000000000000000000005", "Fictional Upgraded Codex", "codex"), {
    attention: "context_changed", reason: "context_changed", needsPerson: true, contextMissing: true,
    auth: { text: "Unavailable", state: "unavailable", freshness: "unavailable", checkAgain: true },
    status: { state: "not_checked", text: "The last check ran in a different environment.", action: "check", actionText: "Check again." }
  });
  const cardsNow = [checkCard, quotaCard, reviewCard, agyCard, goneCard];
  let ref = "d0000000000000000000000000000001", hold = null;
  const makeDock = () => { const d = clone(fixture.dock); d.accountsReference = ref; d.selectedAccounts = cardsNow.length; d.accounts = { state: "available", complete: true, cards: [] }; return d; };
  const srvCfg = { ...clone(fixture.server), servedBy: "panel", changes: "on", form: "a".repeat(64), accountCheck: true, accountSelectionReview: true, accountQuota: true, accountQuotaProviders: ["codex", "claude-code", "antigravity"] };
  const reply = (body) => ({ ok: true, status: 200, json: async () => clone(body), text: async () => JSON.stringify(body) });
  w.fetch = async (url, opts) => {
    const path = String(url).split("?")[0].replace(/^.*\/s\/[^/]+\//, "");
    if (opts && opts.method === "POST") {
      posts.push(path);
      if (path.startsWith("api/v1/account-checks/")) return reply({ schemaVersion: 1, result: { outcome: "done", text: "Account login check completed." } });
      if (path.startsWith("api/v1/accounts/")) return reply({ schemaVersion: 1, preview: { action: "subscription_quota", key: path.split("/")[3], title: "Read subscription quota?", confirm: "Read subscription quota", form: "b".repeat(64), expiresAt: "2035-01-01T00:00:00Z", lines: [[{ t: "Fictional preview." }]], lost: "Lost", refused: "Refused" } });
      return { ok: false, status: 404, json: async () => ({}), text: async () => "" };
    }
    if (path === "api/v1/saved-accounts") {
      const body = { schemaVersion: 1, reference: String(url).includes(ref) ? ref : "stale", readAt: fixture.dock.readAt, accounts: { state: "available", complete: true, cards: clone(cardsNow) } };
      if (hold) return new Promise((resolve) => { hold.release = () => resolve(reply(body)); });
      return reply(body);
    }
    const found = { "api/v1/dock": makeDock(), "api/v1/server": srvCfg, "api/v1/usage": fixture.usage }[path];
    return { ok: found !== undefined, status: found !== undefined ? 200 : 404, json: async () => clone(found), text: async () => JSON.stringify(found) };
  };
  w.TextEncoder = TextEncoder; w.scrollTo = () => {}; w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} }); w.Element.prototype.scrollIntoView = () => {};
  w.addEventListener("error", (e) => errs.push(String(e.message || e)));
  w.addEventListener("unhandledrejection", (e) => errs.push(String(e.reason || e)));
  w.eval(js);
  const tick = () => new Promise((r) => setTimeout(r, 25));
  const settle = async () => { for (let i = 0; i < 8; i++) await tick(); };
  await settle();
  const card = (id) => w.document.querySelector(`[data-focus="account-${id}"]`)?.closest(".account-card");
  const c1 = card(checkCard.id), c2 = card(quotaCard.id), c3 = card(reviewCard.id), c4 = card(agyCard.id), c5 = card(goneCard.id);
  if (posts.length) errs.push("opening Accounts ran a check by itself: " + JSON.stringify(posts));
  if (!c1 || !c2 || !c3 || !c4 || !c5) errs.push("fix cards did not render");
  else {
    if (!c5.textContent.includes("Update needed") || !c5.textContent.includes("looptender accounts update") || c5.querySelector('[data-focus^="account-fix-check"]') || c5.querySelector('[data-focus^="selection-review"]')) errs.push("card with missing paths did not offer accounts update alone");
    if (!c1.querySelector(".account-summary")?.textContent.includes("Fetch failed · retrying")) errs.push("compact card hid a usage-update failure");
    if (c2.querySelector(".account-summary")?.textContent.includes("not started yet") || !c2.textContent.includes("Updates on by default · not started yet")) errs.push("default_pending was not in the compact card's body");
    if (c1.querySelector('[data-focus^="selection-review"]') || !c1.querySelector(`[data-focus="account-fix-check-summary-${checkCard.id}"]`)) errs.push("check-elsewhere card did not offer Check again instead of Review selection");
    if (!c1.textContent.includes("Check again — not a quota limit") || !c1.querySelector(".quota-compact")?.textContent.includes("62.5% remaining")) errs.push("check-elsewhere card lost its badge or its valid quota");
    if (c2.querySelector('[data-focus^="selection-review"]') || !c2.querySelector(`[data-focus="account-fix-quota-summary-${quotaCard.id}"]`)) errs.push("revised-quota card did not offer Refresh quota instead of Review selection");
    if (!c2.textContent.includes("Quota refresh needed — not a quota limit")) errs.push("revised-quota card badge missing");
    if (!c3.querySelector(`[data-focus="selection-review-summary-${reviewCard.id}"]`)) errs.push("unbound card lost Review selection");
    if (c4.querySelector('[data-focus^="selection-review"]') || !c4.querySelector(`[data-focus="account-fix-check-summary-${agyCard.id}"]`)) errs.push("Antigravity check-elsewhere card did not offer Check again");
    if (w.document.querySelector(".acct-summary-strip")) errs.push("compact default showed the summary strip");
    if (w.document.querySelector(".account-summary .account-plan")) errs.push("compact summary kept the plan column");
    c4.querySelector(`[data-focus="account-fix-check-summary-${agyCard.id}"]`).click(); await settle();
    if (!posts.includes(`api/v1/account-checks/${agyCard.id}/run`)) errs.push("Check again did not post a check for the Antigravity card: " + JSON.stringify(posts));
    card(quotaCard.id).querySelector(`[data-focus="account-fix-quota-summary-${quotaCard.id}"]`).click(); await settle();
    if (!posts.includes(`api/v1/accounts/${quotaCard.id}/prepare`)) errs.push("Refresh quota did not prepare a quota read: " + JSON.stringify(posts));
    if (!card(quotaCard.id)?.querySelector(".account-quota-review")?.textContent.includes("Read subscription quota?")) errs.push("quota review did not open in the card");
    w.document.querySelector(`[data-focus="quota-cancel-${quotaCard.id}"]`)?.click(); await settle();
  }
  // A periodic read with a new reference keeps the cards while it loads.
  const before = w.document.querySelectorAll("#pane .account-card").length;
  hold = {}; ref = "d0000000000000000000000000000002";
  w.document.getElementById("refresh").click(); await settle();
  // A render while the read is out: the cards must come from the kept snapshot.
  w.document.querySelector('[data-focus="acct-density-compact"]')?.click(); await settle();
  const during = w.document.querySelectorAll("#pane .account-card").length;
  if (during !== before || w.document.querySelector("#pane").textContent.includes("Reading saved accounts")) errs.push(`a periodic read emptied the Accounts page while loading (${before} cards before, ${during} during)`);
  if (!w.document.querySelector("#pane .account-check-status")) errs.push("check status line is not reserved");
  if (hold.release) hold.release();
  hold = null; await settle();
  if (w.document.querySelectorAll("#pane .account-card").length !== before) errs.push("cards did not come back after the read");
  if (errs.length) failures.push("accounts fix actions: " + errs.join("; "));
  w.close();
}

// Cursor accounts: offer Check without auto-checking on #/accounts open, clear
// legacy unsupported wording, and offer Review selection (without Check) when
// status is needs_review.
{
  const errs = [];
  const vc = new VirtualConsole(); vc.on("jsdomError", (e) => errs.push(String(e.message || e)));
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1:1/s/token/#/accounts", virtualConsole: vc });
  const w = dom.window;
  const posts = [];
  const cursorCheck = {
    id: "c0000000000000000000000000000001", label: "Fictional Cursor", provider: "cursor", selection: "externally_managed",
    auth: { text: "Not checked", state: "unchecked", freshness: "unavailable" },
    plan: { text: "Unavailable", state: "unavailable", freshness: "unavailable" },
    configuredModel: { missing: "not_recorded" }, observedModel: { missing: "not_recorded" },
    uses: "unavailable", identity: "unavailable", routes: "none", reason: "unsupported",
    status: { state: "not_checked", text: "Not checked yet.", action: "check", actionText: "Check this account." }
  };
  const cursorReview = {
    id: "c0000000000000000000000000000002", label: "Fictional Unbound Cursor", provider: "cursor", selection: "externally_managed",
    auth: { text: "Not checked", state: "unchecked", freshness: "unavailable" },
    plan: { text: "Unavailable", state: "unavailable", freshness: "unavailable" },
    configuredModel: { missing: "not_recorded" }, observedModel: { missing: "not_recorded" },
    uses: "unavailable", identity: "selected_context_only", routes: "none",
    attention: "context_changed", reason: "context_changed", needsPerson: true,
    status: { state: "needs_review", text: "Needs review: its selection was recorded in a different environment.", action: "review_selection", actionText: "Review the selection once." }
  };
  const cardsNow = [cursorCheck, cursorReview];
  const srvCfg = { ...clone(fixture.server), servedBy: "panel", changes: "on", form: "a".repeat(64), accountCheck: true, accountSelectionReview: true };
  const reply = (body) => ({ ok: true, status: 200, json: async () => clone(body), text: async () => JSON.stringify(body) });
  w.fetch = async (url, opts) => {
    const path = String(url).split("?")[0].replace(/^.*\/s\/[^/]+\//, "");
    if (opts && opts.method === "POST") {
      posts.push(path);
      if (path.startsWith("api/v1/account-checks/")) return reply({ schemaVersion: 1, result: { outcome: "done", text: "Account login check completed with /example/bin/agent, found on PATH." } });
      if (path.startsWith("api/v1/account-selections/")) return reply({ schemaVersion: 1, preview: { action: "review_selection", key: cursorReview.id, title: "Review Fictional Unbound Cursor for this panel?", confirm: "Use this unchanged selection", form: "b".repeat(64), expiresAt: "2035-01-01T00:00:00Z", lines: [[{ t: "Fictional preview." }]], lost: "Lost", refused: "Refused" } });
      return { ok: false, status: 404, json: async () => ({}), text: async () => "" };
    }
    if (path === "api/v1/saved-accounts") return reply({ schemaVersion: 1, reference: "d0000000000000000000000000000003", readAt: fixture.dock.readAt, accounts: { state: "available", complete: true, cards: clone(cardsNow) } });
    const d = clone(fixture.dock); d.accountsReference = "d0000000000000000000000000000003"; d.selectedAccounts = cardsNow.length; d.accounts = { state: "available", complete: true, cards: [] };
    const found = { "api/v1/dock": d, "api/v1/server": srvCfg, "api/v1/usage": fixture.usage }[path];
    return { ok: found !== undefined, status: found !== undefined ? 200 : 404, json: async () => clone(found), text: async () => JSON.stringify(found) };
  };
  w.TextEncoder = TextEncoder; w.scrollTo = () => {}; w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} }); w.Element.prototype.scrollIntoView = () => {};
  w.addEventListener("error", (e) => errs.push(String(e.message || e)));
  w.addEventListener("unhandledrejection", (e) => errs.push(String(e.reason || e)));
  w.eval(js);
  const tick = () => new Promise((r) => setTimeout(r, 25));
  const settle = async () => { for (let i = 0; i < 8; i++) await tick(); };
  await settle();
  const card = (id) => w.document.querySelector(`[data-focus="account-${id}"]`)?.closest(".account-card");
  const cCheck = card(cursorCheck.id), cReview = card(cursorReview.id);
  if (posts.length) errs.push("opening Accounts auto-checked Cursor: " + JSON.stringify(posts));
  if (!cCheck || !cReview) errs.push("Cursor cards did not render");
  else {
    if (cCheck.textContent.includes("Sign-in is not checked for this provider")) errs.push("Cursor card kept legacy unsupported status text");
    const checkBtn = cCheck.querySelector(`[data-focus="account-check-${cursorCheck.id}"]`);
    if (!checkBtn) errs.push("Cursor card did not offer Check login now");
    else {
      checkBtn.click(); await settle();
      if (!posts.includes(`api/v1/account-checks/${cursorCheck.id}/run`)) errs.push("Check login now did not post Cursor check");
    }
    if (cReview.querySelector(`[data-focus="account-check-${cursorReview.id}"]`) || cReview.querySelector(`[data-focus="account-fix-check-summary-${cursorReview.id}"]`)) {
      errs.push("unbound Cursor card offered Check instead of Review selection");
    }
    const reviewBtn = cReview.querySelector(`[data-focus="selection-review-summary-${cursorReview.id}"]`);
    if (!reviewBtn) errs.push("unbound Cursor card did not offer Review selection");
    else {
      reviewBtn.click(); await settle();
      if (!posts.includes(`api/v1/account-selections/${cursorReview.id}/prepare`)) errs.push("Review selection did not prepare Cursor selection review");
    }
  }
  if (errs.length) failures.push("cursor accounts: " + errs.join("; "));
  w.close();
}

// Accounts display order: Move up/down and the arrow keys on the handle post
// the whole order once, the cards move at once, and a filtered list offers no
// move. Without accountOrder the controls are absent.
{
  const errs = [];
  const vc = new VirtualConsole(); vc.on("jsdomError", (e) => errs.push(String(e.message || e)));
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1:1/s/token/#/accounts", virtualConsole: vc });
  const w = dom.window;
  const posts = [];
  const mk = (id, label, provider = "codex") => ({ id, label, provider, selection: "inherited", auth: { text: "Not checked", state: "unchecked", freshness: "unavailable" }, plan: { text: "Not checked", state: "unavailable", freshness: "unavailable", missing: "not_checked" }, configuredModel: { missing: "not_recorded" }, observedModel: { missing: "not_recorded" }, uses: "unavailable", identity: "selected_context_only", status: { state: "not_checked", text: "Not checked yet." }, quota: { state: "unavailable", reason: "not_checked" } });
  let cardsNow = [mk("b0000000000000000000000000000001", "Fictional First"), mk("b0000000000000000000000000000002", "Fictional Second"), mk("b0000000000000000000000000000003", "Fictional Third"), mk("b0000000000000000000000000000004", "Fictional Fourth", "claude-code")];
  let ref = 1;
  const srvCfg = { ...clone(fixture.server), servedBy: "panel", changes: "on", form: "a".repeat(64), accountOrder: true };
  let holdOrder = null;
  const reply = (body) => ({ ok: true, status: 200, json: async () => clone(body), text: async () => JSON.stringify(body) });
  w.fetch = async (url, opts) => {
    const path = String(url).split("?")[0].replace(/^.*\/s\/[^/]+\//, "");
    if (opts && opts.method === "POST") {
      const body = JSON.parse(opts.body);
      posts.push([path, body]);
      const byId = Object.fromEntries(cardsNow.map((c) => [c.id, c]));
      cardsNow = body.ids.map((id) => byId[id]); ref++;
      if (holdOrder) return new Promise((resolve) => { holdOrder.release = () => resolve(reply({ schemaVersion: 1, result: { outcome: "done", text: "Order saved." } })); });
      return reply({ schemaVersion: 1, result: { outcome: "done", text: "Order saved." } });
    }
    const r = "e" + String(ref).padStart(31, "0");
    if (path === "api/v1/saved-accounts") return reply({ schemaVersion: 1, reference: r, readAt: fixture.dock.readAt, accounts: { state: "available", complete: true, cards: clone(cardsNow) } });
    if (path === "api/v1/dock") { const d = clone(fixture.dock); d.accountsReference = r; d.selectedAccounts = cardsNow.length; d.accounts = { state: "available", complete: true, cards: [] }; return reply(d); }
    const found = { "api/v1/server": srvCfg, "api/v1/usage": fixture.usage }[path];
    return { ok: found !== undefined, status: found !== undefined ? 200 : 404, json: async () => clone(found), text: async () => JSON.stringify(found) };
  };
  w.TextEncoder = TextEncoder; w.scrollTo = () => {}; w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} }); w.Element.prototype.scrollIntoView = () => {};
  w.addEventListener("error", (e) => errs.push(String(e.message || e)));
  w.eval(js);
  const tick = () => new Promise((r) => setTimeout(r, 25));
  const settle = async () => { for (let i = 0; i < 8; i++) await tick(); };
  await settle();
  const labels = () => [...w.document.querySelectorAll("#pane .account-card .account-name")].map((n) => n.textContent);
  if (!w.document.querySelector("#pane .acct-order-note")?.textContent.includes("route order and loops are not changed")) errs.push("order note missing or does not say routes and loops are unchanged");
  if (!w.document.querySelector('[data-focus="acct-move-up-b0000000000000000000000000000001"]')?.disabled) errs.push("first card's Move up is not disabled");
  w.document.querySelector('[data-focus="acct-move-down-b0000000000000000000000000000001"]').click();
  await settle();
  if (posts.length !== 1 || posts[0][0] !== "api/v1/account-order" || posts[0][1].action !== "account_order" || posts[0][1].ids.join() !== "b0000000000000000000000000000002,b0000000000000000000000000000001,b0000000000000000000000000000003,b0000000000000000000000000000004") errs.push("Move down posted " + JSON.stringify(posts));
  if (labels().join() !== "Fictional Second,Fictional First,Fictional Third,Fictional Fourth") errs.push("cards after Move down: " + labels().join());
  // The drag grip is pointer-only: hidden from assistive technology, not focusable.
  const grip = w.document.querySelector('[data-drag-for="b0000000000000000000000000000003"]');
  if (!grip || grip.getAttribute("aria-hidden") !== "true" || grip.tabIndex >= 0 || grip.getAttribute("role")) errs.push("drag grip is exposed as a control");
  // A keyboard press focuses the button first; jsdom's click() alone does not.
  const press = async (key) => { const b = w.document.querySelector(`[data-focus="${key}"]`); b.focus(); b.click(); await settle(); };
  const focused = () => w.document.activeElement?.dataset?.focus || w.document.activeElement?.tagName;
  await press("acct-move-up-b0000000000000000000000000000003");
  if (labels().join() !== "Fictional Second,Fictional Third,Fictional First,Fictional Fourth") errs.push("cards after Move up: " + labels().join());
  if (focused() !== "acct-move-up-b0000000000000000000000000000003") errs.push("focus did not stay on the Move up button: " + focused());
  // Up to the first place disables that button: focus moves to the card's Move down.
  await press("acct-move-up-b0000000000000000000000000000003");
  if (labels()[0] !== "Fictional Third" || focused() !== "acct-move-down-b0000000000000000000000000000003") errs.push("moving to the first place lost keyboard focus: " + focused());
  // While a save is out the pressed button keeps focus, says it is
  // unavailable, and a second press posts nothing.
  holdOrder = {};
  const before = posts.length;
  await press("acct-move-down-b0000000000000000000000000000003");
  const busyBtn = w.document.querySelector('[data-focus="acct-move-down-b0000000000000000000000000000003"]');
  if (focused() !== "acct-move-down-b0000000000000000000000000000003" || busyBtn?.disabled || busyBtn?.getAttribute("aria-disabled") !== "true") errs.push("during a save the move button lost focus or was not marked unavailable: " + focused());
  busyBtn?.click(); await settle();
  if (posts.length !== before + 1) errs.push("a press during a save posted again: " + (posts.length - before));
  holdOrder.release(); holdOrder = null; await settle();
  if (w.document.querySelector('[data-focus="acct-move-down-b0000000000000000000000000000003"]')?.getAttribute("aria-disabled")) errs.push("move button stayed unavailable after the save");
  // A provider filter shows a non-empty part of the list: no moves.
  w.document.querySelector('[data-focus="acct-filter-prov:codex"]')?.click(); await settle();
  const shown = w.document.querySelectorAll("#pane .account-card").length;
  if (shown !== 3) errs.push("provider filter showed " + shown + " cards, expected 3");
  if (w.document.querySelector("#pane .acct-order")) errs.push("a filtered list offered moves");
  w.document.querySelector('[data-focus="acct-filter-all"]')?.click(); await settle();
  srvCfg.accountOrder = false;
  w.document.getElementById("refresh").click(); await settle();
  if (w.document.querySelector("#pane .acct-order")) errs.push("move controls shown without accountOrder");
  if (errs.length) failures.push("accounts display order: " + errs.join("; "));
  w.close();
}

// Overview: count tiles open the setup map filtered to what they count, and a
// panel that stops answering is said at the top of the page with its change
// controls off, until a read works again.
{
  const errs = [];
  const vc = new VirtualConsole(); vc.on("jsdomError", (e) => errs.push(String(e.message || e)));
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1:1/s/token/#/", virtualConsole: vc });
  const w = dom.window;
  let down = false;
  const dock = clone(fixture.dock);
  dock.loops = dock.loops.slice(0, 4).map((l, i) => ({ ...l, key: "lt000000000" + i, name: "tile-loop-" + i, state: i < 2 ? "supervising" : l.state, phrase: i < 2 ? "Supervising" : l.phrase }));
  dock.loops.push({ ...clone(dock.loops[0]), key: "lt0000000008", name: "tile-inactive", state: "stopped", phrase: "Stopped", inactive: true });
  dock.loops.push({ ...clone(dock.loops[0]), key: "lt0000000009", name: "tile-archived", state: "archived", phrase: "Archived" });
  const srvCfg = { ...clone(fixture.server), servedBy: "panel", changes: "on", form: "a".repeat(64) };
  w.fetch = async (url) => {
    const path = String(url).split("?")[0].replace(/^.*\/s\/[^/]+\//, "");
    if (down) throw new TypeError("Failed to fetch");
    const found = { "api/v1/dock": dock, "api/v1/server": srvCfg, "api/v1/usage": fixture.usage }[path];
    return { ok: found !== undefined, status: found !== undefined ? 200 : 404, json: async () => clone(found), text: async () => JSON.stringify(found) };
  };
  w.TextEncoder = TextEncoder; w.scrollTo = () => {}; w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} }); w.Element.prototype.scrollIntoView = () => {};
  w.addEventListener("error", (e) => errs.push(String(e.message || e)));
  w.eval(js);
  const tick = () => new Promise((r) => setTimeout(r, 25));
  const settle = async () => { for (let i = 0; i < 8; i++) await tick(); };
  await settle();
  if (/Not live: each loop/.test(w.document.querySelector("#pane").textContent)) errs.push("the overview still shows the long count sentence");
  // The caveat is the tiles' tooltip, not a line of copy.
  if (!(w.document.querySelector("#pane .overview-tiles")?.title || "").includes("As of each loop's last check") || w.document.querySelector("#pane .overview-asof")) errs.push("the as-of caveat is not the tiles' tooltip");
  // Each map loop card says where the loop runs and when it was checked;
  // which computer and the check's sentence are the tooltip.
  dock.loops[0].currentRoute = { availability: "known", role: "main", tool: "BB thread", provider: "claude-code", model: "example-model" };
  dock.loops[0].lastCheck = { text: "Checked; sent nothing \u00B7 3 min ago" };
  dock.loops[0].device = { name: "This computer", role: "The loop's last check ran here, 3 min ago", text: "This computer \u00B7 The loop's last check ran here, 3 min ago" };
  w.document.getElementById("refresh").click(); await settle();
  const card0 = w.document.querySelector('#pane [data-focus="map-loop-lt0000000000"]');
  const card0Text = card0?.textContent || "";
  if (!card0Text.includes("BB thread") || !card0Text.includes("Checked 3 min ago") || card0Text.includes("This computer") || !(card0.querySelector(".map-card-meta[title*='This computer']"))) errs.push("map loop card does not say where it runs and when it was checked: " + card0Text);
  const tileNum = (k) => Number(w.document.querySelector(`[data-focus="tile-${k}"] .stat-num`)?.textContent);
  const mapLoops = () => w.document.querySelectorAll('#pane [data-focus^="map-loop-"]').length;
  if (w.document.querySelector('[data-focus="tile-archived"]')?.hasAttribute("aria-pressed")) errs.push("archived tile must not set aria-pressed");
  w.document.querySelector('[data-focus="tile-inactive"]').click(); await settle();
  if (tileNum("inactive") !== mapLoops() || !(tileNum("inactive") > 0)) errs.push(`tile inactive says ${tileNum("inactive")} but its list shows ${mapLoops()}`);
  w.document.querySelector('[data-focus="tile-all"]').click(); await settle();
  if (tileNum("all") !== mapLoops() || !(tileNum("all") > 0)) errs.push(`tile all after inactive says ${tileNum("all")} but its list shows ${mapLoops()}`);
  w.document.querySelector('[data-focus="tile-supervising"]').click(); await settle();
  if (tileNum("supervising") !== mapLoops() || !(tileNum("supervising") > 0)) errs.push(`tile supervising says ${tileNum("supervising")} but its list shows ${mapLoops()}`);
  // Archived loops are never on the map: the tile opens their own section.
  w.document.querySelector('[data-focus="tile-archived"]').click(); await settle();
  const archSec = w.document.querySelector('#pane .work-older[data-section="archived-folded"]');
  if (!archSec?.open || archSec.querySelectorAll(".work-branch").length !== tileNum("archived")) errs.push("the archived tile did not open its section with as many loops as it counts");
  w.document.querySelector('[data-focus="filter-retired"]')?.click(); await settle();
  if (w.document.querySelector('#pane [data-focus="map-loop-lt0000000009"]')) errs.push("an archived loop is on the map");
  if (!w.document.querySelector('#picker .pick-fold[data-section="archived"]')?.textContent.includes("tile-archived")) errs.push("the sidebar does not fold the archived loop under Archived");
  if ([...w.document.querySelectorAll("#picker .pick-scroll > .pick-list a")].some((a) => a.textContent.includes("tile-archived"))) errs.push("the archived loop is in the sidebar's live list");
  const wantSup = dock.loops.filter((l) => l.state === "supervising" && !l.inactive).length;
  if (tileNum("supervising") !== wantSup || tileNum("archived") !== 1) errs.push(`tile counts wrong: supervising ${tileNum("supervising")} (want ${wantSup}), archived ${tileNum("archived")}`);
  const changeButtons = () => w.document.querySelectorAll('#pane [data-focus^="act-"]:not([disabled])').length;
  // One failed read is not a stopped panel; three are.
  down = true;
  w.document.getElementById("refresh").click(); await settle();
  if (w.document.querySelector(".panel-gone")) errs.push("one failed read already said the panel stopped");
  w.document.getElementById("refresh").click(); await settle();
  w.document.getElementById("refresh").click(); await settle();
  const gone = w.document.querySelector("#pane .panel-gone");
  if (!gone || !gone.textContent.includes("looptender panel") || !w.document.getElementById("layout").classList.contains("is-gone")) errs.push("a stopped panel is not said at the top of the page with how to reopen it");
  if (changeButtons()) errs.push("a stopped panel still offers " + changeButtons() + " change buttons");
  down = false;
  w.document.getElementById("refresh").click(); await settle();
  if (w.document.querySelector(".panel-gone") || w.document.getElementById("layout").classList.contains("is-gone")) errs.push("the stopped notice stayed after a read worked");
  dock.versions = {
    newest: "v0.4.0", behind: 1, summary: "1 place runs another build",
    rows: [
      { kind: "panel", title: "This panel", availability: "older", text: "v0.3.0" },
      { kind: "loop", key: "lt0000000000", title: "tile-loop-0", availability: "different", text: "v0.4.0", update: "looptender daemon-shutdown -c CONFIG" }
    ]
  };
  w.document.getElementById("refresh").click(); await settle();
  const olderPanel = w.document.querySelector("#pane .page-older");
  if (!olderPanel || !olderPanel.textContent.includes("looptender panel stop")) errs.push("pageOlderLine for panel missing panel stop command");
  srvCfg.servedBy = "dock";
  w.document.getElementById("refresh").click(); await settle();
  const olderDock = w.document.querySelector("#pane .page-older");
  if (!olderDock || !olderDock.textContent.includes("looptender dock") || olderDock.textContent.includes("looptender panel stop")) errs.push("pageOlderLine for dock did not switch to looptender dock");
  w.location.hash = "#/versions"; w.dispatchEvent(new w.Event("hashchange")); await settle();
  const vSteps = w.document.querySelector("#pane .versions-steps");
  if (!vSteps || !vSteps.textContent.includes("looptender never restarts a supervisor for you")) errs.push("Versions missing .versions-steps note");
  if (errs.length) failures.push("overview tiles and stopped panel: " + errs.join("; "));
  w.close();
}

// Accounts page UX: eliminate duplicate "Not checked", surface local login file
// hints, expose direct Review selection on context_changed, and run one bounded
// auto-check pass on #/accounts open when accountCheck is enabled.
{
  const errs = [];
  const vc = new VirtualConsole(); vc.on("jsdomError", (e) => errs.push(String(e.message || e)));
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1:1/s/token/#/accounts", virtualConsole: vc });
  const w = dom.window;
  const checkPosts = [];
  const acctState = [
    {
      id: "00000000000000000000000000000001", label: "Work Claude", provider: "claude-code", selection: "inherited",
      auth: { text: "Not checked", state: "unchecked", freshness: "unavailable" },
      plan: { text: "Not checked", state: "unavailable", freshness: "unavailable", missing: "not_checked" },
      configuredModel: { text: "Not recorded", state: "unavailable", freshness: "unavailable", missing: "not_recorded" },
      observedModel: { text: "Not recorded", state: "unavailable", freshness: "unavailable", missing: "not_recorded" },
      uses: "unavailable", identity: "selected_context_only", needsPerson: false
    },
    {
      id: "00000000000000000000000000000002", label: "Codex Local", provider: "codex", selection: "explicit_directory",
      localAuth: "file_present",
      auth: { text: "Not checked", state: "unchecked", freshness: "unavailable" },
      plan: { text: "Not checked", state: "unavailable", freshness: "unavailable", missing: "not_checked" },
      configuredModel: { text: "Not recorded", state: "unavailable", freshness: "unavailable", missing: "not_recorded" },
      observedModel: { text: "Not recorded", state: "unavailable", freshness: "unavailable", missing: "not_recorded" },
      uses: "unavailable", identity: "selected_context_only", needsPerson: false
    },
    {
      id: "00000000000000000000000000000003", label: "Drifted Claude", provider: "claude-code", selection: "inherited",
      auth: { text: "Unavailable", state: "unavailable", freshness: "unavailable" },
      plan: { text: "Unavailable", state: "unavailable", freshness: "unavailable" },
      configuredModel: { text: "Not recorded", state: "unavailable", freshness: "unavailable", missing: "not_recorded" },
      observedModel: { text: "Not recorded", state: "unavailable", freshness: "unavailable", missing: "not_recorded" },
      reason: "context_changed", attention: "context_changed", uses: "unavailable", identity: "selected_context_only", needsPerson: true
    }
  ];
  let curRef = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
  const makeDock = () => {
    const d = clone(fixture.dock);
    d.accountsReference = curRef;
    d.selectedAccounts = acctState.length;
    d.accounts = { state: "available", complete: true, cards: [] };
    return d;
  };
  const makeSaved = () => ({ schemaVersion: 1, reference: curRef, readAt: fixture.dock.readAt, accounts: { state: "available", complete: true, cards: clone(acctState) } });
  const srvCfg = { ...clone(fixture.server), servedBy: "panel", changes: "on", form: "a".repeat(64), accountCheck: true, accountSelectionReview: true, accountQuota: true, accountQuotaProviders: ["codex", "claude-code"] };
  w.fetch = async (url, opts) => {
    const path = String(url).split("?")[0].replace(/^.*\/s\/[^/]+\//, "");
    if (opts && opts.method === "POST" && path.startsWith("api/v1/account-checks/")) {
      const cid = path.split("/")[3];
      checkPosts.push(cid);
      curRef = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb";
      const item = acctState.find((x) => x.id === cid);
      if (item) {
        item.auth = { text: "Selected CLI reports login", state: "reported_present", freshness: "fresh", ageSeconds: 0, source: item.provider + " status" };
        item.plan = { text: "Max", state: "reported", value: "max", freshness: "fresh", source: item.provider + " status" };
        delete item.localAuth;
      }
      return { ok: true, status: 200, json: async () => ({ schemaVersion: 1, result: { outcome: "done", text: "Account login check completed." } }), text: async () => "" };
    }
    if (path === "api/v1/saved-accounts") {
      const body = makeSaved();
      return { ok: true, status: 200, json: async () => body, text: async () => JSON.stringify(body) };
    }
    const found = { "api/v1/dock": makeDock(), "api/v1/server": srvCfg, "api/v1/usage": fixture.usage }[path];
    return { ok: found !== undefined, status: found !== undefined ? 200 : 404, json: async () => clone(found), text: async () => JSON.stringify(found) };
  };
  w.TextEncoder = TextEncoder; w.scrollTo = () => {}; w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} }); w.Element.prototype.scrollIntoView = () => {};
  w.addEventListener("error", (e) => errs.push(String(e.message || e)));
  w.addEventListener("unhandledrejection", (e) => errs.push(String(e.reason || e)));
  w.eval(js);
  const tick = () => new Promise((r) => setTimeout(r, 25));
  await tick(); await tick(); await tick(); await tick();
  // Wait for bounded auto-check pass and reload.
  await tick(); await tick(); await tick(); await tick();
  if (checkPosts.length !== 2 || checkPosts.includes("00000000000000000000000000000003")) {
    errs.push(`expected 2 bounded auto-checks (skipping context_changed), got ${JSON.stringify(checkPosts)}`);
  }
  const cards = [...w.document.querySelectorAll("#pane .account-card")];
  if (cards.length !== 3) errs.push(`expected 3 account cards, got ${cards.length}`);
  else {
    if (!/Selected CLI reports login/.test(cards[0].textContent) || !/Max/.test(cards[0].textContent)) errs.push("auto-checked first card did not refresh login/plan");
    if (!/Review selection/.test(cards[2].textContent)) errs.push("context_changed card lacks Review selection action");
  }
  // Read-only view: verify no duplicate "Not checked" per unchecked row & localAuth file hint shows cleanly.
  const roRef = "cccccccccccccccccccccccccccccccc";
  const roDom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1:1/s/token/#/accounts", virtualConsole: vc });
  const rw = roDom.window;
  const roPosts = [];
  const roCards = [
    {
      id: "00000000000000000000000000000001", label: "Work Claude", provider: "claude-code", selection: "inherited",
      auth: { text: "Not checked", state: "unchecked", freshness: "unavailable" },
      plan: { text: "Not checked", state: "unavailable", freshness: "unavailable", missing: "not_checked" },
      configuredModel: { text: "Not recorded", state: "unavailable", freshness: "unavailable", missing: "not_recorded" },
      observedModel: { text: "Not recorded", state: "unavailable", freshness: "unavailable", missing: "not_recorded" },
      uses: "unavailable", identity: "selected_context_only", needsPerson: false
    },
    {
      id: "00000000000000000000000000000002", label: "Codex Local", provider: "codex", selection: "explicit_directory",
      localAuth: "file_present",
      auth: { text: "Not checked", state: "unchecked", freshness: "unavailable" },
      plan: { text: "Not checked", state: "unavailable", freshness: "unavailable", missing: "not_checked" },
      configuredModel: { text: "Not recorded", state: "unavailable", freshness: "unavailable", missing: "not_recorded" },
      observedModel: { text: "Not recorded", state: "unavailable", freshness: "unavailable", missing: "not_recorded" },
      uses: "unavailable", identity: "selected_context_only", needsPerson: false
    }
  ];
  rw.fetch = async (url, opts) => {
    if (opts && opts.method === "POST") roPosts.push(url);
    const path = String(url).split("?")[0].replace(/^.*\/s\/[^/]+\//, "");
    if (path === "api/v1/saved-accounts") {
      const body = { schemaVersion: 1, reference: roRef, readAt: fixture.dock.readAt, accounts: { state: "available", complete: true, cards: roCards } };
      return { ok: true, status: 200, json: async () => body, text: async () => JSON.stringify(body) };
    }
    const roDock = makeDock();
    roDock.accountsReference = roRef;
    roDock.selectedAccounts = roCards.length;
    const found = { "api/v1/dock": roDock, "api/v1/server": fixture.server, "api/v1/usage": fixture.usage }[path];
    return { ok: found !== undefined, status: found !== undefined ? 200 : 404, json: async () => clone(found), text: async () => JSON.stringify(found) };
  };
  rw.TextEncoder = TextEncoder; rw.scrollTo = () => {}; rw.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} }); rw.Element.prototype.scrollIntoView = () => {};
  rw.eval(js);
  await tick(); await tick(); await tick(); await tick();
  if (roPosts.length !== 0) errs.push("read-only panel sent POST requests on Accounts load");
  const roEls = [...rw.document.querySelectorAll("#pane .account-card")];
  const roNotChecked = (roEls[0]?.textContent.match(/Not checked/g) || []).length;
  if (roNotChecked !== 1) errs.push(`unchecked row repeated 'Not checked' ${roNotChecked} times, want 1`);
  if (!/Local login file present/.test(roEls[1]?.textContent || "")) errs.push("read-only Codex card lacked Local login file present hint");
  rw.close();
  w.close();
  for (const e of errs) failures.push("accounts: " + e);
}
// Ongoing usage is a reviewed, revocable setting, never a render-time provider call.
{
  const errs = [], vc = new VirtualConsole(); vc.on("jsdomError", e => errs.push(String(e.message)));
  const id = "a".repeat(32); let ref = "b".repeat(32), revision = 1;
  const dom = new JSDOM(html, {runScripts:"outside-only",pretendToBeVisual:true,url:"http://127.0.0.1:1/s/token/#/accounts/"+id,virtualConsole:vc});
  const w=dom.window, posts=[];
  const card={id,label:"Example usage updates",provider:"codex",selection:"inherited",auth:{text:"Login reported",state:"reported_present",freshness:"fresh"},plan:{text:"Plan unknown",state:"unavailable",freshness:"unavailable"},configuredModel:{text:"Not recorded",state:"unavailable",freshness:"unavailable"},observedModel:{text:"Not recorded",state:"unavailable",freshness:"unavailable"},uses:"unavailable",identity:"selected_context_only",needsPerson:false,usageUpdating:{state:"off",text:"Poll usage: off"}};
  card.quota={state:"reported",summary:{state:"reported",text:"Saved selected-context quota",source:"codex account/rateLimits/read",observedAt:"2030-03-04T12:00:00Z",freshness:"fresh",rows:[{name:"5-hour",text:"60% used · 40% remaining",usedPercent:60,remainingPercent:40,resetsAt:"2030-03-04T13:00:00Z"}]}};
  let accountClockNow=Date.parse("2030-03-04T12:00:00Z");w.Date.now=()=>accountClockNow;
  const clockTicks=[];const realInterval=w.setInterval.bind(w);w.setInterval=(fn,ms,...args)=>{if(ms===15000)clockTicks.push(fn);return realInterval(fn,ms,...args);};
  const server={...clone(fixture.server),servedBy:"panel",changes:"on",form:"a".repeat(64),accountQuota:true,accountUsageUpdating:true,accountCheck:false};
  w.fetch=async(url,opts)=>{
    const path=String(url).split("?")[0];let found;
    if(opts?.method==="POST"){
      const action=JSON.parse(opts.body).action, step=path.split("/").pop();posts.push({action,step});
      if(!path.startsWith("api/v1/account-usage-updates/")) errs.push("unasked provider/control request");
      found={schemaVersion:1};
      if(step==="prepare")found.preview={action,key:id,title:"Review usage updates",confirm:action==="enable_usage_updates"?"Poll usage":"Pause usage updates",form:"c".repeat(64),expiresAt:"2030-01-01T00:00:00Z",lines:[[{t:"Only this selection. Keep a panel running; no per-poll confirmation."}]],lost:"Read settings again",refused:"Unchanged"};
      else{ref=(++revision).toString(16).padStart(32,"0");card.usageUpdating=action==="enable_usage_updates"?{state:"enabled",text:"Poll usage: enabled",nextAttemptAt:"2030-01-01T01:00:00Z"}:{state:"off",text:"Poll usage: off"};found.result={outcome:"done",text:"Usage update setting saved"};}
    }else if(path==="api/v1/server")found=server;
    else if(path==="api/v1/saved-accounts")found={schemaVersion:1,reference:ref,readAt:fixture.dock.readAt,accounts:{state:"available",complete:true,cards:[clone(card)]}};
    else if(path==="api/v1/dock"){found=clone(fixture.dock);found.accountsReference=ref;found.selectedAccounts=1;found.accounts={state:"available",complete:true,cards:[]};}
    else if(path==="api/v1/usage")found=fixture.usage;
    return{ok:found!==undefined,status:found===undefined?404:200,json:async()=>clone(found),text:async()=>JSON.stringify(found)};
  };
  w.TextEncoder=TextEncoder;w.scrollTo=()=>{};w.matchMedia=()=>({matches:false,addEventListener(){},removeEventListener(){}});w.Element.prototype.scrollIntoView=()=>{};
  w.eval(js);const settle=()=>new Promise(r=>setTimeout(r,150));await settle();
  const button=text=>[...w.document.querySelectorAll("button")].find(b=>b.textContent===text);
  const click=async text=>{const b=button(text);if(!b){errs.push("missing button "+text);return;}b.click();await settle();};
  if(posts.length)errs.push("render started acquisition");
  await click("Poll usage…");
  if(posts.length!==1||posts[0].step!=="prepare")errs.push("enable skipped review");
  await click("Cancel");if(posts.length!==1)errs.push("cancel changed setting");
  await click("Poll usage…");await click("Poll usage");await click("Close");
  if(!w.document.querySelector(".account-usage-updating").textContent.includes("enabled"))errs.push("enabled status missing");
  const disclosure=w.document.querySelector(".account-card details");disclosure.open=true;const summary=disclosure.querySelector("summary");summary.focus();
  if(!w.document.querySelector(".account-quota").textContent.includes("40% remaining"))errs.push("usage controls hid saved quota");
  accountClockNow+=3600000;const postCount=posts.length;clockTicks.forEach(fn=>fn());
  const quotaBox=w.document.querySelector(".account-quota");
  if(!quotaBox.textContent.includes("Reset time passed")||!quotaBox.querySelector(".quota-stamp").textContent.includes("Older reading")||quotaBox.querySelector("meter:not([hidden])"))errs.push("enabled updates hid reset/stale evidence or assumed replenishment");
  if(!disclosure.open||w.document.activeElement!==summary||posts.length!==postCount)errs.push("clock tick changed focus/disclosure or submitted provider/settings action");
  if(!quotaBox.querySelector(".account-usage-updating").textContent.includes("enabled"))errs.push("clock tick hid enabled status");
  await click("Pause usage updates…");await click("Pause usage updates");await click("Close");
  if(card.usageUpdating.state!=="off"||posts.filter(p=>p.step==="confirm").length!==2)errs.push("revocation missing");
  for(const state of ["waiting","backoff","paused","default_pending","stopped"]){card.usageUpdating={state,text:"Fixture "+state};ref=(++revision).toString(16).padStart(32,"0");w.document.getElementById("refresh").click();await settle();if(!w.document.querySelector(".account-usage-updating").textContent.includes("Fixture "+state))errs.push(state+" not displayed");
    if(state==="default_pending"){const page=w.document.body.textContent;if(!page.includes("Updates on by default \u00B7 not started yet")||page.includes("Updates paused \u00B7 scheduler not running"))errs.push("an account not yet granted by default is labelled paused");if(!button("Pause usage updates…"))errs.push("no way to turn a default-pending account off");}
    if(state==="stopped"){const page=w.document.body.textContent;if(!page.includes("Updates stopped after failed reads")||page.includes("selection changed"))errs.push("a stop after failed reads is labelled as a changed selection");if(!button("Pause usage updates…")||!button("Review and enable again…"))errs.push("no way to turn a stopped account off or on again");}}
  // Off or paused says why; a provider with no reader offers no switch.
  for(const [u,want,offer] of [[{state:"off",reason:"no_usage_reader",text:"Fixture none"},"No usage reading \u00B7 provider has none",false],
    [{state:"off",reason:"paid_probe_only",text:"Fixture paid"},"Not read \u00B7 only a paid probe here",false],
    [{state:"off",reason:"not_signed_in",text:"Fixture signed out"},"Updates not running \u00B7 not signed in",true],
    [{state:"paused",reason:"needs_review",text:"Fixture review"},"Updates paused \u00B7 needs review",true]]){
    card.usageUpdating=u;ref=(++revision).toString(16).padStart(32,"0");w.document.getElementById("refresh").click();await settle();
    if(!w.document.body.textContent.includes(want))errs.push(u.reason+" not labelled "+want);
    if(!!(button("Poll usage…")||button("Pause usage updates…"))!==offer)errs.push(u.reason+(offer?" offers no switch":" offers a switch for a reader that does not exist"));}
  const routerQuota={state:"reported",summary:{state:"reported",text:"Read from the rate-limit headers of a live response",source:"router:response_headers",observedAt:"2030-03-04T12:58:00Z",freshness:"fresh",provenance:{version:1,retrievedAt:"2030-03-04T12:58:00Z",providerObservedAt:null},rows:[{name:"5-hour",text:"42% used · 58% remaining",usedPercent:42,remainingPercent:58,resetsAt:"2030-03-04T17:00:00Z"}]}};
  for(const [provider,accepted] of [["claude-code",true],["codex",false]]){
    card.provider=provider;card.quota=clone(routerQuota);accountClockNow=Date.parse("2030-03-04T13:00:00Z");ref=(++revision).toString(16).padStart(32,"0");w.document.getElementById("refresh").click();await settle();
    const stamp=w.document.querySelector(".account-quota .quota-stamp"),page=w.document.body.textContent;
    if(accepted&&(!stamp||!stamp.textContent.includes("From a live response 2 min ago")||!stamp.textContent.includes("via the account router")||stamp.textContent.includes("Provider freshness unknown")))errs.push("a router reading was not labelled as one: "+(stamp&&stamp.textContent));
    if(!accepted&&!page.includes("Quota reading rejected"))errs.push("a router reading was accepted for a "+provider+" card");}
  card.provider="codex";
  server.changes="off";w.document.getElementById("refresh").click();await settle();if(button("Pause usage updates…")||button("Poll usage…"))errs.push("read-only setting action offered");
  if(w.__renderError)errs.push(String(w.__renderError));dom.window.close();for(const e of errs)failures.push("usage updates: "+e);
}

// Overview Setup Map above the fold, categorized caution consistency, task-flow
// actions (question, deadline, send allowance, stale supervision, account drift),
// cross-surface resolution/replacement/supersession guards, and Accounts 5-state clarity.
{
  const errs = [];
  const vc = new VirtualConsole(); vc.on("jsdomError", (e) => errs.push(String(e.message || e)));
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1:1/s/token/#/", virtualConsole: vc });
  const w = dom.window;
  const acctCardsFixture = [
    {
      id: "10000000000000000000000000000001", label: "Core Codex", provider: "codex", selection: "explicit_directory",
      auth: { text: "Selected CLI reports login", state: "reported_present", freshness: "fresh" },
      plan: { text: "Pro", state: "reported", value: "pro", freshness: "fresh" },
      quota: { state: "reported", summary: { state: "reported", text: "Saved", source: "codex account/rateLimits/read", observedAt: "2030-03-04T12:00:00Z", freshness: "fresh", rows: [{ name: "5-hour", text: "38% used · 62% remaining", usedPercent: 38, remainingPercent: 62, resetsAt: "2099-01-01T00:00:00Z" }] } },
      usageUpdating: { state: "enabled", text: "Poll usage: enabled" }
    },
    {
      id: "10000000000000000000000000000002", label: "Studio Claude", provider: "claude-code", selection: "inherited",
      auth: { text: "Selected CLI reports login", state: "reported_present", freshness: "fresh" },
      plan: { text: "Max", state: "reported", value: "max", freshness: "fresh" },
      quota: { state: "reported", summary: { state: "reported", text: "Retrieved", source: "claude:get_usage", retrievedAt: "2030-03-04T12:00:00Z", freshness: "provider_unknown", rows: [{ name: "7-day", text: "100% used · 0% remaining", usedPercent: 100, remainingPercent: 0, resetsAt: "2099-01-02T00:00:00Z" }] } },
      usageUpdating: { state: "off", text: "Poll usage: off" }
    },
    {
      id: "10000000000000000000000000000003", label: "Ended Agy", provider: "antigravity", selection: "inherited",
      auth: { text: "Selected CLI reports login", state: "reported_present", freshness: "fresh" },
      plan: { text: "Pro", state: "reported", value: "pro", freshness: "fresh" },
      quota: { state: "reported", summary: { state: "reported", text: "Retrieved", source: "agy:/usage", retrievedAt: "2030-03-01T12:00:00Z", freshness: "provider_unknown", rows: [{ name: "5-hour", text: "82% used", usedPercent: 82, remainingPercent: 18, resetsAt: "2020-01-01T00:00:00Z", ended: true }] } }
    },
    {
      id: "10000000000000000000000000000004", label: "Reserve Codex", provider: "codex", selection: "explicit_directory",
      auth: { text: "Unavailable", state: "unavailable", freshness: "unavailable" },
      plan: { text: "Unavailable", state: "unavailable", freshness: "unavailable" },
      attention: "context_changed", reason: "context_changed",
      quota: { state: "unavailable", reason: "selection_review_required" },
      usageUpdating: { state: "paused", text: "Updates paused · selection changed" }
    }
  ];
  const baseDoc = clone(fixture.dock);
  const kQ = "l111111111111", kDl = "l222222222222", kSup = "l333333333333", kLim = "l444444444444", kRet = "l555555555555";
  const r1 = "r111111111111", r2 = "r222222222222", r3 = "r333333333333";
  let currentDock = {
    ...baseDoc,
    accountsReference: "ref_ux_v1",
    selectedAccounts: acctCardsFixture.length,
    accounts: { state: "available", complete: true, cards: [] },
    allClear: false, complete: true, needsLine: "3 loops need you",
    buildFreshness: { text: "Panel v0.3.0 · 1 daemon older", onIt: 4, notOnIt: 1 },
    versions: { newest: "v0.3.0", reference: "this_panel", summary: "1 place differs", behind: 1, lede: "Lede", rows: [], unrecorded: [], clients: "none" },
    needsYou: [
      { kind: "held", waiting: "asked", by: "check", key: kQ, loop: "atlas-question", since: "2026-11-27T11:00:00Z", sinceEvidence: "hold_recorded", reason: "Lane 1 is waiting for an answer.", note: "Approve schema change in docs/api.md", noteMasked: true, maskedNote: "Approve schema change in docs/api.md", waited: "Waiting 12 min", action: "Answer in Lane 1.", resume: "looptender resume -c CONFIG" },
      { kind: "held", waiting: "limit", by: "check", key: kDl, loop: "atlas-deadline", reason: "It reached its deadline.", waited: "Waiting 2 h", action: "Review deadline or mark finished.", resume: "looptender resume -c CONFIG" },
      { kind: "overdue", waiting: "checks", by: "check", key: kSup, loop: "drift-stale", reason: "Its checks have stopped: no check ran in awake window 1h 40m.", waited: "Waiting 2 d 10 h", action: "Inspect scheduler status." }
    ],
    routes: [
      { key: r1, provider: "codex", account: "codex-main", model: "gpt-5.2-codex", title: "gpt-5.2-codex", meta: ["Codex CLI", "group codex-main"], readiness: "ready", phrase: "Ready", usage: { availability: "unavailable", readLine: "No reading" }, runningNow: [], recordedFor: [], standby: [], unknown: [], leftBy: [] },
      { key: r2, provider: "claude-code", account: "claude-studio", model: "claude-sonnet-4-6", title: "claude-sonnet-4-6", meta: ["BB thread", "group claude-studio"], readiness: "ready", phrase: "Ready", usage: { availability: "unavailable", readLine: "No reading" }, runningNow: [], recordedFor: [], standby: [], unknown: [], leftBy: [] },
      { key: r3, provider: "codex", model: "gpt-5.2-codex", title: "BB default", meta: ["BB thread"], readiness: "unknown", phrase: "Unassigned", usage: { availability: "unavailable", readLine: "No reading" }, runningNow: [], recordedFor: [], standby: [], unknown: [], leftBy: [] }
    ],
    accountUses: [
      { card: acctCardsFixture[0].id, routes: [{ route: r1, title: "gpt-5.2-codex", loops: [kQ] }] },
      { context: true, selection: "bb_thread", routes: [{ route: r3, title: "BB default", loops: [kLim] }] }
    ],
    loops: [
      { ...clone(baseDoc.loops[0]), key: kQ, name: "atlas-question", state: "waiting_for_you", phrase: "Waiting for you", can: ["pause", "stop", "resume"], hold: { state: "held", phrase: "Held" }, currentRoute: { availability: "known", role: "main", name: "codex-a", tool: "codex", provider: "codex", model: "gpt-5.2-codex" }, identifiers: { registrationId: "reg_atlas_1", thread: "thr_alpha_1" }, lineage: { count: 1, from: kRet }, device: { text: "workstation-alpha" }, lastCheck: { availability: "recent", text: "Checked 2 min ago" }, lanes: { availability: "current", summary: "1 waiting · 1 working", lanes: [{ number: 1, state: "waiting", phrase: "Waiting for answer", title: "Schema bump" }] }, chain: { availability: "known", handoffOn: ["usage_limit"], how: "auto", brief: "1 ready", entries: [{ position: 0, route: r1, title: "gpt-5.2-codex", current: true, inUse: false, readiness: "current", meta: ["Codex CLI"], usage: { availability: "unavailable", readLine: "No reading" }, catalogAccount: { assigned: "by_you", card: acctCardsFixture[0].id, label: "Core Codex", check: "consistent" } }, { position: 1, route: r2, title: "claude-sonnet-4-6", current: false, inUse: false, readiness: "ready", meta: ["BB thread"], usage: { availability: "unavailable", readLine: "No reading" }, catalogAccount: { assigned: "by_you", card: acctCardsFixture[1].id, label: "Studio Claude", check: "not_verified" } }] } },
      { ...clone(baseDoc.loops[0]), key: kDl, name: "atlas-deadline", state: "waiting_for_you", phrase: "Deadline reached", can: ["archive", "stop", "resume"], hold: { state: "held", phrase: "Held" }, limits: [{ label: "Deadline", phrase: "Reached", reached: true, text: [{ t: "2026-11-25 14:00" }], effect: "Loop held at deadline" }], device: { text: "workstation-alpha" }, lastCheck: { availability: "recent", text: "Checked 5 min ago" }, chain: { availability: "known", entries: [{ position: 0, route: r1, title: "gpt-5.2-codex", current: true, inUse: false, meta: ["Codex CLI"], usage: { availability: "unavailable", readLine: "No reading" } }] } },
      { ...clone(baseDoc.loops[0]), key: kSup, name: "drift-stale", state: "not_checked_recently", phrase: "Checks stopped", supervisor: "not_answering", checkedBy: { kind: "ticks", text: "Checked by ticks" }, device: { text: "workstation-alpha" }, lastCheck: { availability: "stale", text: "Checked 2 d 10 h ago" }, chain: { availability: "known", entries: [{ position: 0, route: r3, title: "BB default", current: true, inUse: false, meta: ["BB thread"], usage: { availability: "unavailable", readLine: "No reading" }, catalogAccount: { assigned: "none" } }] } },
      { ...clone(baseDoc.loops[0]), key: kLim, name: "cedar-limit", state: "waiting_on_limit", phrase: "Waiting on limit", device: { text: "workstation-alpha" }, lastCheck: { availability: "recent", text: "Checked 1 min ago" }, chain: { availability: "known", entries: [{ position: 0, route: r3, title: "BB default", current: true, inUse: false, meta: ["BB thread"], usage: { availability: "unavailable", readLine: "No reading" }, catalogAccount: { assigned: "none" } }] } },
      { ...clone(baseDoc.loops[0]), key: kRet, name: "fable-legacy", state: "off", phrase: "Superseded", hold: { state: "superseded", phrase: "Superseded" }, archived: { at: "2026-11-20T00:00:00Z", continuedIn: { key: kQ, loop: "atlas-question" } }, device: { text: "workstation-alpha" }, chain: { availability: "known", entries: [] } }
    ]
  };
  const posts = [];
  let failDock = false;
  let delayDock = null;
  let deferredPrepare = Object.create(null);
  let deferredConfirm = Object.create(null);
  const srv = { ...clone(fixture.server), servedBy: "panel", version: "v0.3.0", changes: "on", sendAllowanceEdit: true, accountSelectionReview: true, accountQuota: true, accountQuotaProviders: ["codex", "claude-code", "antigravity"], form: "a".repeat(64) };
  w.fetch = async (url, opts) => {
    const rawUrl = String(url);
    const withIds = rawUrl.includes("identifiers=1");
    const path = rawUrl.split("?")[0].replace(/^.*\/s\/[^/]+\//, "");
    if (opts && opts.method === "POST") {
      posts.push(path);
      if (deferredPrepare[path]) {
        return deferredPrepare[path]();
      }
      if (deferredConfirm[path]) {
        return deferredConfirm[path]();
      }
      if (path === `api/v1/loops/${kQ}/prepare`) {
        return { ok: true, status: 200, json: async () => ({ schemaVersion: 1, preview: { action: "resume", key: kQ, title: "Resume?", confirm: "Confirm resume", form: "c".repeat(64), expiresAt: "2035-01-01T00:00:00Z", lines: [[{ t: "Confirm parent resume." }]], lost: "lost", refused: "refused" } }) };
      }
      if (path === `api/v1/loops/${kQ}/confirm`) {
        return { ok: true, status: 200, json: async () => ({ schemaVersion: 1, result: { outcome: "done", text: "Resumed" } }) };
      }
      return { ok: false, status: 404, json: async () => ({}) };
    }
    if (path === "api/v1/saved-accounts") {
      const p = { schemaVersion: 1, reference: currentDock.accountsReference, accounts: { state: "available", complete: true, cards: clone(acctCardsFixture) } };
      return { ok: true, status: 200, json: async () => p, text: async () => JSON.stringify(p) };
    }
    if (path === "api/v1/dock") {
      if (delayDock) await delayDock();
      if (failDock) return Promise.reject(new Error("simulated fetch failure"));
      const snap = clone(currentDock);
      snap.identifiers = withIds;
      if (!withIds) {
        for (const n of snap.needsYou) {
          if (n.noteMasked && n.maskedNote) { n.note = n.maskedNote; delete n.maskedNote; }
        }
        for (const lp of snap.loops) {
          delete lp.identifiers;
          if (lp.currentRoute) delete lp.currentRoute.name;
          if (lp.lanes && Array.isArray(lp.lanes.lanes)) {
            for (const ln of lp.lanes.lanes) {
              if (ln.title || ln.titleEvidence === "recorded") ln.titleEvidence = "withheld";
              delete ln.title; delete ln.key;
            }
          }
        }
      }
      return { ok: true, status: 200, json: async () => snap, text: async () => JSON.stringify(snap) };
    }
    const found = { "api/v1/server": srv, "api/v1/usage": fixture.usage }[path];
    return { ok: found !== undefined, status: found !== undefined ? 200 : 404, json: async () => clone(found), text: async () => JSON.stringify(found) };
  };
  w.TextEncoder = TextEncoder; w.scrollTo = () => {}; w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} }); w.Element.prototype.scrollIntoView = () => {};
  w.eval(js);
  const tick = () => new Promise((r) => setTimeout(r, 30));
  const settle = async () => { await tick(); await tick(); await tick(); await tick(); };
  await settle();

  if (posts.length !== 0) errs.push("Home render fired unexpected POST calls: " + JSON.stringify(posts));
  const readlineText = w.document.getElementById("readline")?.textContent || "";
  // Short on the page; the whole sentence ("Saved records read at …") is its tooltip.
  const readlineTitle = w.document.getElementById("readline")?.title || "";
  if (!/^Read \S/.test(readlineText) || !/^Saved records read at /.test(readlineTitle)) errs.push("readline is not short with its sentence as the tooltip: " + readlineText + " | " + readlineTitle);
  if ((w.document.getElementById("build-pill")?.textContent || "").includes("v0.3.0") === false) errs.push("header build-pill missing v0.3.0");
  if (/\bnodes?\b/i.test(w.document.body.textContent || "")) errs.push("rendered panel UI contains banned word node(s)");

  // Setup Map precedes Attention section in DOM
  const paneChildren = [...w.document.getElementById("pane").children];
  const mapIdx = paneChildren.findIndex((x) => x.id === "setup-map");
  const attnIdx = paneChildren.findIndex((x) => x.id === "attention-section");
  if (mapIdx < 0 || attnIdx < 0 || mapIdx > attnIdx) errs.push(`Setup Map (${mapIdx}) must precede Attention (${attnIdx})`);

  // Consistent categorized counts across picker badge and map filters
  const pickTitle = w.document.querySelector("#picker .pick-needs .pick-name")?.textContent;
  const pickCount = w.document.querySelector("#picker .pick-needs .count")?.textContent;
  const pickSub = w.document.querySelector("#picker .pick-needs .pick-state")?.textContent || "";
  if (pickTitle !== "Overview") errs.push(`sidebar home title mismatch: ${pickTitle}`);
  if (pickCount !== "2" || !pickSub.includes("1 checks stopped") || !pickSub.includes("1 at limit")) errs.push(`picker categorized counts wrong: count=${pickCount} sub=${pickSub}`);
  const decChip = w.document.querySelector('[data-focus="filter-decisions"]')?.textContent;
  const chkChip = w.document.querySelector('[data-focus="filter-checks"]')?.textContent;
  if (decChip !== "Decisions & bounds (2)" || chkChip !== "Checks stopped (1)") errs.push(`filter chips mismatch: ${decChip} | ${chkChip}`);

  // Stub map column/card boxes so drawSetupEdges renders badges and arrowheads in JSDOM.
  const origGetRect = w.HTMLElement.prototype.getBoundingClientRect;
  let tightRouteCards = false;
  w.HTMLElement.prototype.getBoundingClientRect = function () {
    const mkRect = (x, y, wPx, hPx) => ({ x, y, left: x, top: y, right: x + wPx, bottom: y + hPx, width: wPx, height: hPx });
    if (this.id === "graph-canvas") {
      const nCards = Math.max(this.querySelectorAll("#col-loops .map-card").length, this.querySelectorAll("#col-routes .map-card").length);
      return mkRect(0, 0, 1040, Math.max(800, nCards * 96 + 120));
    }
    // Accounts on the left, then routes, then loops: the map's flow.
    if (this.id === "col-accounts") return mkRect(0, 0, 285, 700);
    if (this.id === "col-routes") return mkRect(390, 0, 275, 700);
    if (this.id === "col-loops") return mkRect(740, 0, 300, 700);
    if (this.classList?.contains("map-card")) {
      const col = this.closest("#col-loops, #col-routes, #col-accounts");
      const idx = col ? [...col.querySelectorAll(".map-card")].indexOf(this) : 0;
      const x = col?.id === "col-routes" ? 390 : col?.id === "col-loops" ? 740 : 0;
      const wPx = col?.id === "col-routes" ? 275 : col?.id === "col-loops" ? 300 : 285;
      const pitch = tightRouteCards && col?.id === "col-routes" ? 10 : 96;
      const hPx = tightRouteCards && col?.id === "col-routes" ? 10 : 76;
      return mkRect(x, 40 + idx * pitch, wPx, hPx);
    }
    return origGetRect.call(this);
  };
  const checkGraphBadges = (label) => {
    const bgs = [...w.document.querySelectorAll("#graph-svg .edge-badge-bg")];
    const txts = [...w.document.querySelectorAll("#graph-svg .edge-badge-text")];
    const polys = [...w.document.querySelectorAll("#graph-svg polygon")];
    if (!bgs.length || bgs.length !== txts.length) errs.push(`${label}: expected matching badge rects (${bgs.length}) and labels (${txts.length})`);
    if (polys.some((p) => !p.getAttribute("class")?.split(/\s+/).includes("edge-arrow"))) errs.push(`${label}: arrowhead polygon missing edge-arrow class`);
    const boxes = bgs.map((r) => ({ x: parseFloat(r.getAttribute("x")), y: parseFloat(r.getAttribute("y")), w: parseFloat(r.getAttribute("width")), h: parseFloat(r.getAttribute("height")) }));
    for (let i = 0; i < boxes.length; i++) {
      for (let j = i + 1; j < boxes.length; j++) {
        const a = boxes[i], b = boxes[j];
        if (Math.abs((a.x + a.w / 2) - (b.x + b.w / 2)) < (a.w + b.w) / 2 + 1 && Math.abs((a.y + a.h / 2) - (b.y + b.h / 2)) < (a.h + b.h) / 2 + 1) {
          errs.push(`${label}: overlapping edge badges at (${a.x},${a.y}) and (${b.x},${b.y})`);
        }
      }
    }
    return { boxes, txts };
  };

  // Select card in Setup Map -> highlight + inspector + Esc clear
  w.document.querySelector('[data-focus="map-loop-' + kQ + '"]').click(); await settle();
  if (!w.document.getElementById("map-inspector")?.textContent.includes("BB unverified") || !w.document.querySelector('[data-focus="map-loop-' + kSup + '"]')?.classList.contains("is-dimmed")) {
    errs.push("selecting loop in Setup Map did not highlight/inspector/dim properly");
  }
  checkGraphBadges("loop-selected");
  w.document.dispatchEvent(new w.KeyboardEvent("keydown", { key: "Escape" })); await settle();
  if (w.document.querySelector('[data-focus="map-loop-' + kQ + '"]')?.classList.contains("is-selected")) errs.push("Escape did not clear map selection");

  // Exercise badgeCollides stepping when arrival ports sit closer than badge height
  tightRouteCards = true;
  w.document.querySelector('[data-focus="map-loop-' + kQ + '"]').click(); await settle();
  checkGraphBadges("tight-arrival-collision-avoided");
  tightRouteCards = false;
  w.document.dispatchEvent(new w.KeyboardEvent("keydown", { key: "Escape" })); await settle();

  // Select shared route in Setup Map -> converging multi-loop badges stay non-overlapping
  w.document.querySelector('[data-focus="map-route-' + r1 + '"]').click(); await settle();
  checkGraphBadges("shared-route-selected");
  // Arrows run left to right, account → route → loop: every arrowhead's tip is
  // on the left edge of a route (x 390) or a loop (x 740), and a route shared
  // by several loops takes one arrowhead, from its account, never a pile.
  const tips = [...w.document.querySelectorAll("#graph-svg polygon.edge-arrow")].map((poly) => poly.getAttribute("points").split(" ")[1].split(",").map(Number));
  if (!tips.length || tips.some(([x]) => Math.abs(x - 389) > 2 && Math.abs(x - 739) > 2)) errs.push("map arrows do not all point right, into routes and loops: " + JSON.stringify(tips));
  const routeTipYs = tips.filter(([x]) => Math.abs(x - 389) <= 2).map(([, y]) => Math.round(y));
  if (new Set(routeTipYs).size !== routeTipYs.length) errs.push("a route card took more than one arrowhead: " + JSON.stringify(routeTipYs));
  if (!tips.some(([x]) => Math.abs(x - 739) <= 2)) errs.push("no arrow reached a loop card");
  w.document.dispatchEvent(new w.KeyboardEvent("keydown", { key: "Escape" })); await settle();

  // Select shared account with 16 loops x 2 multi-digit routes (#10/#11) -> 0 overlaps, 32 badges
  const savedDockLoops = clone(currentDock.loops);
  const savedDockRoutes = clone(currentDock.routes);
  const savedDockNeeds = clone(currentDock.needsYou);
  const sharedCardId = acctCardsFixture[0].id;
  const makeDenseGraph = (nLoops, nRoutes) => {
    currentDock.needsYou = [];
    currentDock.routes = Array.from({ length: nRoutes }, (_, j) => ({
      key: `rdense${j}`, provider: "codex", account: "codex-main", model: "gpt-5.2-codex",
      title: `Dense route ${j + 1}`, meta: ["Codex CLI"], readiness: "ready", phrase: "Ready",
      usage: { availability: "unavailable", readLine: "No reading" }, runningNow: [], recordedFor: [], standby: [], unknown: [], leftBy: []
    }));
    currentDock.loops = Array.from({ length: nLoops }, (_, i) => ({
      ...clone(savedDockLoops[0]),
      key: `ldense${String(i).padStart(4, "0")}`,
      name: `dense-loop-${i + 1}`,
      state: "supervising", phrase: "Supervising",
      hold: undefined, lanes: { availability: "none_recorded", lanes: [], omitted: 0 },
      chain: {
        availability: "known",
        handoffOn: ["usage_limit"],
        entries: Array.from({ length: nRoutes }, (_, j) => ({
          position: 9 + j, route: `rdense${j}`, title: `Dense route ${j + 1}`,
          current: j === 0, inUse: j === 0, readiness: j === 0 ? "in_use" : "ready",
          meta: ["Codex CLI"], usage: { availability: "unavailable", readLine: "No reading" },
          catalogAccount: { assigned: "by_you", card: sharedCardId, check: "consistent" }
        }))
      }
    }));
  };
  makeDenseGraph(16, 2);
  w.document.getElementById("refresh").click(); await settle();
  w.document.querySelector(`[data-focus="map-acct-acct:${sharedCardId}"]`)?.click(); await settle();
  const dense16x2 = checkGraphBadges("account-16x2-multidigit");
  if (dense16x2.boxes.length !== 32 || Math.min(...dense16x2.boxes.map((b) => b.w)) < 28) {
    errs.push(`account-16x2-multidigit: expected 32 badges >=28px wide, got ${dense16x2.boxes.length}`);
  }
  if (!w.document.getElementById("map-badge-fallback")?.hidden) {
    errs.push("account-16x2-multidigit: expected fallback notice hidden when all badges fit");
  }

  // A BB route that states no account shows what was observed, never "Unassigned":
  // on the saved account's node when an entry names the directory, and as
  // "No saved account" with the command when none does.
  makeDenseGraph(1, 3);
  currentDock.loops[0].chain.entries[0].catalogAccount = { assigned: "none", context: "c0" };
  currentDock.loops[0].chain.entries[0].observedAccount = { state: "directory_of", provider: "codex", card: sharedCardId, label: "Fixture", text: "running on the directory of Fixture \u00B7 login last checked 2030-01-01", seen: "seen 3 h ago, in the environment a supervisor was started with" };
  currentDock.loops[0].chain.entries[1].catalogAccount = { assigned: "none", context: "c1" };
  currentDock.loops[0].chain.entries[1].observedAccount = { state: "no_entry", provider: "codex", text: "running on a directory no saved account names.", command: "looptender accounts add --label NAME" };
  currentDock.loops[0].chain.entries[2].catalogAccount = { assigned: "none", context: "c2" };
  currentDock.loops[0].chain.entries[2].observedAccount = { state: "unknown", reason: "not_observed", provider: "codex", text: "unknown: nothing has been observed yet." };
  w.document.getElementById("refresh").click(); await settle();
  const obsCard = (j) => w.document.querySelector('[data-focus="map-route-rdense' + j + '"]')?.textContent || "";
  if (!obsCard(0).includes("Observed") || obsCard(0).includes("Unassigned")) errs.push("observed route still reads Unassigned: " + obsCard(0));
  if (!obsCard(1).includes("No saved account") || obsCard(1).includes("Unassigned")) errs.push("a directory no account names is not said: " + obsCard(1));
  if (!obsCard(2).includes("Unassigned")) errs.push("a route with no observation lost Unassigned: " + obsCard(2));
  if (!w.document.querySelector('[data-focus="map-acct-acct:unbound"]')) errs.push("the unbound node is gone though two routes have no saved account");
  w.document.querySelector('[data-focus="map-route-rdense0"]')?.click(); await settle();
  if (!w.document.body.textContent.includes("Observed: running on the directory of Fixture \u00B7 login last checked 2030-01-01 (seen 3 h ago, in the environment a supervisor was started with)")) errs.push("the observation's words and age are not shown for the selected route");
  // Back to the shared account, which the checks below expect to be selected.
  w.document.querySelector(`[data-focus="map-acct-acct:${sharedCardId}"]`)?.click(); await settle();

  // Exhaust bounded search with 16 loops x 6 routes -> 0 overlaps + accessible fallback notice & List view switch
  makeDenseGraph(16, 6);
  w.document.getElementById("refresh").click(); await settle();
  checkGraphBadges("account-16x6-exhausted");
  const supAttr = parseInt(w.document.getElementById("graph-svg")?.getAttribute("data-suppressed-badges") || "0", 10);
  const fbNode = w.document.getElementById("map-badge-fallback");
  if (supAttr <= 0 || !fbNode || fbNode.hidden || !fbNode.textContent.includes("omitted to avoid overlap")) {
    errs.push(`account-16x6-exhausted: expected suppressed count and visible fallback notice (suppressed=${supAttr})`);
  }
  w.document.querySelector('[data-focus="map-fallback-list"]')?.click(); await settle();
  if (w.document.getElementById("setup-map")?.getAttribute("data-map-mode") !== "list" || !w.document.querySelector("#setup-list .list-route-chain")?.textContent.includes("#10")) {
    errs.push("map-fallback-list button did not open accessible List view with full route chain");
  }
  w.document.querySelector('[data-focus="mode-map"]')?.click(); await settle();
  w.document.dispatchEvent(new w.KeyboardEvent("keydown", { key: "Escape" })); await settle();
  currentDock.loops = savedDockLoops;
  currentDock.routes = savedDockRoutes;
  currentDock.needsYou = savedDockNeeds;
  w.document.getElementById("refresh").click(); await settle();

  // Task flow 1: Question -> Open question drawer with honest G9 copy
  const qCard = w.document.querySelector(`#attention-section [data-issue-key="${kQ}"]`);
  const qPrim = qCard?.querySelector(".task-actions .btn.is-primary")?.textContent;
  if (qPrim !== "Open question") errs.push("question primary action wrong: " + qPrim);
  qCard?.querySelector(`[data-focus="open-question-${kQ}"]`)?.click(); await tick();
  const qDrawer = w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"][data-drawer-mode="question"]`);
  if (!qDrawer || !qDrawer.textContent.includes("not yet emitted") || !qDrawer.textContent.includes("contract gap G9")) errs.push("Open question drawer missing honest G9 disclosure");

  // Adversarial Test A: Emitted currentRoute changes ONLY (reason, note, since unchanged) -> invalidates open drawer + pending Confirm
  w.document.querySelector(`[data-focus="act-resume-${kQ}"]`)?.click(); await settle();
  if (!w.document.querySelector('[data-focus="change-confirm"]')) errs.push("expected Confirm resume button after prepare");
  currentDock.loops[0].currentRoute = { availability: "known", role: "fallback", name: "claude-b", tool: "claude-code", provider: "claude-code", model: "claude-sonnet-4-6" };
  w.document.getElementById("refresh").click(); await settle();
  if (w.document.querySelector('[data-focus="change-confirm"]') || w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"]`)) {
    errs.push("stale confirm/drawer stayed open after emitted currentRoute changed");
  }
  if (!w.document.querySelector(".issue-stale-banner")?.textContent.includes("updated")) errs.push("missing stale-issue banner when currentRoute changed");

  // Adversarial Test B: Emitted identifiers.thread changes ONLY -> invalidates open drawer + pending Confirm
  w.document.getElementById("identifiers").click(); await settle();
  w.document.querySelector(`[data-focus="open-question-${kQ}"]`)?.click(); await tick();
  if (!w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"]`)?.textContent.includes("bb thread open thr_alpha_1")) {
    errs.push("expected bb thread open thr_alpha_1 in question drawer with identifiers on");
  }
  w.document.querySelector(`[data-focus="act-resume-${kQ}"]`)?.click(); await settle();
  currentDock.loops[0].identifiers.thread = "thr_beta_2";
  w.document.getElementById("refresh").click(); await settle();
  if (w.document.querySelector('[data-focus="change-confirm"]') || w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"]`)) {
    errs.push("stale confirm/drawer stayed open after emitted identifiers.thread changed");
  }
  w.document.getElementById("identifiers").click(); await settle();

  // Adversarial Test C: Failed refresh immediately marks retained cards & open drawer Unconfirmed without any extra click/render
  w.document.querySelector(`[data-focus="open-question-${kQ}"]`)?.click(); await tick();
  failDock = true;
  w.document.getElementById("refresh").click(); await settle();
  const failedBadge = w.document.querySelector(`#attention-section [data-issue-key="${kQ}"] .unconfirmed-badge`);
  const failedDrawerBadge = w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"] .unconfirmed-badge`);
  const failedResumeBtn = w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"] [data-focus="act-resume-${kQ}"]`);
  if (!failedBadge || !failedBadge.textContent.includes("last read failed") || !failedDrawerBadge || !failedResumeBtn?.disabled) {
    errs.push("failed refresh must immediately show Unconfirmed on retained card/drawer and disable writes");
  }
  failDock = false;
  w.document.getElementById("refresh").click(); await settle();

  // Adversarial Test D: complete=true + loop.evidence="partial" immediately renders Unconfirmed
  currentDock.loops[0].evidence = "partial";
  w.document.getElementById("refresh").click(); await settle();
  const partialBadge = w.document.querySelector(`#attention-section [data-issue-key="${kQ}"] .unconfirmed-badge`);
  if (!partialBadge || !partialBadge.textContent.includes("partial")) errs.push("partial loop evidence lacked immediate Unconfirmed badge");
  currentDock.loops[0].evidence = "available";
  w.document.getElementById("refresh").click(); await settle();

  // Adversarial Test E: complete=false omitting an active need must retain it as Unconfirmed and fail-close pending confirm (never falsely resolve), then clear on complete=true
  if (!w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"]`)) {
    w.document.querySelector(`[data-focus="open-question-${kQ}"]`)?.click(); await tick();
  }
  w.document.querySelector(`[data-focus="act-resume-${kQ}"]`)?.click(); await settle();
  if (!w.document.querySelector('[data-focus="change-confirm"]')) errs.push("expected prepared confirm before incomplete test");
  const savedQNeed = clone(currentDock.needsYou[0]);
  const savedQLoop = clone(currentDock.loops[0]);
  currentDock.needsYou = currentDock.needsYou.filter((x) => x.key !== kQ);
  currentDock.loops = currentDock.loops.filter((x) => x.key !== kQ);
  currentDock.complete = false;
  w.document.getElementById("refresh").click(); await settle();
  const incCardBadge = w.document.querySelector(`#attention-section [data-issue-key="${kQ}"] .unconfirmed-badge`);
  const incResumeBtn = w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"] [data-focus="act-resume-${kQ}"]`);
  if (!incCardBadge || !incCardBadge.textContent.includes("omitted from incomplete read") || !incResumeBtn?.disabled || w.document.querySelector('[data-focus="change-confirm"]')) {
    errs.push("complete=false omitting need must retain Unconfirmed card/drawer, disable writes, and cancel prepared confirm");
  }
  // Once complete=true confirms kQ is gone, it clears cleanly
  currentDock.complete = true;
  w.document.getElementById("refresh").click(); await settle();
  if (w.document.querySelector(`#attention-section [data-issue-key="${kQ}"]`)) errs.push("need omitted on complete=true read stayed stuck after complete read");
  currentDock.needsYou.unshift(savedQNeed);
  currentDock.loops.unshift(savedQLoop);
  w.document.getElementById("refresh").click(); await settle();

  // Adversarial Test F: Out-of-order deferred prepare race — slow A must not overwrite newer B
  let resA, resB;
  deferredPrepare[`api/v1/loops/${kQ}/prepare`] = () => new Promise((r) => { resA = r; });
  deferredPrepare[`api/v1/loops/${kDl}/prepare`] = () => new Promise((r) => { resB = r; });
  w.document.querySelector(`[data-focus="open-question-${kQ}"]`)?.click(); await tick();
  w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"] [data-focus="act-resume-${kQ}"]`)?.click(); await tick();
  w.document.querySelector(`[data-focus="review-deadline-${kDl}"]`)?.click(); await tick();
  w.document.querySelector(`.task-drawer[data-drawer-key="${kDl}"] [data-focus="act-archive-${kDl}"]`)?.click(); await tick();
  resB({ ok: true, status: 200, json: async () => ({ schemaVersion: 1, preview: { action: "archive", key: kDl, title: "Archive deadline loop?", confirm: "Confirm archive B", form: "b".repeat(64), expiresAt: "2035-01-01T00:00:00Z", lines: [[{ t: "Archive B." }]], lost: "lost", refused: "refused" } }) });
  await settle();
  resA({ ok: true, status: 200, json: async () => ({ schemaVersion: 1, preview: { action: "resume", key: kQ, title: "Late stale A", confirm: "Stale confirm A", form: "c".repeat(64), expiresAt: "2035-01-01T00:00:00Z", lines: [[{ t: "Stale A." }]], lost: "lost", refused: "refused" } }) });
  await settle();
  if (w.document.querySelector('[data-focus="change-confirm"]')?.textContent !== "Confirm archive B") {
    errs.push("out-of-order deferred prepare A overwrote newer review B: " + w.document.querySelector('[data-focus="change-confirm"]')?.textContent);
  }
  deferredPrepare = Object.create(null);
  w.document.querySelector('[data-focus="change-cancel"]')?.click(); await tick();
  w.document.dispatchEvent(new w.KeyboardEvent("keydown", { key: "Escape" })); await tick();

  // Adversarial Test G: P3 privacy-only toggle preserves baseFp & keeps drawer open
  currentDock.loops[0].lanes.lanes[0] = { number: 1, state: "waiting", phrase: "Waiting for answer", title: "FICTIONAL-PRIVATE-LANE", titleEvidence: "recorded", key: "lane_priv_1" };
  currentDock.needsYou[0].note = "Approve /private/path/secret.md";
  currentDock.needsYou[0].noteMasked = true;
  currentDock.needsYou[0].maskedNote = "Approve [hidden]";
  w.document.getElementById("identifiers").click(); await settle();
  w.document.querySelector(`[data-focus="open-question-${kQ}"]`)?.click(); await tick();
  if (!w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"]`)?.textContent.includes("FICTIONAL-PRIVATE-LANE")) {
    errs.push("expected FICTIONAL-PRIVATE-LANE when identifiers are on");
  }
  w.document.getElementById("identifiers").click(); await settle();
  if (!w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"]`)) errs.push("privacy-only toggle closed question drawer");
  if (w.document.querySelector(".issue-stale-banner")) errs.push("privacy-only toggle showed stale issue banner");
  if (w.document.body.textContent.includes("FICTIONAL-PRIVATE-LANE") || w.document.body.textContent.includes("/private/path/secret.md")) {
    errs.push("private lane title or note leaked after identifiers toggled off");
  }

  // Adversarial Test H: P2 retained private lane title scrubbed on incomplete omission AND hidden during delayed identifiers-on reply
  w.document.getElementById("identifiers").click(); await settle();
  if (w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"]`)) {
    w.document.dispatchEvent(new w.KeyboardEvent("keydown", { key: "Escape" })); await tick();
  }
  const savedHNeed = clone(currentDock.needsYou[0]);
  const savedHLoop = clone(currentDock.loops[0]);
  currentDock.complete = false;
  currentDock.needsYou = currentDock.needsYou.filter((x) => x.key !== kQ);
  currentDock.loops = currentDock.loops.filter((x) => x.key !== kQ);
  w.document.getElementById("identifiers").click(); await settle();
  if (!w.document.querySelector(`#attention-section [data-issue-key="${kQ}"]`)) errs.push("incomplete read omitted kQ before Test H");
  w.document.querySelector(`[data-focus="open-question-${kQ}"]`)?.click(); await tick();
  if (w.document.body.textContent.includes("FICTIONAL-PRIVATE-LANE") || w.document.body.textContent.includes("thr_alpha_1") || !w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"]`)?.textContent.includes("title withheld")) {
    errs.push("retained omitted drawer leaked private identifiers or omitted title withheld label");
  }
  currentDock.complete = true;
  currentDock.needsYou.unshift(savedHNeed);
  currentDock.loops.unshift(savedHLoop);
  w.document.getElementById("refresh").click(); await settle();
  // Delayed identifiers-on reply when toggled off mid-flight
  w.document.getElementById("identifiers").click(); await settle();
  if (!w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"]`)) {
    w.document.querySelector(`[data-focus="open-question-${kQ}"]`)?.click(); await tick();
  }
  let resDelayed;
  delayDock = () => new Promise((r) => { resDelayed = r; });
  w.document.getElementById("refresh").click(); await tick();
  w.document.getElementById("identifiers").click(); await tick();
  if (w.document.body.textContent.includes("FICTIONAL-PRIVATE-LANE")) {
    errs.push("private lane title remained visible immediately after toggling identifiers off while refresh in flight");
  }
  delayDock = null; resDelayed(); await settle();
  if (w.document.body.textContent.includes("FICTIONAL-PRIVATE-LANE")) {
    errs.push("delayed identifiers-on reply leaked private lane title after identifiers turned off");
  }
  if (w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"]`)) {
    w.document.dispatchEvent(new w.KeyboardEvent("keydown", { key: "Escape" })); await tick();
  }

  // Adversarial Test I: P2 confirmChange serial guard prevents late confirm A from overwriting B or resurrecting cancelled review
  let confResolveA, confRejectA;
  w.document.querySelector(`[data-focus="open-question-${kQ}"]`)?.click(); await tick();
  w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"] [data-focus="act-resume-${kQ}"]`)?.click(); await settle();
  deferredConfirm[`api/v1/loops/${kQ}/confirm`] = () => new Promise((r) => { confResolveA = r; });
  w.document.querySelector('[data-focus="change-confirm"]')?.click(); await tick();
  deferredPrepare[`api/v1/loops/${kDl}/prepare`] = () => Promise.resolve({ ok: true, status: 200, json: async () => ({ schemaVersion: 1, preview: { action: "archive", key: kDl, title: "Archive B?", confirm: "Confirm archive B", form: "b".repeat(64), expiresAt: "2035-01-01T00:00:00Z", lines: [[{ t: "Archive B." }]], lost: "lost", refused: "refused" } }) });
  w.document.querySelector(`[data-focus="review-deadline-${kDl}"]`)?.click(); await tick();
  w.document.querySelector(`.task-drawer[data-drawer-key="${kDl}"] [data-focus="act-archive-${kDl}"]`)?.click(); await settle();
  confResolveA({ ok: true, status: 200, json: async () => ({ schemaVersion: 1, result: { outcome: "done", text: "Late A finished" } }) });
  await settle();
  if (w.document.querySelector('[data-focus="change-confirm"]')?.textContent !== "Confirm archive B") {
    errs.push("late confirm A overwrote active review B");
  }
  if (!w.document.querySelector('[data-bg-outcome="1"]')?.textContent.includes("Late A finished")) {
    errs.push("superseded confirm A outcome was not preserved separately");
  }
  w.document.querySelector('[data-focus="dismiss-bg-outcome"]')?.click(); await tick();
  w.document.querySelector('[data-focus="change-cancel"]')?.click(); await tick();

  // Uncertain late confirm A must not resurrect a cancelled review
  w.document.querySelector(`[data-focus="open-question-${kQ}"]`)?.click(); await tick();
  w.document.querySelector(`.task-drawer[data-drawer-key="${kQ}"] [data-focus="act-resume-${kQ}"]`)?.click(); await settle();
  deferredConfirm[`api/v1/loops/${kQ}/confirm`] = () => new Promise((_, rej) => { confRejectA = rej; });
  w.document.querySelector('[data-focus="change-confirm"]')?.click(); await tick();
  w.document.querySelector(`[data-focus="review-deadline-${kDl}"]`)?.click(); await tick();
  w.document.querySelector(`.task-drawer[data-drawer-key="${kDl}"] [data-focus="act-archive-${kDl}"]`)?.click(); await settle();
  w.document.querySelector('[data-focus="change-cancel"]')?.click(); await tick();
  confRejectA(new Error("timeout"));
  await settle();
  if (w.document.querySelector('[data-focus="change-result"]')) errs.push("late failed confirm A resurrected cancelled changeBox result");
  if (!w.document.querySelector('[data-bg-outcome="1"]')?.textContent.includes("uncertain")) {
    errs.push("late failed confirm A did not surface preserved uncertain outcome");
  }
  w.document.querySelector('[data-focus="dismiss-bg-outcome"]')?.click(); await tick();
  w.document.dispatchEvent(new w.KeyboardEvent("keydown", { key: "Escape" })); await tick();
  deferredPrepare = Object.create(null);
  deferredConfirm = Object.create(null);
  currentDock.loops[0].lanes.lanes[0] = { number: 1, state: "waiting", phrase: "Waiting for answer", title: "Schema bump" };
  currentDock.needsYou[0].note = "Approve schema change in docs/api.md";
  currentDock.needsYou[0].maskedNote = "Approve schema change in docs/api.md";

  // Transition 1b: Original question resolved while loop stays held for a separate bound reason (send allowance)
  currentDock.needsYou[0] = { kind: "held", waiting: "limit", by: "check", key: kQ, loop: "atlas-question", reason: "It reached its limit on messages sent.", waited: "Waiting 1 min", action: "Review send allowance." };
  currentDock.loops[0].limits = [{ label: "Send allowance", phrase: "50 / 50", reached: true, text: [{ t: "50 / 50 sends" }] }];
  w.document.getElementById("refresh").click(); await settle();
  if (!w.document.querySelector(`[data-focus="act-set_send_allowance-${kQ}"]`)) errs.push("separate remaining hold did not render Review send allowance action");

  // Transition 1c: Direct lane loopKey target on Open question
  currentDock.needsYou[0] = { kind: "held", waiting: "asked", by: "check", key: kQ, loop: "atlas-question", reason: "Waiting on sub-loop.", waited: "Waiting 2 min", action: "Answer in sub-loop." };
  currentDock.loops[0].lanes = { availability: "current", summary: "1 waiting", lanes: [{ number: 1, state: "waiting", phrase: "Waiting for answer", loop: "cedar-limit", loopKey: kLim }] };
  w.document.getElementById("refresh").click(); await settle();
  const qDirect = w.document.querySelector(`[data-focus="open-question-${kQ}"]`);
  if (!qDirect || qDirect.tagName !== "A" || !qDirect.getAttribute("href")?.endsWith("#/loop/" + kLim)) errs.push("Open question did not link directly to registered waiting lane loop");

  // Transition 2: Superseded loop clears pending actions & shows non-resumable guidance on complete read
  currentDock.needsYou = currentDock.needsYou.filter((x) => x.key !== kQ);
  currentDock.loops[0].state = "off"; currentDock.loops[0].phrase = "Superseded";
  currentDock.loops[0].hold = { state: "superseded", phrase: "Superseded" };
  currentDock.loops[0].archived = { at: "2030-03-04T12:05:00Z", continuedIn: { key: kRet, loop: "fable-legacy" } };
  w.document.getElementById("refresh").click(); await settle();
  if (w.document.querySelector(`#attention-section [data-issue-key="${kQ}"]`)) errs.push("externally resolved/superseded question remained after complete read");
  w.document.querySelector('[data-focus="filter-retired"]')?.click(); await tick();
  if (!w.document.querySelector(`[data-focus="map-loop-${kQ}"]`)?.textContent.includes("Superseded — do not resume")) errs.push("superseded loop lacked Superseded — do not resume guidance");

  // Transition 3: Deadline card Review deadline + Stale supervision Inspect supervision
  w.document.querySelector(`[data-focus="review-deadline-${kDl}"]`)?.click(); await tick();
  const dlDr = w.document.querySelector(`.task-drawer[data-drawer-key="${kDl}"][data-drawer-mode="deadline"]`);
  if (!dlDr || !dlDr.textContent.includes("2026-11-25 14:00") || !dlDr.textContent.includes("G11")) errs.push("deadline drawer missing deadline value or G11 gap note");
  w.document.querySelector(`[data-focus="inspect-supervision-${kSup}"]`)?.click(); await tick();
  const supDr = w.document.querySelector(`.task-drawer[data-drawer-key="${kSup}"][data-drawer-mode="supervision"]`);
  if (!supDr || !supDr.textContent.includes("Supervisor did not answer")) errs.push("supervision drawer missing verified cause");

  // Transition 4: Recovering structured state renders calmly without fabricated controls
  currentDock.complete = true;
  currentDock.loops[3].state = "recovering"; currentDock.loops[3].phrase = "Recovering"; currentDock.loops[3].recovering = true;
  w.document.getElementById("refresh").click(); await settle();
  if (!w.document.querySelector(`[data-focus="map-loop-${kLim}"]`)?.textContent.includes("Recovering")) errs.push("Recovering structured state not rendered");

  // Transition 5: Accounts view 5-category strip, context_changed vs 100% vs ended windows folded into Previous readings
  w.location.hash = "#/accounts"; w.dispatchEvent(new w.Event("hashchange")); await settle();
  // Compact cards are the default and carry no summary strip; Detailed has it.
  if (w.document.querySelector(".acct-summary-strip")) errs.push("compact Accounts (the default) still showed the summary strip");
  w.document.querySelector('[data-focus="acct-density-detailed"]')?.click(); await settle();
  const stripTxt = w.document.querySelector(".acct-summary-strip")?.textContent || "";
  if (!stripTxt.includes("Recent local read · provider time unknown") || !stripTxt.includes("Context review needed") || stripTxt.includes("Fresh measured quota")) errs.push("Accounts summary strip missing expected provenance-aware buckets: " + stripTxt);
  const endedFold = w.document.querySelectorAll(".acct-prev");
  if (!endedFold.length || !w.document.body.textContent.includes("Window ended · current quota unknown")) errs.push("ended Antigravity window was not folded behind Previous readings");
  if (!w.document.body.textContent.includes("Context review needed — not a quota limit") || !w.document.body.textContent.includes("Updates not reported by this panel build")) errs.push("context_changed or missing usageUpdating label missing on Accounts");

  // Transition 6: Read-only boundary disables send allowance editing with explicit reason
  w.location.hash = "#/"; w.dispatchEvent(new w.Event("hashchange")); await settle();
  srv.changes = "off"; srv.sendAllowanceEdit = false;
  currentDock.needsYou = [{ kind: "held", waiting: "limit", by: "check", key: kQ, loop: "atlas-question", reason: "It reached its limit on messages sent.", waited: "Waiting 1 min", action: "Review send allowance." }];
  currentDock.loops[0].state = "waiting_for_you"; currentDock.loops[0].phrase = "Waiting for you"; currentDock.loops[0].hold = { state: "held" }; delete currentDock.loops[0].archived;
  currentDock.loops[0].limits = [{ label: "Send allowance", phrase: "50 / 50", reached: true, text: [{ t: "50 / 50 sends" }] }];
  w.document.getElementById("refresh").click(); await settle();
  const roAllowBtn = w.document.querySelector(`[data-focus="act-set_send_allowance-${kQ}"]`);
  if (!roAllowBtn || !roAllowBtn.disabled || !w.document.querySelector(`#attention-section [data-issue-key="${kQ}"]`)?.textContent.includes("Read-only or in-thread")) {
    errs.push("read-only send allowance button should be disabled with explicit explanation");
  }

  w.close();
  for (const e of errs) failures.push("overview-ux: " + e);
}

// Quota provenance v1 consumer migration with actual #588 fixtures, legacy absent
// fallback, malformed fail-closed matrix, clock progression, reset, and collection modes.
{
  const errs = [];
  const vc = new VirtualConsole(); vc.on("jsdomError", (e) => errs.push(String(e.message || e)));
  const prov588 = JSON.parse(readFileSync(new URL("./quota_provenance_588_fixture.json", import.meta.url), "utf8"));
  const cards588 = JSON.parse(readFileSync(new URL("./quota_provenance_588_cards.json", import.meta.url), "utf8"));
  const baseCards = clone(cards588.accounts.cards);
  const claude588 = clone(prov588.accountQuotas.accounts.find((x) => x.provider === "claude-code"));
  const agy588 = clone(prov588.accountQuotas.accounts.find((x) => x.provider === "antigravity"));
  const mkCard = (id, label, provider, summary, extra = {}) => ({
    id, label, provider, selection: "explicit_directory",
    auth: { text: "Selected CLI reports login", state: "reported_present", freshness: "fresh", source: provider + " status", observedAt: "2030-03-04T12:00:00Z" },
    plan: { text: "Pro", state: "reported", value: "pro", freshness: "fresh", source: provider + " status", observedAt: "2030-03-04T12:00:00Z" },
    configuredModel: { text: "Not recorded", state: "unavailable", freshness: "unavailable", missing: "not_recorded" },
    observedModel: { text: "Not recorded", state: "unavailable", freshness: "unavailable", missing: "not_recorded" },
    quota: { state: summary.state || "reported", source: summary.source, freshness: summary.freshness, summary },
    usageUpdating: { state: "off", text: "Poll usage: off" },
    ...extra,
  });
  const legacyCodex = clone(baseCards[0].quota.summary);
  delete legacyCodex.provenance;
  const badVerSummary = clone(baseCards[0].quota.summary);
  badVerSummary.provenance = { version: 2, retrievedAt: "2030-03-04T11:59:00Z", providerObservedAt: null };
  badVerSummary.text = "SHOULD_NEVER_APPEAR_BAD_VERSION";
  badVerSummary.rows = [{ name: "Bad row", text: "77% used", usedPercent: 77, remainingPercent: 23, resetsAt: "2030-03-17T17:46:40Z" }];
  const badNonNullProv = clone(baseCards[0].quota.summary);
  badNonNullProv.provenance = { version: 1, retrievedAt: "2030-03-04T11:59:00Z", providerObservedAt: "2030-03-04T11:59:00Z" };
  badNonNullProv.text = "SHOULD_NEVER_APPEAR_NONNULL_PROVIDER";
  const badSubMs = clone(baseCards[0].quota.summary);
  badSubMs.observedAt = "2030-03-04T11:59:00Z";
  badSubMs.provenance = { version: 1, retrievedAt: "2030-03-04T11:59:00.000000001Z", providerObservedAt: null };
  badSubMs.text = "SHOULD_NEVER_APPEAR_SUBMS_CONFLICT";
  const badPresentNull = clone(claude588.summary);
  badPresentNull.provenance = null;
  badPresentNull.text = "SHOULD_NEVER_APPEAR_PRESENT_NULL";

  const provCards = [
    { ...baseCards[0], usageUpdating: { state: "enabled", text: "Poll usage: enabled" } }, // #588 v1 codex fresh + resets 2030-03-17
    baseCards[1], // #588 v1 codex stale + ended primary + failedRefreshAt
    baseCards[2], // #588 unavailable no_windows
    mkCard("99000000000000000000000000000001", "Legacy Codex", "codex", legacyCodex),
    mkCard("99000000000000000000000000000002", "V1 Claude", "claude-code", clone(claude588.summary)),
    mkCard("99000000000000000000000000000003", "V1 Antigravity", "antigravity", clone(agy588.summary)),
    mkCard("99000000000000000000000000000004", "Bad Version Codex", "codex", badVerSummary),
    mkCard("99000000000000000000000000000005", "Bad NonNull Provider", "codex", badNonNullProv),
    mkCard("99000000000000000000000000000006", "Bad SubMs Conflict", "codex", badSubMs),
    mkCard("99000000000000000000000000000007", "Bad Present Null", "claude-code", badPresentNull),
  ];
  const provDock = clone(fixture.dock);
  delete provDock.accountsReference;
  provDock.readAt = "2030-03-04T12:00:00Z";
  provDock.accounts = { state: "available", complete: true, cards: provCards };
  const provClockNowStart = Date.parse("2030-03-04T12:00:00Z");
  let provNow = provClockNowStart;
  const provIntervals = [];
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1:1/s/token/#/", virtualConsole: vc });
  const w = dom.window;
  w.Date = class extends Date {
    constructor(...args) { super(...(args.length ? args : [provNow])); }
    static now() { return provNow; }
  };
  w.setInterval = (fn) => { provIntervals.push(fn); return provIntervals.length; };
  w.clearInterval = () => {};
  w.fetch = async (url, opts) => {
    const path = String(url).split("?")[0].replace(/^.*\/s\/[^/]+\//, "");
    if (opts && opts.method === "POST") { errs.push("unsolicited POST: " + path); return { ok: false, status: 500, json: async () => ({}), text: async () => "{}" }; }
    let payload;
    if (path === "api/v1/server") payload = { schemaVersion: 1, servedBy: "panel", version: "v0.3.0-dev", changes: "off", accountQuota: true, accountQuotaProviders: ["codex", "claude-code", "antigravity"] };
    else if (path === "api/v1/dock") payload = clone(provDock);
    else if (path === "api/v1/usage") payload = clone(fixture.usage);
    return { ok: payload !== undefined, status: payload === undefined ? 404 : 200, json: async () => clone(payload), text: async () => JSON.stringify(payload) };
  };
  w.TextEncoder = TextEncoder; w.scrollTo = () => {}; w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} }); w.Element.prototype.scrollIntoView = () => {};
  w.eval(js);
  const settle = () => new Promise((r) => setTimeout(r, 150));
  await settle();

  // Check Home Setup Map cards do not claim Measured and reject malformed provenance.
  const colAcctsText = w.document.getElementById("col-accounts")?.textContent || "";
  if (colAcctsText.includes("Measured") || colAcctsText.includes("Older snapshot")) errs.push("Home map showed legacy Measured/Older snapshot claim: " + colAcctsText);
  // The card says the reading and its age; that the provider's own freshness
  // is unknown is kept on the card as its tooltip.
  const colAcctsTitles = [...(w.document.getElementById("col-accounts")?.querySelectorAll(".map-card-meta[title]") || [])].map((n) => n.title).join(" | ");
  if (!colAcctsTitles.includes("Retrieved (provider freshness unknown)") || !colAcctsTitles.includes("Local read (provider freshness unknown)")) errs.push("Home map lost the provider-freshness-unknown caveat: " + colAcctsTitles);
  if (!/retrieved \S/.test(colAcctsText) || !/\bread \S/.test(colAcctsText)) errs.push("Home map account cards lack the reading's age: " + colAcctsText);
  if (!colAcctsText.includes("Quota rejected · invalid provenance metadata") || colAcctsText.includes("77%")) errs.push("Home map failed to reject malformed provenance card cleanly");

  // Navigate to #/accounts and inspect summary strip + expanded v1/legacy/malformed cards.
  w.location.hash = "#/accounts"; w.dispatchEvent(new w.Event("hashchange")); await settle();
  w.document.querySelector('[data-focus="acct-density-detailed"]')?.click(); await settle();
  const stripText = w.document.querySelector(".acct-summary-strip")?.textContent || "";
  if (!stripText.includes("Recent local read · provider time unknown") || !stripText.includes("Older local read · provider time unknown") || !stripText.includes("Window ended, unavailable, or rejected") || stripText.includes("Fresh measured quota")) {
    errs.push("Accounts summary strip wrong provenance buckets: " + stripText);
  }
  const acctsBody = w.document.body.textContent;
  for (const leaked of ["SHOULD_NEVER_APPEAR_BAD_VERSION", "SHOULD_NEVER_APPEAR_NONNULL_PROVIDER", "SHOULD_NEVER_APPEAR_SUBMS_CONFLICT", "SHOULD_NEVER_APPEAR_PRESENT_NULL", "77%"]) {
    if (acctsBody.includes(leaked)) errs.push("malformed provenance card leaked content: " + leaked);
  }
  const acctsHtmlCards = [...w.document.querySelectorAll(".account-card")];
  for (const li of acctsHtmlCards) li.querySelector("details").open = true;
  if (!w.document.body.textContent.includes("Provider observation time is unavailable (provenance v1; local retrieval time only)")) errs.push("expanded v1 provenance notice missing");
  if (!w.document.body.textContent.includes("Provider observation time is unavailable (legacy local read timestamp)")) errs.push("expanded legacy fallback notice missing");
  if (!w.document.body.textContent.includes("Quota provenance metadata was invalid or unsupported. No usage is assumed.")) errs.push("expanded malformed rejection message missing");

  // Clock advancement across reset and collection state changes keep retrieval provenance untouched.
  provNow = Date.parse("2030-03-18T00:00:00Z");
  provIntervals.forEach((fn) => fn());
  const firstWin = acctsHtmlCards[0].querySelectorAll(".quota-window")[0];
  if (!firstWin || !firstWin.textContent.includes("Window ended · Last reading")) errs.push("clock advancement across reset failed to end v1 window");
  if (firstWin && firstWin.querySelector("meter:not([hidden])")) errs.push("ended v1 window left active meter visible");

  // Future device clock relative to v1 retrievedAt displays Time unavailable, never recent.
  provNow = Date.parse("2030-03-04T10:00:00Z");
  provIntervals.forEach((fn) => fn());
  if (!w.document.body.textContent.includes("Time unavailable · device clock is before the reading")) errs.push("future clock relative to retrievedAt missing safety warning");

  for (const colState of ["off", "waiting", "enabled", "backoff"]) {
    provDock.accounts.cards[0].usageUpdating = { state: colState, text: "State " + colState };
    w.document.getElementById("refresh").click(); await settle();
    if (!w.document.body.textContent.includes("Provider observation time is unavailable (provenance v1; local retrieval time only)")) errs.push("collection mode " + colState + " erased v1 provenance notice");
  }

  if (w.__renderError) errs.push(String(w.__renderError));
  dom.window.close();
  for (const e of errs) failures.push("quota-provenance: " + e);
}

// End-to-end real HTTP + fetch/Response raw duplicate/escaped-equivalent provenance keys
// across both api/v1/dock (inline accounts) and api/v1/saved-accounts (reference fetch).
{
  const errs = [];
  const cards588 = JSON.parse(readFileSync(new URL("./quota_provenance_588_cards.json", import.meta.url), "utf8"));
  const baseCard = clone(cards588.accounts.cards[0]);
  baseCard.label = "Fictional HTTP Provenance Check";
  baseCard.quota.summary.rows = [{ name: "Fictional window", text: "77% used · 23% remaining", usedPercent: 77, remainingPercent: 23, resetsAt: "2030-03-17T17:46:40Z" }];
  const goodProv = JSON.stringify(baseCard.quota.summary.provenance);
  const ts = baseCard.quota.summary.provenance.retrievedAt;
  const legacyCard = clone(baseCard);
  delete legacyCard.quota.summary.provenance;
  const rawCases = [
    ["valid", true, false, JSON.stringify(baseCard)],
    ["legacy_absent", true, false, JSON.stringify(legacyCard)],
    ["invalid_version", false, true, JSON.stringify(baseCard).replace('"version":1', '"version":2')],
    ["dup_version_2_1", false, true, JSON.stringify(baseCard).replace('"version":1', '"version":2,"version":1')],
    ["dup_version_1_2", false, true, JSON.stringify(baseCard).replace('"version":1', '"version":1,"version":2')],
    ["dup_version_equal", false, true, JSON.stringify(baseCard).replace('"version":1', '"version":1,"version":1')],
    ["dup_provider_ts_null", false, true, JSON.stringify(baseCard).replace('"providerObservedAt":null', '"providerObservedAt":"2030-03-04T12:00:00Z","providerObservedAt":null')],
    ["dup_provider_null_ts", false, true, JSON.stringify(baseCard).replace('"providerObservedAt":null', '"providerObservedAt":null,"providerObservedAt":"2030-03-04T12:00:00Z"')],
    ["dup_provider_null_null", false, true, JSON.stringify(baseCard).replace('"providerObservedAt":null', '"providerObservedAt":null,"providerObservedAt":null')],
    ["escaped_dup_retrieval_conflict", false, true, JSON.stringify(baseCard).replace('"retrievedAt":"' + ts + '"', '"retrievedAt":"2030-03-04T12:00:01Z","retrieved\\u0041t":"' + ts + '"')],
    ["escaped_dup_retrieval_equal", false, true, JSON.stringify(baseCard).replace('"retrievedAt":"' + ts + '"', '"retrievedAt":"' + ts + '","retrieved\\u0041t":"' + ts + '"')],
    ["dup_provenance_null_good", false, true, JSON.stringify(baseCard).replace('"provenance":' + goodProv, '"provenance":null,"provenance":' + goodProv)],
    ["dup_summary_bad_good", false, true, JSON.stringify(baseCard).replace('"summary":{', '"summary":{"state":"reported","provenance":{"version":2}},"summary":{')],
  ];
  for (const endpoint of ["dock", "saved-accounts"]) {
    for (const [kind, wantQuota, wantRejected, rawCard] of rawCases) {
      const accountsRaw = '{"state":"available","complete":true,"cards":[' + rawCard + ']}';
      const unrelatedDock = {
        schemaVersion: 1, complete: true, readAt: "2030-03-04T12:00:00Z", refreshSeconds: 3600,
        registry: { availability: "available" }, loops: [{ key: "lu1", name: "unrelated-loop", state: "supervising", phrase: "Supervising", currentRoute: { availability: "known", tool: "BB thread" }, can: [] }], needsYou: []
      };
      if (endpoint === "saved-accounts") unrelatedDock.accountsReference = "fictional-ref";
      let rawDock = JSON.stringify(unrelatedDock).replace('"name":"unrelated-loop"', '"name":"x","name":"unrelated-loop","note":"\\"version\\":2,\\"version\\":1"');
      rawDock = rawDock.replace(/}$/, endpoint === "dock" ? ',"accounts":' + accountsRaw + '}' : '}');
      const rawSaved = '{"schemaVersion":1,"reference":"fictional-ref","accounts":' + accountsRaw + '}';
      const server = http.createServer((req, res) => {
        res.setHeader("Content-Type", "application/json");
        res.setHeader("Connection", "close");
        if (req.url.includes("api/v1/dock")) res.end(rawDock);
        else if (req.url.includes("api/v1/saved-accounts")) res.end(rawSaved);
        else if (req.url.includes("api/v1/server")) res.end(JSON.stringify({ schemaVersion: 1, servedBy: "panel", changes: "off", accountQuota: true, accountQuotaProviders: ["codex"] }));
        else { res.statusCode = 404; res.end("{}"); }
      });
      await new Promise((r) => server.listen(0, "127.0.0.1", r));
      const origin = "http://127.0.0.1:" + server.address().port;
      const vc = new VirtualConsole(); vc.on("jsdomError", (e) => errs.push(`${endpoint}/${kind}: ` + String(e.message || e)));
      const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: origin + "/s/fictional/#/accounts", virtualConsole: vc });
      const w = dom.window;
      w.fetch = (url, opts) => fetch(new URL(url, w.location.href), opts);
      w.TextEncoder = TextEncoder;
      w.Date = class extends Date { constructor(...a) { super(...(a.length ? a : ["2030-03-04T12:00:00Z"])); } static now() { return Date.parse("2030-03-04T12:00:00Z"); } };
      w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
      w.scrollTo = () => {}; w.Element.prototype.scrollIntoView = () => {};
      w.eval(js);
      await new Promise((r) => setTimeout(r, 180));
      const txt = w.document.body.textContent || "";
      const cardsN = w.document.querySelectorAll(".account-card").length;
      if (cardsN !== 1) errs.push(`${endpoint}/${kind}: expected 1 card, got ${cardsN}`);
      if (txt.includes("77% used") !== wantQuota) errs.push(`${endpoint}/${kind}: quotaDisplayed=${txt.includes("77% used")} want ${wantQuota}`);
      if (txt.includes("Quota provenance rejected") !== wantRejected) errs.push(`${endpoint}/${kind}: rejected=${txt.includes("Quota provenance rejected")} want ${wantRejected}`);
      if (w.__renderError) errs.push(`${endpoint}/${kind}: ` + String(w.__renderError));
      dom.window.close();
      if (server.closeAllConnections) server.closeAllConnections();
      await new Promise((r) => server.close(r));
    }
  }
  for (const e of errs) failures.push("raw-http-provenance: " + e);
}

// Shared-account warning deduplication (1 item per shared account, never 1 per loop)
// plus concise Setup Map and Accounts view indicators.
{
  const errs = [];
  const baseDoc = clone(fixture.dock);
  const baseCards = [
    {
      id: "20000000000000000000000000000001", label: "Shared Claude", provider: "claude-code", selection: "explicit_directory",
      auth: { text: "Selected CLI reports login", state: "reported_present", freshness: "fresh" },
      plan: { text: "Max", state: "reported", value: "max", freshness: "fresh" },
      quota: { state: "reported", summary: { state: "reported", text: "Retrieved", source: "claude:get_usage", retrievedAt: "2030-03-04T12:00:00Z", freshness: "provider_unknown", rows: [{ name: "7-day", text: "90% used · 10% remaining", usedPercent: 90, remainingPercent: 10, resetsAt: "2099-01-02T00:00:00Z" }] } },
      usageUpdating: { state: "enabled", text: "Poll usage: enabled" }
    },
    {
      id: "20000000000000000000000000000002", label: "Reserve Claude", provider: "claude-code", selection: "explicit_directory",
      auth: { text: "Selected CLI reports login", state: "reported_present", freshness: "fresh" },
      plan: { text: "Pro", state: "reported", value: "pro", freshness: "fresh" },
      quota: { state: "reported", summary: { state: "reported", text: "Retrieved", source: "claude:get_usage", retrievedAt: "2030-03-04T12:00:00Z", freshness: "provider_unknown", rows: [{ name: "7-day", text: "20% used · 80% remaining", usedPercent: 20, remainingPercent: 80, resetsAt: "2099-01-02T00:00:00Z" }] } },
      usageUpdating: { state: "off", text: "Poll usage: off" }
    }
  ];
  const shDock = {
    schemaVersion: 1,
    readOnly: true,
    readAt: "2030-03-04T12:00:00Z",
    refreshSeconds: 15,
    staleAfterSeconds: 1800,
    identifiers: false,
    complete: true,
    allClear: true,
    unread: 0,
    needsLine: "Nothing needs you",
    lede: "3 loops, 3 supervising.",
    registry: { availability: "available", count: 3, omitted: 0 },
    needsYou: [],
    worth: [],
    notices: [],
    routesSummary: { count: 1, inUse: 3, trouble: 0, picker: "1 route", total: "1 route", inUseText: "3 running now", problem: "none" },
    routes: [{ key: "rsh1", provider: "claude-code", model: "claude-sonnet-4-6", title: "claude-sonnet-4-6", meta: ["BB thread"], readiness: "ready", phrase: "Ready", usage: { availability: "unavailable", readLine: "No reading" }, runningNow: [], recordedFor: [], standby: [], unknown: [], leftBy: [] }],
    accounts: { state: "available", complete: true, cards: baseCards },
    accountUses: [
      { card: baseCards[0].id, routes: [{ route: "rsh1", title: "claude-sonnet-4-6", bbThread: true, loops: ["sh1", "sh2", "sh3"] }] }
    ],
    accountUse: [
      {
        handle: "acct_1",
        label: baseCards[0].label,
        provider: baseCards[0].provider,
        entries: [{ handle: "acct_1", label: baseCards[0].label }],
        loops: [
          { loop: "fictional-alpha", basis: "stated", provider: baseCards[0].provider },
          { loop: "fictional-beta", basis: "stated", provider: baseCards[0].provider },
          { loop: "fictional-gamma", basis: "observed", provider: baseCards[0].provider, bbThread: true }
        ],
        quotaState: "reported",
        windows: [{ name: "7-day", kind: "weekly", usedPercent: 90, remainingPercent: 10, projection: { state: "projected", text: "at this rate used up in ~1h", beforeReset: true, timeToLimitSeconds: 3600 } }],
        warning: {
          code: "shared_near_limit",
          loops: 3,
          trigger: "both",
          window: "7-day",
          text: `${baseCards[0].label}: 3 loops on it, 7-day 90% used, at this rate used up in ~1h; ${baseCards[1].label} has 80% left, read 5m ago.`,
          note: "BB starts all Claude threads in one CLAUDE_CONFIG_DIR; looptender cannot move a BB thread to another account.",
          alternatives: [{ handle: "acct_2", label: baseCards[1].label, remainingPercent: 80, freshness: "fresh" }]
        }
      }
    ],
    sharedAccountNeeds: [
      {
        key: "acct_1",
        handle: "acct_1",
        label: baseCards[0].label,
        provider: baseCards[0].provider,
        code: "shared_near_limit",
        trigger: "both",
        window: "7-day",
        loops: ["fictional-alpha", "fictional-beta", "fictional-gamma"],
        text: `${baseCards[0].label}: 3 loops on it, 7-day 90% used, at this rate used up in ~1h; ${baseCards[1].label} has 80% left, read 5m ago.`,
        note: "BB starts all Claude threads in one CLAUDE_CONFIG_DIR; looptender cannot move a BB thread to another account."
      }
    ],
    loops: [
      { ...clone(baseDoc.loops[0]), key: "sh1", name: "fictional-alpha", state: "supervising", phrase: "Supervising", can: ["pause"], chain: { availability: "known", entries: [{ position: 0, route: "rsh1", title: "claude-sonnet-4-6", current: true, inUse: true, readiness: "current", meta: ["BB thread"], catalogAccount: { assigned: "by_you", card: baseCards[0].id, label: baseCards[0].label, check: "consistent" } }] } },
      { ...clone(baseDoc.loops[0]), key: "sh2", name: "fictional-beta", state: "supervising", phrase: "Supervising", can: ["pause"], chain: { availability: "known", entries: [{ position: 0, route: "rsh1", title: "claude-sonnet-4-6", current: true, inUse: true, readiness: "current", meta: ["BB thread"], catalogAccount: { assigned: "by_you", card: baseCards[0].id, label: baseCards[0].label, check: "consistent" } }] } },
      { ...clone(baseDoc.loops[0]), key: "sh3", name: "fictional-gamma", state: "supervising", phrase: "Supervising", can: ["pause"], chain: { availability: "known", entries: [{ position: 0, route: "rsh1", title: "claude-sonnet-4-6", current: true, inUse: true, readiness: "current", meta: ["BB thread"], catalogAccount: { assigned: "by_you", card: baseCards[0].id, label: baseCards[0].label, check: "consistent" } }] } }
    ]
  };
  const vc = new VirtualConsole();
  vc.on("jsdomError", (e) => errs.push(String(e.message || e)));
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1/s/test/#/home", virtualConsole: vc });
  const w = dom.window;
  w.fetch = async (url) => {
    const path = String(url).split("?")[0].replace(/^.*\/s\/[^/]+\//, "");
    const p = path === "api/v1/dock" ? clone(shDock) : path === "api/v1/server" ? { ...clone(fixture.server), servedBy: "panel", version: "v0.4.0", changes: "off" } : path === "api/v1/usage" ? clone(fixture.usage) : {};
    return { ok: true, status: 200, json: async () => p, text: async () => JSON.stringify(p) };
  };
  w.TextEncoder = TextEncoder;
  w.Date = class extends Date { constructor(...a) { super(...(a.length ? a : ["2030-03-04T12:00:00Z"])); } static now() { return Date.parse("2030-03-04T12:00:00Z"); } };
  w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  w.scrollTo = () => {}; w.Element.prototype.scrollIntoView = () => {};
  w.eval(js);
  await new Promise((r) => setTimeout(r, 80));

  const sharedCards = w.document.querySelectorAll("#attention-section .account-shared-card");
  if (sharedCards.length !== 1) errs.push(`expected exactly 1 deduplicated shared-account card in Needs attention, got ${sharedCards.length}`);
  if (!(w.document.getElementById("setup-map")?.textContent || "").includes("3 loops sharing · near limit")) {
    errs.push("Setup Map account card missing shared near limit indicator");
  }
  w.location.hash = "#/accounts";
  w.dispatchEvent(new w.HashChangeEvent("hashchange"));
  await new Promise((r) => setTimeout(r, 40));
  const acText = w.document.getElementById("pane")?.textContent || "";
  if (!acText.includes("3 loops") || !acText.includes("Shared near limit")) {
    errs.push("Accounts view missing loop-count or Shared near limit indicator");
  }
  if (!w.document.querySelector(".account-shared-warning")) {
    errs.push("Accounts view missing .account-shared-warning detail box");
  }
  if (w.__renderError) errs.push(String(w.__renderError));
  dom.window.close();
  for (const e of errs) failures.push("shared-account-warning: " + e);
}

// Route Ladder View mode, What-if simulator, per-loop Uses Standard / Custom
// scope, detail popover, info disclosure, and collapsed Advanced fold.
{
  const errs = [];
  const baseDoc = clone(fixture.dock);
  const kStd = "l666666666666";
  const kCust = "l777777777777";
  const ladderRungs = [
    {
      id: "r_pri", rank: 1, primary: true, provider: "claude-code", accountHandle: "acct_1", accountLabel: "Personal Claude",
      group: "claude-personal", host: "Claude thread", model: "claude-opus-4-6", effort: "high", takeover: "same_thread",
      probe: { status: "ok", at: "2030-03-04T11:50:00Z" },
      limit: { active: false, resetsAt: "2030-03-04T15:40:00Z", source: "header" },
      health: "ok", runningLoops: 2, badge: "running", badgeTone: "brand", badgeLabel: "Running · 2 loops",
      badgeTooltip: "2 loops are on this route now.", capability: "Same thread", reachable: false
    },
    {
      id: "r_codex", rank: 2, primary: false, provider: "codex", accountHandle: "acct_2", accountLabel: "Codex Plus",
      group: "codex-plus", host: "Codex thread", model: "gpt-5.2-codex", effort: "high", takeover: "new_thread",
      probe: { status: "ok", at: "2030-03-04T11:45:00Z" }, limit: { active: false }, health: "ok",
      runningLoops: 1, badge: "running", badgeTone: "brand", badgeLabel: "Running · 1 loop",
      badgeTooltip: "1 loop is on this route now.", capability: "New thread · 2 left", reachable: true
    },
    {
      id: "r_same", rank: 3, primary: false, provider: "claude-code", accountHandle: "acct_1", accountLabel: "Work Claude",
      group: "claude-work", host: "Claude thread", model: "claude-sonnet-4-6", effort: "high", takeover: "new_thread",
      probe: { status: "ok", at: "2030-03-04T11:40:00Z" }, limit: { active: false }, health: "ok",
      sameLoginAs: "r_pri", sameLoginRank: 1, runningLoops: 0, badge: "same_login", badgeTone: "neutral",
      badgeLabel: "Same login as #1", badgeTooltip: "Shares a login with an earlier route in this chat host, so it cannot take over here.",
      capability: "New thread · 2 left", reachable: false, skipReason: "skipped_same_login"
    },
    {
      id: "r_test", rank: 4, primary: false, provider: "antigravity", accountHandle: "acct_3", accountLabel: "Spare Agy",
      group: "agy-spare", host: "Headless CLI", model: "gemini-3.1-pro", effort: "medium", takeover: "headless",
      probe: { status: "none" }, limit: { active: false }, health: "ok",
      runningLoops: 0, badge: "needs_test", badgeTone: "amber", badgeLabel: "Needs test",
      badgeTooltip: "Run a one-time test before this route can take over.", capability: "Headless",
      reachable: false, skipReason: "skipped_needs_test"
    },
    {
      id: "r_rest", rank: 5, primary: false, provider: "codex", accountHandle: "acct_4", accountLabel: "Restricted Box",
      group: "codex-rest", host: "Headless CLI", model: "gpt-5.2-codex", effort: "low", takeover: "headless",
      probe: { status: "ok", at: "2030-03-04T11:30:00Z" }, limit: { active: false }, health: "restricted",
      runningLoops: 0, badge: "restricted", badgeTone: "red", badgeLabel: "Restricted",
      badgeTooltip: "Not a usage limit. Looptender will not fail over on this.", capability: "Headless",
      reachable: false, skipReason: "skipped_restricted"
    }
  ];
  const stdPlan = {
    schemaVersion: 1,
    scope: "standard",
    revision: "rev_1",
    triggers: "usage_limits_only",
    ladder: ladderRungs,
    newThreads: { enabled: true, max: 3, used: 1, nextAllowedAt: "2030-03-04T12:30:00Z" },
    armed: { state: "partial", label: "Partly armed · 1 needs test", readyCount: 2, totalCount: 5, backupCount: 1, needsAction: 2, reason: "1 backup route ready, but 2 route(s) need attention." },
    usage: { loops: 3, custom: 1 }
  };
  const stdSim1 = {
    ...clone(stdPlan),
    simulation: {
      limitedRanks: [1],
      limitedIds: ["r_pri"],
      steps: [{ from: "r_pri", to: "r_codex", fromRank: 1, toRank: 2, action: "new_thread", reason: "eligible", label: "opens new thread (2 of 3)" }],
      outcome: "takes_over",
      winnerId: "r_codex",
      winnerRank: 2,
      returnsAt: "2030-03-04T15:40:00Z",
      verdict: "If #1 hits a usage limit: #2 (gpt-5.2-codex · Codex Plus) takes over in a new thread, then the loop returns to #1 at 15:40."
    }
  };
  const stdSim12 = {
    ...clone(stdPlan),
    simulation: {
      limitedRanks: [1, 2],
      limitedIds: ["r_pri", "r_codex"],
      steps: [
        { from: "r_pri", to: "r_same", fromRank: 1, toRank: 3, action: "skipped", reason: "skipped_same_login", label: "skipped · same login as #1" },
        { from: "r_same", to: "r_test", fromRank: 3, toRank: 4, action: "skipped", reason: "skipped_needs_test", label: "skipped · needs test" },
        { from: "r_test", to: "r_rest", fromRank: 4, toRank: 5, action: "skipped", reason: "skipped_restricted", label: "skipped · restricted" },
        { from: "r_rest", to: "end_of_ladder", fromRank: 5, toRank: 0, action: "pauses", reason: "end_of_ladder", label: "End of ladder · pause and notify" }
      ],
      outcome: "pauses",
      returnsAt: "2030-03-04T15:40:00Z",
      verdict: "If #1 hits a usage limit: no backup route can take over. The loop pauses and notifies.",
      fixHint: "Test gemini-3.1-pro · Spare Agy"
    }
  };
  const stdSimRefusal = {
    ...clone(stdPlan),
    simulation: {
      limitedRanks: [1, 2, 5],
      limitedIds: ["r_pri", "r_codex", "r_rest"],
      steps: [
        { from: "r_pri", to: "r_rest", fromRank: 1, toRank: 5, action: "stops", reason: "stops_refusal", label: "stops · restricted (refusals never fail over)" }
      ],
      outcome: "stops_refusal",
      verdict: "Loop stops on #5 (gpt-5.2-codex · Restricted Box): restricted or refused turns never fail over to another route."
    }
  };
  const loopStdPlan = {
    schemaVersion: 1,
    scope: "loop",
    loopKey: kStd,
    loopName: "ladder-std-loop",
    usesStandard: true,
    triggers: "usage_limits_only",
    ladder: ladderRungs.slice(0, 2),
    newThreads: { enabled: true, max: 3, used: 1, nextAllowedAt: "2030-03-04T12:30:00Z" },
    armed: { state: "armed", label: "Armed · 2 of 2 ready", readyCount: 2, totalCount: 2, backupCount: 1, needsAction: 0, reason: "1 backup route(s) ready to take over on a usage limit." }
  };
  const loopCustPlan = {
    ...clone(loopStdPlan),
    loopKey: kCust,
    loopName: "ladder-custom-loop",
    usesStandard: false
  };
  const docLadder = {
    ...baseDoc,
    readAt: "2030-03-04T12:00:00Z",
    allClear: true,
    needsYou: [],
    routeLadder: stdPlan,
    routes: [
      { key: "rleg1", provider: "claude-code", model: "claude-opus-4-6", title: "claude-opus-4-6", meta: ["BB thread"], readiness: "ready", phrase: "Ready", usage: { availability: "unavailable", readLine: "No reading" }, runningNow: [], recordedFor: [], standby: [], unknown: [], leftBy: [] }
    ],
    loops: [
      { ...clone(baseDoc.loops[0]), key: kStd, name: "ladder-std-loop", state: "supervising", phrase: "Supervising", can: ["pause"], chain: { availability: "known", standard: true, brief: "Ready", how: "Standard list.", entries: [] } },
      { ...clone(baseDoc.loops[0]), key: kCust, name: "ladder-custom-loop", state: "supervising", phrase: "Supervising", can: ["pause"], chain: { availability: "known", standard: false, brief: "Ready", how: "Custom list.", entries: [] } }
    ]
  };
  const planCalls = [];
  let failPlan = false;
  let holdPlan = null;
  let activeLadderDoc = clone(docLadder);
  let activeLoopStdPlan = clone(loopStdPlan);
  let activeLoopCustPlan = clone(loopCustPlan);
  const vc = new VirtualConsole();
  vc.on("jsdomError", (e) => errs.push(String(e.message || e)));
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1/s/ladder/#/routes", virtualConsole: vc });
  const w = dom.window;
  w.fetch = async (url, init) => {
    const full = String(url);
    const qPath = full.replace(/^.*\/s\/[^/]+\//, "");
    if (qPath.startsWith("api/routes/plan")) {
      planCalls.push(qPath);
      if (holdPlan) {
        await new Promise((resolve, reject) => {
          holdPlan = resolve;
          if (init && init.signal) {
            if (init.signal.aborted) reject(new Error("aborted"));
            else init.signal.addEventListener("abort", () => reject(new Error("aborted")), { once: true });
          }
        });
      }
      if (failPlan) return { ok: false, status: 503, text: async () => "unavailable" };
      const u = new URL(full, "http://127.0.0.1");
      const scope = u.searchParams.get("scope") || "standard";
      const limited = u.searchParams.get("limited") || "";
      let res = activeLadderDoc.routeLadder;
      if (scope === "loop") {
        const lk = u.searchParams.get("loop");
        const baseLP = lk === kCust ? activeLoopCustPlan : activeLoopStdPlan;
        res = limited === "1" ? { ...clone(baseLP), simulation: { limitedRanks: [1], limitedIds: ["r_pri"], steps: [{ from: "r_pri", to: "r_codex", fromRank: 1, toRank: 2, action: "new_thread", reason: "eligible", label: "opens new thread (2 of 3)" }], outcome: "takes_over", winnerId: "r_codex", winnerRank: 2, verdict: "If #1 hits a usage limit: #2 (gpt-5.2-codex · Codex Plus) takes over in a new thread, then the loop returns to #1 when #1 resets." } } : baseLP;
      } else {
        if (limited === "1") res = { ...clone(stdSim1), ladder: clone(activeLadderDoc.routeLadder.ladder) };
        else if (limited === "1,2") res = stdSim12;
        else if (limited === "1,2,5") res = stdSimRefusal;
      }
      return { ok: true, status: 200, text: async () => JSON.stringify(res), json: async () => res };
    }
    const path = qPath.split("?")[0];
    const payload = path === "api/v1/dock" ? clone(activeLadderDoc) : path === "api/v1/server" ? { ...clone(fixture.server), servedBy: "panel", version: "v0.4.0", changes: "off" } : path === "api/v1/usage" ? clone(fixture.usage) : {};
    return { ok: true, status: 200, text: async () => JSON.stringify(payload), json: async () => payload };
  };
  w.TextEncoder = TextEncoder;
  w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  w.scrollTo = () => {}; w.Element.prototype.scrollIntoView = () => {};
  w.eval(js);
  await new Promise((r) => setTimeout(r, 80));

  const paneEl = w.document.getElementById("pane");
  const visibleMainText = [...paneEl.children].filter((c) => !c.matches("details.how-advanced")).map((c) => c.textContent).join("\n");
  if (!visibleMainText.includes("Standard routes") || !visibleMainText.includes("Start at the top. Step down on a usage limit. Climb back when it resets.") || !visibleMainText.includes("Triggers: usage limits only")) {
    errs.push("Routes tab missing Route Ladder header/subtitle/triggers copy");
  }
  if (!visibleMainText.includes("2 loops on #1") || !visibleMainText.includes("1 loop on #2")) {
    errs.push("Now strip missing active loop counts: " + visibleMainText);
  }
  if (!paneEl.querySelector(".ladder-end")?.textContent.includes("Pause and notify")) {
    errs.push("End of ladder footer missing");
  }
  const rungsRendered = paneEl.querySelectorAll(".ladder-rung");
  if (rungsRendered.length !== 5) errs.push(`expected 5 ladder rungs, got ${rungsRendered.length}`);
  if (rungsRendered[0].querySelectorAll(".ladder-status-col .ui-badge").length !== 1 || rungsRendered[0].querySelectorAll(".ladder-cap-chip").length !== 1) {
    errs.push("rung #1 must carry 1 worst-state badge and 1 capability chip");
  }
  for (const jargon of ["fallbacks.yaml", "check --exact", "handoff on", "bb.new_thread"]) {
    if (visibleMainText.includes(jargon)) errs.push(`Routes main surface leaked CLI jargon ${jargon}`);
  }
  const advStd = paneEl.querySelector("details.ladder-advanced");
  if (!advStd || advStd.open) errs.push("Advanced disclosure must start collapsed on #/routes");

  // Info (i) popover opens and closes on Esc.
  paneEl.querySelector('[data-focus="ladder-info-standard"]')?.click();
  await new Promise((r) => setTimeout(r, 20));
  if (!paneEl.querySelector(".ladder-info-pop")?.textContent.includes("Starts on #1.")) errs.push("info disclosure did not open");
  w.document.dispatchEvent(new w.KeyboardEvent("keydown", { key: "Escape" }));
  await new Promise((r) => setTimeout(r, 20));
  if (paneEl.querySelector(".ladder-info-pop")) errs.push("Escape did not close info disclosure");

  // Click rung card detail disclosure.
  paneEl.querySelector('[data-focus="rung-card-standard-r_codex"]')?.click();
  await new Promise((r) => setTimeout(r, 20));
  if (!paneEl.querySelector(".ladder-detail-pop")?.textContent.includes("Codex Plus")) errs.push("rung detail popover did not open");
  paneEl.querySelector('[data-focus="rung-close-standard-r_codex"]')?.click();
  await new Promise((r) => setTimeout(r, 20));
  if (paneEl.querySelector(".ladder-detail-pop")) errs.push("detail Close button did not close popover");

  // Clicking Armed pill activates '#1 limited' simulation via /api/routes/plan.
  paneEl.querySelector('[data-focus="ladder-armed-pill"]')?.click();
  await new Promise((r) => setTimeout(r, 40));
  if (!planCalls.some((u) => u.includes("scope=standard") && u.includes("limited=1"))) errs.push("clicking Armed pill did not query /api/routes/plan?scope=standard&limited=1");
  if (!paneEl.querySelector(".ladder-rung.is-sim-winner")?.textContent.includes("Takes over")) errs.push("sim #1 limited did not highlight winning rung");
  if (!paneEl.querySelector(".ladder-return-rail.is-active")?.textContent.includes("back to #1 at")) errs.push("sim #1 limited did not update return rail with reset time");
  if (!paneEl.querySelector(".ladder-sim-verdict.is-ok")?.textContent.includes("#2 (gpt-5.2-codex · Codex Plus) takes over")) errs.push("sim #1 limited verdict missing");

  // '#1 + #2 limited' triggers pause + fixHint and skip labels.
  paneEl.querySelector('[data-focus="sim-standard-1,2"]')?.click();
  await new Promise((r) => setTimeout(r, 40));
  if (!paneEl.textContent.includes("skipped · needs test") || !paneEl.textContent.includes("Fix: Test gemini-3.1-pro")) errs.push("sim #1+#2 limited missing skip reason or fixHint");

  // Custom toggle for refusal stop (keeps #1,#2 from prior selection and adds #5 -> limited=1,2,5), plus data-focus + live verdict attributes.
  paneEl.querySelector('[data-focus="sim-standard-custom"]')?.click();
  await new Promise((r) => setTimeout(r, 25));
  const customRank5Btn = paneEl.querySelector('[data-focus="sim-standard-rank-5"]');
  if (!customRank5Btn) errs.push("custom #5 toggle missing data-focus attribute");
  customRank5Btn?.focus();
  customRank5Btn?.click();
  await new Promise((r) => setTimeout(r, 40));
  const refusalVerdict = paneEl.querySelector(".ladder-sim-verdict.is-stop");
  if (!refusalVerdict || !paneEl.querySelector(".ladder-rung.is-sim-stops")) errs.push("refusal simulation failed to show stops_refusal outcome");
  if (refusalVerdict && (refusalVerdict.getAttribute("role") !== "status" || refusalVerdict.getAttribute("aria-live") !== "polite")) {
    errs.push("simulation verdict box missing role=status aria-live=polite");
  }
  if (w.document.activeElement?.getAttribute("data-focus") !== "sim-standard-rank-5") {
    errs.push("custom rank toggle did not restore focus after simulation render");
  }

  // Simulator failure shows Preview unavailable with polite live region rather than guessing.
  failPlan = true;
  paneEl.querySelector('[data-focus="sim-standard-1"]')?.click();
  await new Promise((r) => setTimeout(r, 40));
  const unavailVerdict = paneEl.querySelector(".ladder-sim-verdict.is-unavailable");
  if (!unavailVerdict?.textContent.includes("Preview unavailable")) errs.push("failed /api/routes/plan did not render Preview unavailable");
  if (unavailVerdict && (unavailVerdict.getAttribute("role") !== "status" || unavailVerdict.getAttribute("aria-live") !== "polite")) {
    errs.push("unavailable verdict box missing role=status aria-live=polite");
  }
  failPlan = false;

  // Per-loop Uses Standard / Custom order ladder + collapsed Terminal commands.
  w.location.hash = "#/loop/" + kStd;
  w.dispatchEvent(new w.HashChangeEvent("hashchange"));
  await new Promise((r) => setTimeout(r, 60));
  const loopStdText = [...paneEl.children].filter((c) => !c.querySelector || !c.matches("details.how-advanced")).map((c) => c.textContent).join("\n");
  if (!loopStdText.includes("Uses Standard") || !loopStdText.includes("Armed · 2 of 2 ready") || !loopStdText.includes("New threads ●●○ 2 of 3 left")) {
    errs.push("loop page missing Uses Standard / Armed / New threads budget");
  }
  const loopAdv = paneEl.querySelector("details.how-advanced");
  if (!loopAdv || loopAdv.open) errs.push("loop page Terminal commands (advanced) must start collapsed");
  w.location.hash = "#/loop/" + kCust;
  w.dispatchEvent(new w.HashChangeEvent("hashchange"));
  await new Promise((r) => setTimeout(r, 60));
  if (!paneEl.textContent.includes("Custom order")) errs.push("custom loop page missing Custom order pill");

  // Periodic refresh while viewing #/loop/<key> must keep retained ladder mounted (never flash 'Loading route ladder…').
  holdPlan = true;
  activeLadderDoc = { ...activeLadderDoc, readAt: "2030-03-04T12:00:15Z" };
  w.document.getElementById("refresh")?.click();
  await new Promise((r) => setTimeout(r, 25));
  if (paneEl.querySelectorAll(".ladder-rung").length < 2 || paneEl.textContent.includes("Loading route ladder")) {
    errs.push("loop background refresh tore down retained ladder into loading placeholder");
  }
  if (typeof holdPlan === "function") holdPlan();
  holdPlan = null;
  await new Promise((r) => setTimeout(r, 40));

  // Cross-view simulation settle must not clobber another active view when user navigates away mid-request.
  w.location.hash = "#/routes";
  w.dispatchEvent(new w.HashChangeEvent("hashchange"));
  await new Promise((r) => setTimeout(r, 50));
  let resolveStaleSim = null;
  holdPlan = true;
  const origFetch = w.fetch;
  w.fetch = async (url, init) => {
    const full = String(url);
    if (holdPlan && full.includes("scope=standard") && full.includes("limited=1")) {
      return new Promise((resolve) => {
        resolveStaleSim = () => resolve({ ok: true, status: 200, text: async () => JSON.stringify(stdSim1), json: async () => stdSim1 });
      });
    }
    return origFetch(url, init);
  };
  paneEl.querySelector('[data-focus="sim-standard-1"]')?.click();
  w.location.hash = "#/home";
  w.dispatchEvent(new w.HashChangeEvent("hashchange"));
  await new Promise((r) => setTimeout(r, 30));
  holdPlan = false;
  if (resolveStaleSim) resolveStaleSim();
  await new Promise((r) => setTimeout(r, 40));
  w.fetch = origFetch;
  if (paneEl.querySelector(".ladder-rung") || w.document.getElementById("pane-title")?.textContent !== "Overview") {
    errs.push("stale simulation settlement clobbered navigated Overview view");
  }

  // Background refresh while selecting text preserves DOM selection without forcing render; ladder shrink clamps limitedRanks cleanly.
  w.location.hash = "#/routes";
  w.dispatchEvent(new w.HashChangeEvent("hashchange"));
  await new Promise((r) => setTimeout(r, 50));
  paneEl.querySelector('[data-focus="sim-standard-1,2"]')?.click();
  await new Promise((r) => setTimeout(r, 40));
  const origGetSelection = w.getSelection;
  const keptNodeBeforeRefresh = paneEl.querySelector(".ladder-rung");
  w.getSelection = () => ({ isCollapsed: false, anchorNode: paneEl.firstChild });
  activeLadderDoc = { ...activeLadderDoc, readAt: "2030-03-04T12:00:30Z" };
  w.document.getElementById("refresh")?.click();
  await new Promise((r) => setTimeout(r, 50));
  if (!paneEl.contains(keptNodeBeforeRefresh)) {
    errs.push("background refresh forced render while selecting text");
  }
  w.getSelection = origGetSelection;

  // Shrinking ladder from 5 rungs to 1 clamps limited=[1,2] down to limited=[1]; shrinking to 0 resets mode cleanly to Now.
  const preShrinkCount = planCalls.length;
  activeLadderDoc = {
    ...activeLadderDoc,
    readAt: "2030-03-04T12:00:45Z",
    routeLadder: { ...clone(stdPlan), ladder: ladderRungs.slice(0, 1) }
  };
  w.document.getElementById("refresh")?.click();
  await new Promise((r) => setTimeout(r, 50));
  const shrinkCalls = planCalls.slice(preShrinkCount);
  if (!shrinkCalls.some((u) => u.includes("limited=1") && !u.includes("limited=1,2"))) {
    errs.push("shrunk ladder failed to clamp limitedRanks from 1,2 to 1: " + shrinkCalls.join(","));
  }
  if (paneEl.querySelector('[data-focus="sim-standard-1"]')?.getAttribute("aria-pressed") !== "true") {
    errs.push("shrunk 1-rung ladder did not normalize preset mode from 1,2 to 1");
  }
  const preEmptyCount = planCalls.length;
  activeLadderDoc = {
    ...activeLadderDoc,
    readAt: "2030-03-04T12:01:00Z",
    routeLadder: { ...clone(stdPlan), ladder: [] }
  };
  w.document.getElementById("refresh")?.click();
  await new Promise((r) => setTimeout(r, 50));
  if (planCalls.slice(preEmptyCount).length !== 0) {
    errs.push("empty shrunk ladder still queried out-of-range simulation ranks");
  }
  if (paneEl.querySelector('[data-focus="sim-standard-now"]')?.getAttribute("aria-pressed") !== "true") {
    errs.push("empty shrunk ladder did not reset what-if mode to Now");
  }

  if (w.__renderError) errs.push(String(w.__renderError));
  dom.window.close();
  for (const e of errs) failures.push("route-ladder: " + e);
}

// Route Ladder Edit Mode, Pointer-Events DnD, Keyboard/Menu Reorder, Tray, Live Draft Sim, Review Dialog, 409 Conflict & 30s Undo.
{
  const errs = [];
  const kStd = "l0000000000000001";
  const kCust = "l0000000000000002";
  const baseRungs = [
    {
      id: "r_pri", rank: 1, primary: true, provider: "claude-code", accountHandle: "acct_1", accountLabel: "Personal Claude",
      group: "claude-main", host: "Claude thread", model: "claude-opus-4-6", effort: "high", takeover: "same_thread",
      probe: { status: "ok", at: "2030-03-04T11:55:00Z" }, limit: { active: false }, health: "ok",
      runningLoops: 2, badge: "running", badgeTone: "brand", badgeLabel: "Running · 2", capability: "Same thread", reachable: true
    },
    {
      id: "r_codex", rank: 2, primary: false, provider: "codex", accountHandle: "acct_2", accountLabel: "Codex Plus",
      group: "codex-main", host: "Codex thread", model: "gpt-5.2-codex", effort: "high", takeover: "new_thread",
      probe: { status: "ok", at: "2030-03-04T11:50:00Z" }, limit: { active: false }, health: "ok",
      runningLoops: 1, badge: "ready", badgeTone: "neutral", badgeLabel: "Ready", capability: "New thread · 2 left", reachable: true
    },
    {
      id: "r_test", rank: 3, primary: false, provider: "antigravity", accountHandle: "acct_3", accountLabel: "Spare Agy",
      group: "agy-spare", host: "Headless CLI", model: "gemini-3.1-pro", effort: "medium", takeover: "headless",
      probe: { status: "none" }, limit: { active: false }, health: "ok",
      runningLoops: 0, badge: "needs_test", badgeTone: "amber", badgeLabel: "Needs test", capability: "Headless", reachable: false
    }
  ];
  const loopPrimaryRung = {
    id: "primary", rank: 1, primary: true, provider: "claude-code", accountHandle: "acct_1", accountLabel: "Personal Claude",
    group: "claude-main", host: "Claude thread", model: "claude-opus-4-6", effort: "high", takeover: "same_thread",
    probe: { status: "ok", at: "2030-03-04T11:55:00Z" }, limit: { active: false }, health: "ok",
    runningLoops: 1, badge: "running", badgeTone: "brand", badgeLabel: "Running · 1", capability: "Same thread", reachable: true
  };
  let savedStdOrder = ["r_pri", "r_codex", "r_test"];
  let savedStdDisabled = [];
  let stdRevision = "r-init-111111";
  let stdUsesOwn = false;
  let forceConflictOnConfirm = false;
  let forceConflictOnPrepare = false;

  const writeCalls = [];
  const draftPlanCalls = [];
  const baseDocEdit = clone(fixture.dock);
  function currentStdPlan() {
    const byId = Object.fromEntries(baseRungs.map((r) => [r.id, r]));
    return {
      schemaVersion: 1,
      scope: "standard",
      revision: stdRevision,
      triggers: "usage_limits_only",
      ladder: savedStdOrder.map((id, idx) => ({
        ...clone(byId[id]),
        rank: idx + 1,
        primary: idx === 0,
        disabled: savedStdDisabled.includes(id)
      })),
      newThreads: { enabled: true, max: 3, used: 1 },
      armed: { state: "partial", label: "Partly armed · 1 needs test", readyCount: 2, totalCount: 3, backupCount: 1, needsAction: 1 },
      usage: { loops: 3, custom: 1 }
    };
  }
  function currentDockSnapshot(readAtStr) {
    return {
      ...clone(baseDocEdit),
      readAt: readAtStr || "2030-03-04T12:00:00Z",
      allClear: true,
      needsYou: [],
      routeLadder: currentStdPlan(),
      routes: [],
      loops: [
        { ...clone(baseDocEdit.loops[0]), key: kStd, name: "std-edit-loop", state: "supervising", phrase: "Supervising", can: ["pause"], chain: { availability: "known", standard: !stdUsesOwn, brief: "Ready", how: "Standard", entries: [] } },
        { ...clone(baseDocEdit.loops[0]), key: kCust, name: "cust-edit-loop", state: "supervising", phrase: "Supervising", can: ["pause"], chain: { availability: "known", standard: false, brief: "Ready", how: "Custom", entries: [] } }
      ]
    };
  }
  let liveDocEdit = currentDockSnapshot("2030-03-04T12:00:00Z");

  const vc = new VirtualConsole();
  vc.on("jsdomError", (e) => errs.push(String(e.message || e)));
  const dom = new JSDOM(html, { runScripts: "outside-only", pretendToBeVisual: true, url: "http://127.0.0.1/s/edit/#/routes", virtualConsole: vc });
  const w = dom.window;
  w.fetch = async (url, init) => {
    const full = String(url);
    const qPath = full.replace(/^.*\/s\/[^/]+\//, "");
    const path = qPath.split("?")[0];
    const method = (init && init.method) || "GET";
    const bodyObj = init && init.body ? JSON.parse(String(init.body)) : {};

    if (path === "api/routes/plan") {
      if (method === "POST") {
        draftPlanCalls.push(bodyObj);
        const byId = Object.fromEntries(baseRungs.map((r) => [r.id, r]));
        const ord = Array.isArray(bodyObj.draft?.order) ? bodyObj.draft.order : savedStdOrder;
        const dis = Array.isArray(bodyObj.draft?.disabled) ? bodyObj.draft.disabled : [];
        const res = {
          ...currentStdPlan(),
          draft: true,
          ladder: ord.filter((id) => byId[id]).map((id, idx) => ({
            ...clone(byId[id]),
            rank: idx + 1,
            primary: idx === 0,
            disabled: dis.includes(id)
          })),
          simulation: Array.isArray(bodyObj.limited) && bodyObj.limited.length ? {
            limitedRanks: bodyObj.limited,
            limitedIds: [ord[0]],
            steps: [{ from: ord[0], to: ord[1] || "end_of_ladder", fromRank: 1, toRank: ord[1] ? 2 : 0, action: ord[1] ? "new_thread" : "pauses", reason: "eligible", label: "draft simulation" }],
            outcome: ord[1] ? "takes_over" : "pauses",
            winnerId: ord[1] || "",
            winnerRank: ord[1] ? 2 : 0,
            verdict: ord[1] ? `Draft preview: #2 (${ord[1]}) takes over.` : "Draft pauses."
          } : null
        };
        return { ok: true, status: 200, text: async () => JSON.stringify(res), json: async () => res };
      }
      const u = new URL(full, "http://127.0.0.1");
      const lp = u.searchParams.get("loop") || "";
      const custPlan = {
        schemaVersion: 1,
        scope: "loop",
        loopKey: lp,
        loopName: lp === kCust ? "cust-edit-loop" : "std-edit-loop",
        usesStandard: lp === kStd ? !stdUsesOwn : false,
        revision: "r-loop-1111",
        triggers: "usage_limits_only",
        ladder: [clone(loopPrimaryRung), ...baseRungs.slice(1).map((r, i) => ({ ...clone(r), rank: i + 2, primary: false }))],
        newThreads: { enabled: true, max: 3, used: 0 },
        armed: { state: "partial", label: "Partly armed · 1 needs test", readyCount: 2, totalCount: 3, backupCount: 1, needsAction: 1 }
      };
      return { ok: true, status: 200, text: async () => JSON.stringify(custPlan), json: async () => custPlan };
    }
    if (path === "api/v1/routes/prepare") {
      writeCalls.push({ path, body: bodyObj });
      if (forceConflictOnPrepare || (bodyObj.expectedRevision && bodyObj.expectedRevision !== stdRevision)) {
        const conflict = { schemaVersion: 1, outcome: "conflict", currentRevision: "r-ext-9999", text: "Routes changed elsewhere. Reload draft to continue." };
        return { ok: false, status: 409, json: async () => conflict, text: async () => JSON.stringify(conflict) };
      }
      if (bodyObj.op === "own") {
        const reply = { schemaVersion: 1, outcome: "preview", form: "f-own-1", lines: ["Copies standard routes to custom order."], changes: [] };
        return { ok: true, status: 200, json: async () => reply };
      }
      const reply = {
        schemaVersion: 1,
        outcome: "preview",
        form: "f-tok-" + writeCalls.length,
        revision: stdRevision,
        changes: [{
          schemaVersion: 1,
          kind: "route_change",
          outcome: "preview",
          op: "ladder",
          list: bodyObj.loop ? "own" : "standard",
          before: savedStdOrder.slice(),
          after: (bodyObj.order || []).slice(),
          routes: [],
          loops: [{ loop: "std-edit-loop", current: "primary", before: savedStdOrder, after: bodyObj.order || [], newlySkipped: [] }],
          warnings: []
        }]
      };
      return { ok: true, status: 200, json: async () => reply };
    }
    if (path === "api/v1/routes/confirm") {
      writeCalls.push({ path, body: bodyObj });
      if (forceConflictOnConfirm) {
        stdRevision = "r-ext-conf";
        const conflict = { schemaVersion: 1, outcome: "conflict", currentRevision: stdRevision, text: "Routes changed elsewhere — reload draft" };
        return { ok: false, status: 409, json: async () => conflict, text: async () => JSON.stringify(conflict) };
      }
      if (bodyObj.op === "own") {
        stdUsesOwn = true;
        liveDocEdit = currentDockSnapshot("2030-03-04T12:00:08Z");
        return { ok: true, status: 200, json: async () => ({ schemaVersion: 1, outcome: "changed", text: "Copied." }) };
      }
      const prevPrep = writeCalls.slice().reverse().find((c) => c.path === "api/v1/routes/prepare")?.body;
      if (prevPrep && Array.isArray(prevPrep.order)) {
        savedStdOrder = prevPrep.order.slice();
        savedStdDisabled = Array.isArray(prevPrep.disabled) ? prevPrep.disabled.slice() : [];
        stdRevision = "r-rev-" + writeCalls.length;
        liveDocEdit = currentDockSnapshot("2030-03-04T12:00:10Z");
      }
      return { ok: true, status: 200, json: async () => ({ schemaVersion: 1, outcome: "changed", revision: stdRevision, text: "Saved." }) };
    }
    const payload = path === "api/v1/dock" ? clone(liveDocEdit)
      : path === "api/v1/server" ? { ...clone(fixture.server), servedBy: "panel", version: "v0.4.0", changes: "on", routeChanges: "person", form: "f-session-1" }
      : path === "api/v1/usage" ? clone(fixture.usage) : {};
    return { ok: true, status: 200, text: async () => JSON.stringify(payload), json: async () => payload };
  };
  w.TextEncoder = TextEncoder;
  w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  w.scrollTo = () => {}; w.scrollBy = () => {}; w.Element.prototype.scrollIntoView = () => {};
  w.eval(js);
  await new Promise((r) => setTimeout(r, 80));

  const paneEl = w.document.getElementById("pane");
  // 1. View mode is strictly read-only: zero handles, zero tray, zero edit menus, zero draggable attributes.
  if (paneEl.querySelector("[data-handle], .ladder-tray, [data-menu-toggle], [draggable='true']")) {
    errs.push("View mode rendered edit handles/tray/menus unexpectedly");
  }
  const enterEditBtn = paneEl.querySelector('[data-focus="ladder-enter-edit"]');
  if (!enterEditBtn) errs.push("View mode missing Edit button when editable=true");
  enterEditBtn?.click();
  await new Promise((r) => setTimeout(r, 40));

  // 2. Edit mode renders handles, Available tray, and sticky change bar without HTML5 draggable.
  if (paneEl.querySelectorAll("[data-handle]").length !== 3 || !paneEl.querySelector(".ladder-tray") || !paneEl.querySelector(".ladder-change-bar")) {
    errs.push("Edit mode missing handles, Available tray, or change bar");
  }
  if (paneEl.querySelector("[draggable='true']")) errs.push("Edit mode must not use HTML5 draggable='true'");

  // 3. Pointer-Events DnD with 4px threshold, live drop marker (-> #1 · needs test first), Esc cancel, then commit reorder with ZERO writes.
  const colEl = paneEl.querySelector("[data-ladder]");
  const mockRects = () => {
    colEl.getBoundingClientRect = () => ({ top: 100, left: 0, right: 500, bottom: 320, width: 500, height: 220 });
    [...colEl.querySelectorAll(".ladder-rung-wrap[data-rung]")].forEach((node, idx) => {
      node.getBoundingClientRect = () => ({ top: 100 + idx * 70, bottom: 160 + idx * 70, left: 0, right: 500, width: 500, height: 60 });
    });
  };
  mockRects();

  // Drag untested r_test (#3, y=270) upward above #1 (y=110) and inspect marker -> '#1 · needs test first', then cancel with Escape.
  const handleTest = paneEl.querySelector('[data-focus="ladder-handle-standard-r_test"]');
  const pEvent = (type, y, pid = 7) => {
    const ev = new w.MouseEvent(type, { bubbles: true, cancelable: true, button: 0, clientX: 20, clientY: y });
    ev.pointerId = pid;
    return ev;
  };
  handleTest.dispatchEvent(pEvent("pointerdown", 270));
  w.document.dispatchEvent(pEvent("pointermove", 268)); // <4px -> must not lift yet
  if (paneEl.querySelector("[data-lifted]")) errs.push("pointer movement below 4px threshold lifted rung prematurely");
  w.document.dispatchEvent(pEvent("pointermove", 105)); // >=4px above #1
  const liftedEl = paneEl.querySelector('[data-rung="r_test"][data-lifted]');
  const markerEl = paneEl.querySelector("[data-drop-marker]");
  if (!liftedEl || !liftedEl.style.transform.includes("translate")) errs.push("pointer drag did not lift real node with transform translate");
  if (!markerEl || markerEl.hidden || !markerEl.textContent.includes("#1 \u00B7 needs test first")) {
    errs.push("dragging untested rung to #1 did not show '-> #1 · needs test first' marker: " + markerEl?.textContent);
  }
  w.document.dispatchEvent(new w.KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  await new Promise((r) => setTimeout(r, 20));
  if (paneEl.querySelector("[data-lifted]") || [...paneEl.querySelectorAll(".ladder-rung-wrap[data-rung]")].map((n) => n.dataset.rung).join(",") !== "r_pri,r_codex,r_test") {
    errs.push("Escape during pointer drag did not cancel cleanly");
  }

  // Now drag r_codex (#2) above r_pri (#1) and drop -> triggers draft sim POST api/routes/plan and ZERO prepare/confirm writes!
  mockRects();
  const handleCodex = paneEl.querySelector('[data-focus="ladder-handle-standard-r_codex"]');
  handleCodex.dispatchEvent(pEvent("pointerdown", 200, 9));
  w.document.dispatchEvent(pEvent("pointermove", 105, 9));
  w.document.dispatchEvent(pEvent("pointerup", 105, 9));
  await new Promise((r) => setTimeout(r, 40));
  const orderAfterDrag = [...paneEl.querySelectorAll(".ladder-rung-wrap[data-rung]")].map((n) => n.dataset.rung);
  if (orderAfterDrag.join(",") !== "r_codex,r_pri,r_test") {
    errs.push("pointer drop failed to reorder ladder: " + orderAfterDrag.join(","));
  }
  if (writeCalls.length !== 0) errs.push("pointer drag/drop triggered unexpected write calls");
  if (!draftPlanCalls.some((b) => Array.isArray(b.draft?.order) && b.draft.order[0] === "r_codex")) {
    errs.push("live draft simulation did not POST updated draft order to api/routes/plan");
  }

  // Also verify window blur cancels an active lifted pointer drag cleanly.
  mockRects();
  const blurHandle = paneEl.querySelector('[data-focus="ladder-handle-standard-r_codex"]');
  blurHandle.dispatchEvent(pEvent("pointerdown", 200, 11));
  w.document.dispatchEvent(pEvent("pointermove", 105, 11));
  if (!paneEl.querySelector("[data-lifted]")) errs.push("pointer move did not lift before blur check");
  w.dispatchEvent(new w.Event("blur"));
  await new Promise((r) => setTimeout(r, 20));
  if (paneEl.querySelector("[data-lifted]")) errs.push("window blur did not clean up lifted pointer drag");

  // 4. Keyboard grab/move/drop via Space -> ArrowDown -> Space + polite #ladder-live announcements + zero writes.
  const ladderLive = w.document.getElementById("ladder-live");
  if (!ladderLive || ladderLive.getAttribute("aria-live") !== "polite") errs.push("#ladder-live polite live region missing");
  paneEl.querySelector('[data-focus="ladder-handle-standard-r_codex"]')?.focus();
  paneEl.querySelector('[data-focus="ladder-handle-standard-r_codex"]')?.dispatchEvent(new w.KeyboardEvent("keydown", { key: " ", bubbles: true, cancelable: true }));
  await new Promise((r) => setTimeout(r, 20));
  if (!ladderLive.textContent.includes("Picked up")) errs.push("#ladder-live did not announce keyboard pickup: " + ladderLive.textContent);
  paneEl.querySelector('[data-focus="ladder-handle-standard-r_codex"]')?.dispatchEvent(new w.KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true, cancelable: true }));
  await new Promise((r) => setTimeout(r, 25));
  if (!ladderLive.textContent.includes("Position 2 of 3")) errs.push("#ladder-live did not announce move position: " + ladderLive.textContent);
  paneEl.querySelector('[data-focus="ladder-handle-standard-r_codex"]')?.dispatchEvent(new w.KeyboardEvent("keydown", { key: " ", bubbles: true, cancelable: true }));
  await new Promise((r) => setTimeout(r, 35));
  if ([...paneEl.querySelectorAll(".ladder-rung-wrap[data-rung]")].map((n) => n.dataset.rung).join(",") !== "r_pri,r_codex,r_test") {
    errs.push("keyboard Space/ArrowDown/Space did not move rung back cleanly");
  }
  if (writeCalls.length !== 0) errs.push("keyboard move triggered unexpected write calls");

  // 5. Menu '...' actions: Move to top + Remove into tray + search tray + '+' add back.
  paneEl.querySelector('[data-focus="rung-menu-standard-r_test"]')?.click();
  await new Promise((r) => setTimeout(r, 20));
  const remMenuItem = [...paneEl.querySelectorAll('.ladder-menu-pop [role="menuitem"]')].find((b) => b.textContent === "Remove");
  remMenuItem?.click();
  await new Promise((r) => setTimeout(r, 40));
  if (paneEl.querySelectorAll(".ladder-rung-wrap[data-rung]").length !== 2) errs.push("Remove via menu did not move rung to tray");
  const traySearch = paneEl.querySelector('[data-focus="ladder-tray-search"]');
  if (traySearch) {
    traySearch.value = "gemini";
    traySearch.dispatchEvent(new w.Event("input", { bubbles: true }));
  }
  const trayAddBtn = paneEl.querySelector('[data-tray-add="r_test"]');
  if (!trayAddBtn) errs.push("removed rung missing '+' button in Available tray");
  trayAddBtn?.click();
  await new Promise((r) => setTimeout(r, 40));
  if (paneEl.querySelectorAll(".ladder-rung-wrap[data-rung]").length !== 3) errs.push("tray '+' button did not re-insert rung");

  // Disable r_test via '...' menu and move r_codex to #1 so Review & apply has an active diff, while checking background poll preserves draft!
  paneEl.querySelector('[data-focus="rung-menu-standard-r_codex"]')?.click();
  await new Promise((r) => setTimeout(r, 20));
  [...paneEl.querySelectorAll('.ladder-menu-pop [role="menuitem"]')].find((b) => b.textContent === "Move to top")?.click();
  await new Promise((r) => setTimeout(r, 30));
  paneEl.querySelector('[data-focus="rung-menu-standard-r_test"]')?.click();
  await new Promise((r) => setTimeout(r, 20));
  [...paneEl.querySelectorAll('.ladder-menu-pop [role="menuitem"]')].find((b) => b.textContent === "Disable")?.click();
  await new Promise((r) => setTimeout(r, 40));

  // Background poll during active Edit draft must NOT clobber draft order!
  liveDocEdit = currentDockSnapshot("2030-03-04T12:00:05Z");
  w.document.getElementById("refresh")?.click();
  await new Promise((r) => setTimeout(r, 50));
  if ([...paneEl.querySelectorAll(".ladder-rung-wrap[data-rung]")].map((n) => n.dataset.rung).join(",") !== "r_codex,r_pri,r_test") {
    errs.push("background refresh clobbered active Edit draft order");
  }

  // 6. What-if simulation while in Edit mode calls POST api/routes/plan with draft AND limited.
  paneEl.querySelector('[data-focus="sim-standard-1"]')?.click();
  await new Promise((r) => setTimeout(r, 40));
  if (!draftPlanCalls.some((b) => Array.isArray(b.limited) && b.limited[0] === 1 && Array.isArray(b.draft?.order) && b.draft.order[0] === "r_codex")) {
    errs.push("What-if simulation in Edit mode did not send POST api/routes/plan with draft + limited");
  }
  if (!paneEl.textContent.includes("Draft preview:")) errs.push("Edit mode draft simulation verdict missing");

  // 7. Review & apply -> opens <dialog>, backdrop click closes and restores focus, Apply saves via prepare -> confirm, then 30s Undo restores previous saved order!
  paneEl.querySelector('[data-focus="ladder-review-apply"]')?.click();
  await new Promise((r) => setTimeout(r, 40));
  const revDlg = paneEl.querySelector("dialog.ladder-review-dialog");
  if (!revDlg || (!revDlg.open && !revDlg.hasAttribute("open")) || !revDlg.textContent.includes("Apply to 1 loop") || !revDlg.textContent.includes("Running loops switch")) {
    errs.push("Review dialog did not open with Before/After diff and 'Apply to 1 loop': " + revDlg?.textContent);
  }
  // Backdrop click closes dialog cleanly and returns focus to opener.
  revDlg?.dispatchEvent(new w.MouseEvent("click", { bubbles: true, cancelable: true }));
  await new Promise((r) => setTimeout(r, 25));
  if (paneEl.querySelector("dialog.ladder-review-dialog") || w.document.activeElement?.getAttribute("data-focus") !== "ladder-review-apply") {
    errs.push("backdrop click did not close Review dialog or restore focus");
  }
  // Re-open and confirm.
  paneEl.querySelector('[data-focus="ladder-review-apply"]')?.click();
  await new Promise((r) => setTimeout(r, 40));
  paneEl.querySelector('[data-focus="ladder-review-confirm"]')?.click();
  await new Promise((r) => setTimeout(r, 60));
  if (savedStdOrder.join(",") !== "r_codex,r_pri,r_test" || savedStdDisabled.join(",") !== "r_test") {
    errs.push("confirm did not persist reordered/disabled ladder");
  }
  const undoBar = paneEl.querySelector(".ladder-undo-bar");
  if (!undoBar || !undoBar.textContent.includes("Standard routes updated") || !paneEl.querySelector('[data-focus="ladder-undo-btn"]')) {
    errs.push("30s Applied · Undo bar missing after apply: " + undoBar?.textContent);
  }
  paneEl.querySelector('[data-focus="ladder-undo-btn"]')?.click();
  await new Promise((r) => setTimeout(r, 60));
  if (savedStdOrder.join(",") !== "r_pri,r_codex,r_test" || savedStdDisabled.length !== 0) {
    errs.push("Undo did not restore prior saved order and disabled flags");
  }

  // 8. 409 Conflict handling displays 'Routes changed elsewhere — reload draft'.
  paneEl.querySelector('[data-focus="ladder-enter-edit"]')?.click();
  await new Promise((r) => setTimeout(r, 30));
  paneEl.querySelector('[data-focus="rung-menu-standard-r_codex"]')?.click();
  await new Promise((r) => setTimeout(r, 20));
  [...paneEl.querySelectorAll('.ladder-menu-pop [role="menuitem"]')].find((b) => b.textContent === "Move to top")?.click();
  await new Promise((r) => setTimeout(r, 30));
  forceConflictOnPrepare = true;
  paneEl.querySelector('[data-focus="ladder-review-apply"]')?.click();
  await new Promise((r) => setTimeout(r, 40));
  forceConflictOnPrepare = false;
  if (!paneEl.querySelector(".ladder-conflict-bar")?.textContent.includes("Routes changed elsewhere")) {
    errs.push("409 conflict on prepare did not display conflict banner");
  }
  paneEl.querySelector('[data-focus="ladder-discard"]')?.click();
  await new Promise((r) => setTimeout(r, 30));

  // 9. Standard undoStatus must not leak onto loop pages; Per-loop 'Customize for this loop' backdrop cancel restores focus + Confirm + pinned primary.
  w.location.hash = "#/loop/" + kStd;
  w.dispatchEvent(new w.HashChangeEvent("hashchange"));
  await new Promise((r) => setTimeout(r, 60));
  if (paneEl.querySelector(".ladder-undo-bar")) {
    errs.push("standard undo status leaked onto loop page");
  }
  paneEl.querySelector('[data-focus="ladder-customize-loop-' + kStd + '"]')?.click();
  await new Promise((r) => setTimeout(r, 40));
  const ownDlg = paneEl.querySelector("dialog.ladder-review-dialog");
  if (!ownDlg?.textContent.includes("Copy Standard routes")) {
    errs.push("Customize for this loop did not open confirmation dialog");
  }
  ownDlg?.dispatchEvent(new w.MouseEvent("click", { bubbles: true, cancelable: true }));
  await new Promise((r) => setTimeout(r, 25));
  if (paneEl.querySelector("dialog.ladder-review-dialog") || w.document.activeElement?.getAttribute("data-focus") !== ("ladder-customize-loop-" + kStd)) {
    errs.push("ownReview backdrop click did not restore focus to Customize button");
  }
  paneEl.querySelector('[data-focus="ladder-customize-loop-' + kStd + '"]')?.click();
  await new Promise((r) => setTimeout(r, 40));
  paneEl.querySelector('[data-focus="ladder-own-apply"]')?.click();
  await new Promise((r) => setTimeout(r, 60));
  paneEl.querySelector('[data-focus="ladder-enter-edit-loop-' + kStd + '"]')?.click();
  await new Promise((r) => setTimeout(r, 40));
  if (paneEl.querySelector('[data-rung="primary"] [data-handle]')) {
    errs.push("pinned loop primary unexpectedly rendered a drag handle in custom edit mode");
  }

  if (w.__renderError) errs.push(String(w.__renderError));
  dom.window.close();
  for (const e of errs) failures.push("route-ladder-editor: " + e);
}

// Empty Standard routes quick-start builder checks (#/routes with zero routes).
for (const tc of [
  { name: "editable-with-accounts", changes: "on", routeChanges: "person", withAccounts: true },
  { name: "editable-accounts-reference", changes: "on", routeChanges: "person", withAccounts: true, useRef: true },
  { name: "editable-unreadable-focus-fallback", changes: "on", routeChanges: "person", withAccounts: true, useRef: true, unreadable: true },
  { name: "editable-read-failure-focus-fallback", changes: "on", routeChanges: "person", withAccounts: true, useRef: true, failRead: true },
  { name: "editable-no-accounts", changes: "on", routeChanges: "person", withAccounts: false },
  { name: "readonly", changes: "off", routeChanges: "person", withAccounts: true },
  { name: "bb-caller", changes: "on", routeChanges: "bb_caller", withAccounts: true },
]) {
  const dom = new JSDOM(html, { url: "http://127.0.0.1/#/routes", runScripts: "outside-only" });
  const w = dom.window;
  const errs = [];
  const doc = clone(fixture.dock);
  doc.routes = [];
  doc.routesSummary = { availability: "known", trouble: false, picker: "No routes" };
  doc.routeLadder = {
    schemaVersion: 1, scope: "standard", editable: tc.changes === "on" && tc.routeChanges === "person",
    revision: "r-empty-1", ladder: [], available: [], groups: [],
    armed: { state: "not_armed", label: "Not armed", readyCount: 0, totalCount: 0, backupCount: 0, needsAction: 0 },
    usage: { loops: 0, custom: 0 }
  };
  const cards = tc.withAccounts ? [
    { id: "acct_1", label: "Example Primary", provider: "codex", selection: "inherited" },
    { id: "acct_2", label: "Example Backup", provider: "claude-code", selection: "inherited" },
    { id: "acct_3", label: "Example Antigravity", provider: "antigravity", selection: "inherited" }
  ] : [];
  const refToken = "ref-empty-routes-1";
  if (tc.useRef) {
    doc.accountsReference = refToken;
    doc.selectedAccounts = cards.length;
    doc.accounts = { state: "available", complete: true, cards: [] };
  } else {
    delete doc.accountsReference;
    doc.accounts = { state: "available", complete: true, cards };
  }
  const routeAccts = cards.filter((c) => c.provider === "codex" || c.provider === "claude-code")
    .map((c) => ({ id: c.id, label: c.label, provider: c.provider, selection: c.selection }));
  let readCalls = 0;
  let releaseRead = null;
  w.fetch = async (url, opts) => {
    const path = String(url).split("?")[0];
    if (path === "api/v1/saved-accounts") {
      const savedPayload = { schemaVersion: 1, reference: refToken, accounts: { state: "available", complete: true, cards } };
      return { ok: true, status: 200, text: async () => JSON.stringify(savedPayload), json: async () => savedPayload };
    }
    if (path === "api/v1/routes/read") {
      readCalls++;
      if (tc.failRead) {
        return { ok: false, status: 500, json: async () => ({ error: "boom" }) };
      }
      if (tc.name === "editable-accounts-reference" && !releaseRead) {
        await new Promise((resolve) => { releaseRead = resolve; });
      }
      return {
        ok: true, status: 200,
        json: async () => ({
          schemaVersion: 1,
          editor: {
            accountLabels: Object.fromEntries(routeAccts.map((a) => [a.id, a.label])),
            standard: tc.unreadable ? { state: "unreadable", can: [], routes: [] } : { state: "available", can: ["add"], routes: [] },
            accounts: routeAccts,
            loops: []
          }
        })
      };
    }
    const payload = path === "api/v1/dock" ? clone(doc)
      : path === "api/v1/server" ? { ...clone(fixture.server), servedBy: "panel", version: "v0.4.0", changes: tc.changes, routeChanges: tc.routeChanges, form: "f-session-1" }
      : path === "api/v1/usage" ? clone(fixture.usage) : {};
    return { ok: true, status: 200, text: async () => JSON.stringify(payload), json: async () => payload };
  };
  w.TextEncoder = TextEncoder; w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  w.scrollTo = () => {}; w.scrollBy = () => {}; w.Element.prototype.scrollIntoView = () => {};
  w.eval(js);
  await new Promise((r) => setTimeout(r, 70));

  const paneEl = w.document.getElementById("pane");
  const addBtn = paneEl.querySelector('[data-focus="ladder-empty-add-route"]');
  const pick1 = paneEl.querySelector('[data-focus="ladder-start-account-acct_1"]');
  const pick2 = paneEl.querySelector('[data-focus="ladder-start-account-acct_2"]');
  const pickAgy = paneEl.querySelector('[data-focus="ladder-start-account-acct_3"]');
  const openAccts = [...paneEl.querySelectorAll('.empty a')].find((a) => a.textContent === "Open Accounts");

  if (tc.name === "editable-with-accounts" || tc.name === "editable-accounts-reference") {
    if (!addBtn || addBtn.textContent !== "+ Add first route") errs.push("missing + Add first route primary CTA");
    if (pick1?.textContent !== "Start with Example Primary" || pick2?.textContent !== "Start with Example Backup") {
      errs.push("missing quick-pick account buttons");
    }
    if (pickAgy) errs.push("unsupported antigravity account leaked into standard route quick-picks");
    pick2?.click();
    if (tc.name === "editable-accounts-reference") {
      await new Promise((r) => setTimeout(r, 10));
      const busyAdd = paneEl.querySelector('[data-focus="ladder-empty-add-route"]');
      const busyPick = paneEl.querySelector('[data-focus="ladder-start-account-acct_1"]');
      if (!busyAdd?.disabled || !busyPick?.disabled) errs.push("quick-start buttons were not disabled while routes/read was busy");
      busyPick?.click();
      busyAdd?.click();
      if (readCalls !== 1) errs.push(`double-click fired ${readCalls} routes/read requests, want 1`);
      if (releaseRead) releaseRead();
    }
    await new Promise((r) => setTimeout(r, 70));
    const sel = paneEl.querySelector("#route-field-account");
    if (!paneEl.querySelector(".ladder-advanced")?.open || !sel || sel.value !== "acct_2") {
      errs.push(`quick-pick click did not open add-route form pre-selecting acct_2 (value=${sel?.value})`);
    }
    if (w.document.activeElement?.id !== "route-field-model") {
      errs.push("quick-pick click did not advance focus to model input");
    }
  } else if (tc.name === "editable-unreadable-focus-fallback") {
    pick2?.click();
    await new Promise((r) => setTimeout(r, 70));
    if (w.document.activeElement?.dataset?.focus !== "route-edit-refresh") {
      errs.push(`unreadable standard state did not fall back focus to route-edit-refresh (got ${w.document.activeElement?.dataset?.focus || w.document.activeElement?.id})`);
    }
  } else if (tc.name === "editable-read-failure-focus-fallback") {
    pick2?.click();
    await new Promise((r) => setTimeout(r, 70));
    if (w.document.activeElement?.dataset?.focus !== "route-feedback") {
      errs.push(`failed routes/read did not fall back focus to route-feedback (got ${w.document.activeElement?.dataset?.focus || w.document.activeElement?.id})`);
    }
  } else if (tc.name === "editable-no-accounts") {
    if (!addBtn || !openAccts || pick1) errs.push("editable empty state without accounts mismatch");
  } else {
    if (addBtn || pick1 || !openAccts) errs.push(`${tc.name} rendered edit actions or hid Open Accounts`);
    const note = paneEl.querySelector(".ladder-empty-note")?.textContent || "";
    if (tc.name === "bb-caller" && !note.includes("opened from BB")) errs.push("bb-caller missing read-only note: " + note);
    if (tc.name === "readonly" && !note.includes("--allow-changes")) errs.push("readonly missing --allow-changes note: " + note);
  }
  if (w.__renderError) errs.push(String(w.__renderError));
  dom.window.close();
  for (const e of errs) failures.push(`empty-routes-${tc.name}: ${e}`);
}

// Switch-at slider ladder UI: per-rung usage bar, aligned 50-100% slider, last-rung
// "Pauses loops at" copy, custom <50% YAML chip, smart auto-defaults with touched
// guard, 150ms debounce + abort/seq drop + mid-drag DOM preservation, threshold-only
// Review & apply + 30s Undo, ScopeLoop primary immutability, and zero jargon/Overview bleed.
{
  const dom = new JSDOM(html, { url: "http://127.0.0.1/#/routes", runScripts: "outside-only" });
  const w = dom.window;
  const errs = [];
  const baseRungs = [
    { id: "r_pri", rank: 1, primary: true, provider: "claude-code", model: "claude-sonnet", accountLabel: "Example Alpha", host: "Headless", takeover: "headless", probe: { status: "ok" }, limit: { active: false }, health: "ok", runningLoops: 1, switchAt: 0.85, usedPercent: 62, badge: "running", badgeTone: "brand", badgeLabel: "Running · 1 loop", capability: "Headless", reachable: true },
    { id: "r_low", rank: 2, primary: false, provider: "codex", model: "gpt-5.2-codex", accountLabel: "Tycho", host: "Headless", takeover: "headless", probe: { status: "ok" }, limit: { active: false }, health: "ok", runningLoops: 0, switchAt: 0.30, usedPercent: 18, badge: "ready", badgeTone: "neutral", badgeLabel: "Ready", capability: "Headless", reachable: true },
    { id: "r_agy", rank: 3, primary: false, provider: "antigravity", model: "gemini-pro", accountLabel: "Eros", host: "Headless", takeover: "headless", probe: { status: "ok" }, limit: { active: false }, health: "ok", runningLoops: 0, switchAt: 0.40, usedPercent: 35, badge: "ready", badgeTone: "neutral", badgeLabel: "Ready", capability: "Headless", reachable: true },
    { id: "r_last", rank: 4, primary: false, provider: "claude-code", model: "claude-opus", accountLabel: "Example Beta", host: "Headless", takeover: "headless", probe: { status: "ok" }, limit: { active: false }, health: "ok", runningLoops: 0, switchAt: 0, badge: "ready", badgeTone: "neutral", badgeLabel: "Ready", capability: "Headless", reachable: true }
  ];
  let savedOrder = baseRungs.map((r) => r.id);
  let savedDisabled = [];
  let savedSwitchAt = { r_pri: 0.85, r_low: 0.30, r_agy: 0.40, r_last: 0 };
  let rev = "r-sw-1";
  const planCalls = [];
  const prepCalls = [];
  let holdNextPlan = null;

  const kLoop = fixture.dock.loops[0].key;
  function buildStdPlan() {
    const disSet = new Set(savedDisabled);
    const byId = Object.fromEntries(baseRungs.map((r) => [r.id, r]));
    return {
      schemaVersion: 1,
      scope: "standard",
      revision: rev,
      triggers: "usage_limits_only",
      ladder: savedOrder.map((id, i) => ({
        ...clone(byId[id]),
        rank: i + 1,
        primary: i === 0,
        disabled: disSet.has(id),
        switchAt: savedSwitchAt[id] || 0
      })),
      newThreads: { enabled: true, max: 3, used: 0 },
      armed: { state: "armed", label: "Armed · 4 of 4 ready", readyCount: 4, totalCount: 4, backupCount: 3, needsAction: 0 },
      usage: { loops: 2, custom: 0 }
    };
  }
  function buildDock(readAt) {
    const doc = clone(fixture.dock);
    doc.readAt = readAt;
    doc.routeLadder = buildStdPlan();
    return doc;
  }
  let liveDock = buildDock("2030-03-04T12:00:00Z");

  w.fetch = async (url, opts) => {
    const path = String(url).split("?")[0];
    const method = (opts && opts.method) || "GET";
    const bodyObj = opts && opts.body ? JSON.parse(opts.body) : null;
    if (path === "api/routes/plan" && method === "POST") {
      const rec = { body: bodyObj, signal: opts && opts.signal };
      planCalls.push(rec);
      if (holdNextPlan) {
        const waiter = holdNextPlan;
        holdNextPlan = null;
        await waiter;
      }
      const swMap = (bodyObj && bodyObj.draft && bodyObj.draft.switchAt) || {};
      const ord = (bodyObj && bodyObj.draft && bodyObj.draft.order) || savedOrder;
      const disSet = new Set((bodyObj && bodyObj.draft && bodyObj.draft.disabled) || []);
      const byId = Object.fromEntries(baseRungs.map((r) => [r.id, r]));
      const rungsOut = ord.filter((id) => byId[id]).map((id, i) => ({
        ...clone(byId[id]),
        rank: i + 1,
        primary: i === 0,
        disabled: disSet.has(id),
        switchAt: Object.prototype.hasOwnProperty.call(swMap, id) ? swMap[id] : (savedSwitchAt[id] || 0)
      }));
      const pSw = rungsOut[0] ? Math.round((rungsOut[0].switchAt || 0) * 100) : 0;
      const resp = {
        schemaVersion: 1,
        scope: bodyObj.scope || "standard",
        revision: rev,
        draft: true,
        triggers: "usage_limits_only",
        ladder: rungsOut,
        newThreads: { enabled: true, max: 3, used: 0 },
        armed: { state: "armed", label: "Armed · 4 of 4 ready", readyCount: 4, totalCount: 4, backupCount: 3, needsAction: 0 },
        usage: { loops: 2, custom: 0 },
        simulation: (bodyObj.limited && bodyObj.limited.length) ? {
          limitedRanks: bodyObj.limited,
          limitedIds: bodyObj.limited.map((rk) => rungsOut[rk - 1] && rungsOut[rk - 1].id).filter(Boolean),
          steps: [],
          outcome: "takes_over",
          winnerId: rungsOut[1] ? rungsOut[1].id : "",
          winnerRank: 2,
          verdict: pSw > 0 ? ("Preview: switches at " + pSw + "% to #2.") : "Preview: switches at hard limit to #2."
        } : undefined
      };
      return { ok: true, status: 200, text: async () => JSON.stringify(resp), json: async () => resp };
    }
    if (path === "api/routes/plan" && method === "GET" && String(url).includes("scope=loop")) {
      const loopPlan = {
        schemaVersion: 1,
        scope: "loop",
        loopKey: kLoop,
        loopName: "custom-loop",
        usesStandard: false,
        revision: "r-loop-sw-1",
        triggers: "usage_limits_only",
        ladder: [
          { ...clone(baseRungs[0]), id: "primary", rank: 1, primary: true, switchAt: 0.85, usedPercent: 62 },
          { ...clone(baseRungs[3]), id: "b_backup", rank: 2, primary: false, switchAt: 0, usedPercent: 12 }
        ],
        newThreads: { enabled: true, max: 3, used: 0 },
        armed: { state: "armed", label: "Armed · 2 of 2 ready", readyCount: 2, totalCount: 2, backupCount: 1, needsAction: 0 },
        usage: { loops: 1, custom: 1 }
      };
      return { ok: true, status: 200, text: async () => JSON.stringify(loopPlan), json: async () => loopPlan };
    }
    if (path === "api/v1/routes/prepare") {
      prepCalls.push(bodyObj);
      return {
        ok: true, status: 200,
        json: async () => ({
          schemaVersion: 1, outcome: "preview", form: "f-sw-" + prepCalls.length, revision: rev,
          changes: [{ schemaVersion: 1, kind: "route_change", outcome: "preview", op: "ladder", list: bodyObj.loop ? "own" : "standard", before: savedOrder.slice(), after: (bodyObj.order || []).slice(), routes: [], loops: [{ loop: "loop-a", current: "primary", before: savedOrder, after: bodyObj.order || [], newlySkipped: [] }], warnings: [] }]
        })
      };
    }
    if (path === "api/v1/routes/confirm") {
      const lastPrep = prepCalls[prepCalls.length - 1];
      if (lastPrep && !lastPrep.loop) {
        savedOrder = (lastPrep.order || savedOrder).slice();
        savedDisabled = (lastPrep.disabled || []).slice();
        if (lastPrep.switchAt) savedSwitchAt = { ...lastPrep.switchAt };
        rev = "r-sw-" + (prepCalls.length + 1);
        liveDock = buildDock("2030-03-04T12:00:10Z");
      }
      return { ok: true, status: 200, json: async () => ({ schemaVersion: 1, outcome: "changed", revision: rev, text: "Saved." }) };
    }
    const payload = path === "api/v1/dock" ? clone(liveDock)
      : path === "api/v1/server" ? { ...clone(fixture.server), servedBy: "panel", version: "v0.4.0", changes: "on", routeChanges: "person", form: "f-session-sw" }
      : path === "api/v1/usage" ? clone(fixture.usage) : {};
    return { ok: true, status: 200, text: async () => JSON.stringify(payload), json: async () => payload };
  };
  w.TextEncoder = TextEncoder;
  w.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  w.scrollTo = () => {}; w.scrollBy = () => {}; w.Element.prototype.scrollIntoView = () => {};
  w.eval(js);
  await new Promise((r) => setTimeout(r, 80));

  const paneEl = w.document.getElementById("pane");

  // 1. View mode bars, markers, last-rung copy, custom <50% chip, zero sliders, zero jargon.
  if (paneEl.querySelector("input.ladder-slider")) errs.push("View mode must not render range sliders");
  if (paneEl.querySelector("button.ladder-rung .ladder-meter")) errs.push(".ladder-meter must be a sibling of button.ladder-rung, never nested inside it");
  const mPri = paneEl.querySelector('[data-rung-meter="r_pri"]');
  const mLow = paneEl.querySelector('[data-rung-meter="r_low"]');
  const mLast = paneEl.querySelector('[data-rung-meter="r_last"]');
  if (!mPri || mPri.dataset.state !== "fresh" || mPri.querySelector(".ladder-usage-fill")?.style.inlineSize !== "62%" || mPri.querySelector(".ladder-usage-marker")?.style.insetInlineStart !== "85%") {
    errs.push("View mode #1 bar/marker mismatch");
  }
  if (!mPri?.textContent.includes("62% used") || !mPri?.textContent.includes("switches at 85%")) {
    errs.push("View mode #1 caption mismatch: " + mPri?.textContent);
  }
  if (!mLow?.textContent.includes("Custom: 30%") || mLow.querySelector(".ladder-usage-marker")?.style.insetInlineStart !== "30%") {
    errs.push("View mode <50% custom YAML rung did not preserve 30% marker/chip: " + mLow?.textContent);
  }
  const mAgy = paneEl.querySelector('[data-rung-meter="r_agy"]');
  if (!mAgy || mAgy.querySelector(".ladder-usage-marker")?.style.insetInlineStart !== "100%" || mAgy.querySelector(".ladder-custom-chip") || !mAgy.textContent.includes("switches at hard limit")) {
    errs.push("non-Claude/Codex rung with hand-edited switch_at leaked proactive marker/chip: " + mAgy?.textContent);
  }
  if (!mLast || mLast.dataset.state !== "unknown" || !mLast.textContent.includes("Usage unavailable") || !mLast.textContent.includes("pauses loops at hard limit")) {
    errs.push("View mode last rung missing unknown state or 'pauses loops at hard limit': " + mLast?.textContent);
  }
  if (!paneEl.querySelector('[data-focus="sim-standard-1"]')?.textContent.includes("#1 reaches 85%")) {
    errs.push("What-if #1 button did not reflect 85% switch point");
  }
  // Jargon check on main ladder surface (excluding collapsed .ladder-advanced JSON).
  const mainLadderText = paneEl.querySelector(".ladder-main-panel")?.textContent || "";
  for (const banned of ["switch_at", "routes.yaml", "fallbacks.yaml", "looptender.yaml", "bb.new_thread"]) {
    if (mainLadderText.includes(banned)) errs.push("main ladder surface leaked config jargon: " + banned);
  }

  // Click View-mode caption to enter Edit mode and focus #1 slider.
  paneEl.querySelector('[data-focus="ladder-cap-standard-r_pri"]')?.click();
  await new Promise((r) => setTimeout(r, 40));
  const dlTicks = [...w.document.querySelectorAll("#ladder-switch-ticks option")].map((o) => o.value).join(",");
  if (dlTicks !== "50,75,85,90,100") errs.push("datalist #ladder-switch-ticks mismatch: " + dlTicks);
  const slPri = paneEl.querySelector('[data-rung-slider="r_pri"]');
  const slLow = paneEl.querySelector('[data-rung-slider="r_low"]');
  const slAgy = paneEl.querySelector('[data-rung-slider="r_agy"]');
  const slLast = paneEl.querySelector('[data-rung-slider="r_last"]');
  if (!slPri || w.document.activeElement !== slPri) errs.push("clicking View-mode caption did not enter Edit mode and focus #1 slider");
  if (!paneEl.querySelector('[data-rung-meter="r_pri"] .ladder-slider-readout')?.textContent.includes("Keeps 15% for you")) {
    errs.push("Edit mode #1 missing 'Keeps 15% for you' readout");
  }
  if (!slLow || slLow.value !== "50" || !paneEl.querySelector('[data-rung-meter="r_low"] .ladder-custom-chip')?.textContent.includes("Custom: 30%")) {
    errs.push("Edit mode <50% rung did not pin slider to 50 with Custom: 30% chip");
  }
  if (slAgy) errs.push("non-Claude/Codex antigravity rung must not render an editable proactive slider");
  if (!slLast || !paneEl.querySelector('[data-rung-meter="r_last"] .ladder-slider-readout')?.textContent.includes("Pauses loops at hard limit")) {
    errs.push("Edit mode last rung missing 'Pauses loops at hard limit' readout");
  }

  // 2. Keyboard PageDown/PageUp +-10 and 150ms debounce + mid-drag DOM preservation + abort/seq drop.
  planCalls.length = 0;
  slPri.dispatchEvent(new w.KeyboardEvent("keydown", { key: "PageDown", bubbles: true, cancelable: true }));
  if (slPri.value !== "75" || !slPri.getAttribute("aria-valuetext")?.includes("75 percent")) {
    errs.push("PageDown did not step slider by -10 to 75: value=" + slPri.value);
  }
  await new Promise((r) => setTimeout(r, 30));
  if (planCalls.length !== 1 || planCalls[0].body.draft.switchAt.r_pri !== 0.75) {
    errs.push("PageDown did not flush immediate plan preview with 0.75");
  }

  // Rapid input events coalesce under 150ms debounce; pointerdown preserves live slider element while preview resolves.
  planCalls.length = 0;
  const liveSlNode = paneEl.querySelector('[data-rung-slider="r_pri"]');
  liveSlNode.dispatchEvent(new w.MouseEvent("pointerdown", { bubbles: true }));
  liveSlNode.value = "82"; liveSlNode.dispatchEvent(new w.Event("input", { bubbles: true }));
  liveSlNode.value = "80"; liveSlNode.dispatchEvent(new w.Event("input", { bubbles: true }));
  liveSlNode.value = "78"; liveSlNode.dispatchEvent(new w.Event("input", { bubbles: true }));
  await new Promise((r) => setTimeout(r, 40));
  if (planCalls.length !== 0) errs.push("input events fired plan preview before 150ms debounce");
  await new Promise((r) => setTimeout(r, 160));
  if (planCalls.length !== 1 || planCalls[0].body.draft.switchAt.r_pri !== 0.78) {
    errs.push("150ms debounced preview did not coalesce to 0.78: count=" + planCalls.length);
  }
  if (paneEl.querySelector('[data-rung-slider="r_pri"]') !== liveSlNode) {
    errs.push("debounced plan response destroyed active slider DOM element mid-drag");
  }
  if (!paneEl.querySelector('[data-ladder-preview]')?.textContent.includes("switches at 78%")) {
    errs.push("in-place preview did not update while dragging slider");
  }
  // Document pointerup must defer re-render by a macrotask so the live slider receives synchronous change and flushes immediately.
  planCalls.length = 0;
  w.document.dispatchEvent(new w.MouseEvent("pointerup", { bubbles: true }));
  if (!liveSlNode.isConnected) errs.push("document pointerup synchronously detached slider before change could fire");
  liveSlNode.value = "78"; liveSlNode.dispatchEvent(new w.Event("change", { bubbles: true }));
  await new Promise((r) => setTimeout(r, 30));
  if (planCalls.length !== 1 || planCalls[0].body.draft.switchAt.r_pri !== 0.78) {
    errs.push("synchronous change after pointerup did not flush immediate plan preview: count=" + planCalls.length);
  }

  // Verify implicit Now-mode preview does NOT dim #1 when 62% < 78%, and DOES dim when 62% >= 60%.
  if (paneEl.querySelector('[data-rung="r_pri"] .ladder-rung.is-sim-limited')) {
    errs.push("implicit Now-mode preview falsely dimmed #1 below threshold");
  }
  let releaseSlow = null;
  holdNextPlan = new Promise((res) => { releaseSlow = res; });
  planCalls.length = 0;
  const slForAbort = paneEl.querySelector('[data-rung-slider="r_pri"]');
  slForAbort.value = "76"; slForAbort.dispatchEvent(new w.Event("change", { bubbles: true }));
  await new Promise((r) => setTimeout(r, 15));
  const slowReq = planCalls[0];
  slForAbort.value = "60"; slForAbort.dispatchEvent(new w.Event("change", { bubbles: true }));
  await new Promise((r) => setTimeout(r, 35));
  if (!slowReq?.signal?.aborted) errs.push("newer slider request did not abort earlier in-flight plan request");
  if (releaseSlow) releaseSlow();
  await new Promise((r) => setTimeout(r, 35));
  if (!paneEl.querySelector('[data-ladder-preview]')?.textContent.includes("switches at 60%")) {
    errs.push("stale aborted response overwrote newer 60% preview");
  }
  if (!paneEl.querySelector('[data-rung="r_pri"] .ladder-rung.is-sim-limited')) {
    errs.push("#1 at 62% with 60% threshold should highlight live threshold state");
  }

  // 3. Threshold-only Review & apply (preserving untouched 0.30 custom value + 100% -> 0 normalization) + 30s Undo restoring switchAt.
  const slLastEdit = paneEl.querySelector('[data-rung-slider="r_last"]');
  slLastEdit.value = "90"; slLastEdit.dispatchEvent(new w.Event("change", { bubbles: true }));
  await new Promise((r) => setTimeout(r, 30));
  const slPriFinal = paneEl.querySelector('[data-rung-slider="r_pri"]');
  slPriFinal.value = "80"; slPriFinal.dispatchEvent(new w.Event("change", { bubbles: true }));
  await new Promise((r) => setTimeout(r, 30));

  const revBtn = paneEl.querySelector('[data-focus="ladder-review-apply"]');
  if (!revBtn || revBtn.disabled) errs.push("Review & apply remained disabled for threshold-only changes");
  revBtn?.click();
  await new Promise((r) => setTimeout(r, 40));
  const lastPrep = prepCalls[prepCalls.length - 1];
  if (!lastPrep?.switchAt || lastPrep.switchAt.r_pri !== 0.8 || lastPrep.switchAt.r_low !== 0.3 || lastPrep.switchAt.r_agy !== 0.4 || lastPrep.switchAt.r_last !== 0.9) {
    errs.push("prepare op:ladder switchAt mismatch (custom 0.30 / non-Claude 0.40 preservation or normalization broken): " + JSON.stringify(lastPrep?.switchAt));
  }
  const dlgTxt = paneEl.querySelector("dialog.ladder-review-dialog")?.textContent || "";
  if (!dlgTxt.includes("80% (was 85%)") || !dlgTxt.includes("Pauses at 90% (was limit)")) {
    errs.push("Review dialog missing threshold diff tags: " + dlgTxt);
  }
  paneEl.querySelector('[data-focus="ladder-review-confirm"]')?.click();
  await new Promise((r) => setTimeout(r, 60));
  if (savedSwitchAt.r_pri !== 0.8 || savedSwitchAt.r_low !== 0.3 || savedSwitchAt.r_agy !== 0.4 || savedSwitchAt.r_last !== 0.9) {
    errs.push("Confirm did not persist threshold changes: " + JSON.stringify(savedSwitchAt));
  }
  paneEl.querySelector('[data-focus="ladder-undo-btn"]')?.click();
  await new Promise((r) => setTimeout(r, 60));
  if (savedSwitchAt.r_pri !== 0.85 || savedSwitchAt.r_low !== 0.3 || savedSwitchAt.r_agy !== 0.4 || savedSwitchAt.r_last !== 0) {
    errs.push("30s Undo did not restore prior switchAt thresholds: " + JSON.stringify(savedSwitchAt));
  }

  // Moving non-Claude/Codex rung (with hand-edited 0.40) to #1 must still show '#1 limited' (not '#1 reaches 40%').
  paneEl.querySelector('[data-focus="ladder-enter-edit"]')?.click();
  await new Promise((r) => setTimeout(r, 30));
  paneEl.querySelector('[data-focus="rung-menu-standard-r_agy"]')?.click();
  await new Promise((r) => setTimeout(r, 20));
  [...paneEl.querySelectorAll('.ladder-menu-pop [role="menuitem"]')].find((b) => b.textContent === "Move to top")?.click();
  await new Promise((r) => setTimeout(r, 30));
  if (paneEl.querySelector('[data-focus="sim-standard-1"]')?.textContent !== "#1 limited") {
    errs.push("What-if #1 button leaked proactive threshold for non-Claude/Codex rung: " + paneEl.querySelector('[data-focus="sim-standard-1"]')?.textContent);
  }
  paneEl.querySelector('[data-focus="ladder-discard"]')?.click();
  await new Promise((r) => setTimeout(r, 30));

  // Test "Use 50%" button clears custom <50% chip cleanly.
  paneEl.querySelector('[data-focus="ladder-enter-edit"]')?.click();
  await new Promise((r) => setTimeout(r, 30));
  paneEl.querySelector('[data-focus="ladder-use-50-standard-r_low"]')?.click();
  await new Promise((r) => setTimeout(r, 30));
  if (paneEl.querySelector('[data-rung-slider="r_low"]')?.value !== "50" || !paneEl.querySelector('[data-rung-meter="r_low"] .ladder-custom-wrap')?.hidden) {
    errs.push("Use 50% button did not replace custom 30% chip");
  }
  paneEl.querySelector('[data-focus="ladder-discard"]')?.click();
  await new Promise((r) => setTimeout(r, 30));

  // 4. Smart auto-defaults: (a) preserve all-100% ladder on reorder-only, (b) 1->2->3 growth auto-defaults with touched guard.
  savedOrder = ["r_pri", "r_low", "r_last"];
  savedSwitchAt = { r_pri: 0, r_low: 0, r_last: 0 };
  liveDock = buildDock("2030-03-04T12:00:20Z");
  w.document.getElementById("refresh")?.click();
  await new Promise((r) => setTimeout(r, 60));
  paneEl.querySelector('[data-focus="ladder-enter-edit"]')?.click();
  await new Promise((r) => setTimeout(r, 30));
  // Reorder r_low to top on all-100% ladder -> both stay 100%!
  paneEl.querySelector('[data-focus="rung-menu-standard-r_low"]')?.click();
  await new Promise((r) => setTimeout(r, 20));
  [...paneEl.querySelectorAll('.ladder-menu-pop [role="menuitem"]')].find((b) => b.textContent === "Move to top")?.click();
  await new Promise((r) => setTimeout(r, 30));
  if (paneEl.querySelector('[data-rung-slider="r_low"]')?.value !== "100" || paneEl.querySelector('[data-rung-slider="r_pri"]')?.value !== "100") {
    errs.push("reorder-only edit on all-100% ladder unexpectedly rewrote thresholds");
  }
  // Remove r_pri and r_last down to solo r_low (100%), then add r_pri (1->2: #1=85%, #2=100%), then add r_last (2->3: #1=85%, #2=90%, #3=100%).
  for (const remId of ["r_pri", "r_last"]) {
    paneEl.querySelector('[data-focus="rung-menu-standard-' + remId + '"]')?.click();
    await new Promise((r) => setTimeout(r, 15));
    [...paneEl.querySelectorAll('.ladder-menu-pop [role="menuitem"]')].find((b) => b.textContent === "Remove")?.click();
    await new Promise((r) => setTimeout(r, 25));
  }
  if (paneEl.querySelector('[data-rung-slider="r_low"]')?.value !== "100") errs.push("solo rung did not stay at 100%");
  paneEl.querySelector('[data-tray-add="r_pri"]')?.click();
  await new Promise((r) => setTimeout(r, 30));
  if (paneEl.querySelector('[data-rung-slider="r_low"]')?.value !== "85" || paneEl.querySelector('[data-rung-slider="r_pri"]')?.value !== "100") {
    errs.push("1->2 growth did not set #1=85% and #2=100%: got " + paneEl.querySelector('[data-rung-slider="r_low"]')?.value + "/" + paneEl.querySelector('[data-rung-slider="r_pri"]')?.value);
  }
  // Manually adjust #1 to 78% (touched), then add #3 -> #1 stays 78%, #2 gets 90%, #3 stays 100%.
  const slTouched = paneEl.querySelector('[data-rung-slider="r_low"]');
  slTouched.value = "78"; slTouched.dispatchEvent(new w.Event("change", { bubbles: true }));
  await new Promise((r) => setTimeout(r, 25));
  paneEl.querySelector('[data-tray-add="r_last"]')?.click();
  await new Promise((r) => setTimeout(r, 30));
  if (paneEl.querySelector('[data-rung-slider="r_low"]')?.value !== "78" || paneEl.querySelector('[data-rung-slider="r_pri"]')?.value !== "90" || paneEl.querySelector('[data-rung-slider="r_last"]')?.value !== "100") {
    errs.push("2->3 growth with touched guard failed: got " + [
      paneEl.querySelector('[data-rung-slider="r_low"]')?.value,
      paneEl.querySelector('[data-rung-slider="r_pri"]')?.value,
      paneEl.querySelector('[data-rung-slider="r_last"]')?.value
    ].join("/"));
  }
  paneEl.querySelector('[data-focus="ladder-discard"]')?.click();
  await new Promise((r) => setTimeout(r, 30));

  // 5. ScopeLoop primary switchAt immutability & Overview invariance.
  w.location.hash = "#/loop/" + kLoop;
  w.dispatchEvent(new w.HashChangeEvent("hashchange"));
  await new Promise((r) => setTimeout(r, 60));
  paneEl.querySelector('[data-focus="ladder-enter-edit-loop-' + kLoop + '"]')?.click();
  await new Promise((r) => setTimeout(r, 35));
  if (paneEl.querySelector('[data-rung-slider="primary"]')) errs.push("ScopeLoop primary unexpectedly rendered an editable slider");
  const slLoopBackup = paneEl.querySelector('[data-rung-slider="b_backup"]');
  if (!slLoopBackup) errs.push("ScopeLoop backup rung missing editable slider");
  else {
    slLoopBackup.value = "90"; slLoopBackup.dispatchEvent(new w.Event("change", { bubbles: true }));
    await new Promise((r) => setTimeout(r, 30));
    paneEl.querySelector('[data-focus="ladder-review-apply"]')?.click();
    await new Promise((r) => setTimeout(r, 35));
    const loopPrep = prepCalls[prepCalls.length - 1];
    if (!loopPrep?.switchAt || Object.prototype.hasOwnProperty.call(loopPrep.switchAt, "primary") || loopPrep.switchAt.b_backup !== 0.9) {
      errs.push("ScopeLoop prepare leaked primary switchAt or missed backup threshold: " + JSON.stringify(loopPrep?.switchAt));
    }
  }
  paneEl.querySelector('[data-focus="ladder-review-back"]')?.click();
  await new Promise((r) => setTimeout(r, 20));
  paneEl.querySelector('[data-focus="ladder-discard"]')?.click();
  await new Promise((r) => setTimeout(r, 25));

  // Overview must never render ladder usage bars or sliders.
  w.location.hash = "#/";
  w.dispatchEvent(new w.HashChangeEvent("hashchange"));
  await new Promise((r) => setTimeout(r, 50));
  if (paneEl.querySelector(".ladder-meter, .ladder-slider")) errs.push("Overview unexpectedly rendered route ladder sliders/meters");

  if (w.__renderError) errs.push(String(w.__renderError));
  dom.window.close();
  for (const e of errs) failures.push("switch-at-slider-ladder: " + e);
}

if (failures.length) {
  console.error(`dock.js failed while rendering ${failures.length} time(s):`);
  for (const f of failures.slice(0, 30)) console.error("  " + f);
  process.exit(1);
}
console.log(`dock.js rendered ${scenarios.length} scenarios on every page without an exception`);

// Separate finite endpoint contract; not an aggregate field or source-only test.
await (await import('./dock_pr_delivery_check.mjs')).checkSavedPR({ html, js, fixture });
