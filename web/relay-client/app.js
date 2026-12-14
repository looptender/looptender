import { refusal } from "./guard.js";
import { generateStatic } from "./noise.js";
import { Channel, pairOver, subprotocols } from "./client.js";
import { parseFragment } from "./wire.js";

const status = document.getElementById("status");
const code = document.getElementById("code");

function say(text) {
  status.textContent = text;
}

function exchanger(socket) {
  const waiting = [];
  socket.binaryType = "arraybuffer";
  socket.addEventListener("message", (e) => {
    const next = waiting.shift();
    if (next) next.resolve(new Uint8Array(e.data));
  });
  socket.addEventListener("close", () => {
    for (const w of waiting.splice(0)) w.reject(new Error("relay: the connection closed"));
  });
  return (frame) =>
    new Promise((resolve, reject) => {
      waiting.push({ resolve, reject });
      socket.send(frame);
    });
}

async function main() {
  const refused = await refusal(window);
  if (refused === "framed") return say("This page refuses to run inside another page.");
  if (refused === "service-worker") return say("A service worker is registered for this site. Remove it in the browser's site settings, then reload.");
  if (!location.hash) return say("Open the pairing link shown on your computer.");
  const fragment = parseFragment(location.hash);
  history.replaceState(null, "", location.pathname);
  const staticKey = await generateStatic(false);
  const socket = new WebSocket(`wss://${fragment.relayAddr}/v1/pair/${encodeURIComponent(fragment.deviceID)}`, subprotocols(fragment.pairingToken));
  await new Promise((resolve, reject) => {
    socket.addEventListener("open", resolve, { once: true });
    socket.addEventListener("error", reject, { once: true });
  });
  const channel = await Channel.start({ staticKey, deviceStatic: fragment.deviceStatic, relayAddr: fragment.relayAddr, deviceID: fragment.deviceID, psk: fragment.psk });
  const connectToken = crypto.getRandomValues(new Uint8Array(16));
  const shown = await pairOver(exchanger(socket), { channel, credentials: navigator.credentials, connectToken });
  code.textContent = shown;
  say("Type this code on your computer to finish pairing.");
}

main().catch((e) => say(`Pairing stopped: ${e.message}`));
