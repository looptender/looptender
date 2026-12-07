"use strict";
(() => {
  const b64u = {
    enc: (buf) => btoa(String.fromCharCode(...new Uint8Array(buf))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, ""),
    dec: (s) => Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/") + "===".slice((s.length + 3) % 4)), (c) => c.charCodeAt(0)),
  };
  const status = (text) => { const el = document.querySelector(".status"); if (el) el.textContent = text; };
  const form = () => document.body.dataset.form || "";
  const post = async (path, body) => {
    const res = await fetch(path, { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json", "X-Looptender-Form": form() }, body: JSON.stringify(body || {}) });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || "Refused.");
    return data;
  };
  const creationOptions = (o) => {
    const pk = o.publicKey;
    pk.challenge = b64u.dec(pk.challenge);
    pk.user.id = b64u.dec(pk.user.id);
    (pk.excludeCredentials || []).forEach((c) => { c.id = b64u.dec(c.id); });
    return { publicKey: pk };
  };
  const requestOptions = (o) => {
    const pk = o.publicKey;
    pk.challenge = b64u.dec(pk.challenge);
    (pk.allowCredentials || []).forEach((c) => { c.id = b64u.dec(c.id); });
    return { publicKey: pk };
  };
  const credentialJSON = (c) => {
    const r = c.response;
    const out = { id: c.id, rawId: b64u.enc(c.rawId), type: c.type, response: { clientDataJSON: b64u.enc(r.clientDataJSON) } };
    if (r.attestationObject) out.response.attestationObject = b64u.enc(r.attestationObject);
    if (r.authenticatorData) out.response.authenticatorData = b64u.enc(r.authenticatorData);
    if (r.signature) out.response.signature = b64u.enc(r.signature);
    if (r.userHandle) out.response.userHandle = b64u.enc(r.userHandle);
    return out;
  };
  const assert = async (options) => credentialJSON(await navigator.credentials.get(requestOptions(options)));

  const pair = async () => {
    const code = location.hash.slice(1);
    if (!code) { status("This link has no pairing code. Start pairing again on the computer."); return; }
    history.replaceState(null, "", location.pathname);
    status("Creating a passkey…");
    const options = await post("/api/pair/begin", { code });
    const cred = await navigator.credentials.create(creationOptions(options));
    const done = await post("/api/pair/finish", { code, credential: credentialJSON(cred) });
    document.querySelector(".code").textContent = done.comparison;
    document.querySelector(".comparison").hidden = false;
    status("Now confirm on the computer. Then sign in here.");
  };

  const signIn = async () => {
    status("Waiting for your passkey…");
    const begin = await post("/api/sign-in/begin");
    const credential = await assert(begin.options);
    const done = await post("/api/sign-in/finish", { challenge: begin.challenge, credential });
    location.assign(done.next);
  };

  let pending = null;
  const showReview = (reply) => {
    const box = document.querySelector(".review");
    const p = reply.preview || {};
    box.querySelector(".review-text").textContent = p.title || "Review this change.";
    const list = box.querySelector(".review-lines");
    list.replaceChildren(...(p.lines || []).map((l) => { const li = document.createElement("li"); li.textContent = Array.isArray(l) ? l.map((part) => part.t || (part.at ? new Date(part.at).toLocaleString() : "")).join("") : String(l); return li; }));
    box.querySelector("[data-confirm]").textContent = reply.passkey ? "Confirm with passkey" : "Confirm";
    box.hidden = false;
  };
  const prepare = async (action) => {
    const key = document.body.dataset.key;
    status("");
    const reply = await post(`/api/loops/${encodeURIComponent(key)}/prepare`, { action });
    if (reply.result) { status(reply.result.text || reply.result.outcome); return; }
    pending = { action, reply };
    showReview(reply);
  };
  const confirm = async () => {
    if (!pending) return;
    const key = document.body.dataset.key;
    const { action, reply } = pending;
    pending = null;
    const body = { action, form: reply.form };
    if (reply.passkey) {
      body.challenge = reply.challenge;
      body.credential = await assert(reply.options);
    }
    const done = await post(`/api/loops/${encodeURIComponent(key)}/confirm`, body);
    document.querySelector(".review").hidden = true;
    status((done.result && (done.result.text || done.result.outcome)) || "Done.");
  };

  const run = (fn) => (ev) => { const b = ev.currentTarget; b.disabled = true; fn(b).catch((e) => status(e.message || String(e))).finally(() => { b.disabled = false; }); };
  document.addEventListener("DOMContentLoaded", () => {
    if (!window.PublicKeyCredential) status("This browser does not support passkeys.");
    document.querySelectorAll("[data-action=pair]").forEach((b) => b.addEventListener("click", run(pair)));
    document.querySelectorAll("[data-action=sign-in]").forEach((b) => b.addEventListener("click", run(signIn)));
    document.querySelectorAll("[data-action=sign-out]").forEach((b) => b.addEventListener("click", run(async () => { const d = await post("/api/sign-out"); location.assign(d.next); })));
    document.querySelectorAll("[data-prepare]").forEach((b) => b.addEventListener("click", run((el) => prepare(el.dataset.prepare))));
    document.querySelectorAll("[data-confirm]").forEach((b) => b.addEventListener("click", run(confirm)));
    document.querySelectorAll("[data-cancel]").forEach((b) => b.addEventListener("click", () => { pending = null; document.querySelector(".review").hidden = true; }));
    const wanted = location.hash.slice(1);
    if (document.body.dataset.page === "loop" && ["pause", "stop", "resume"].includes(wanted)) {
      history.replaceState(null, "", location.pathname);
      prepare(wanted).catch((e) => status(e.message || String(e)));
    }
    document.querySelectorAll("[data-revoke]").forEach((b) => b.addEventListener("click", run(async (el) => { await post(`/api/devices/${encodeURIComponent(el.dataset.revoke)}/revoke`); el.closest("li").remove(); status("Revoked."); })));
  });
})();
