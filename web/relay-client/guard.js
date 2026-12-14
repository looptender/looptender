export async function refusal(win) {
  let framed = true;
  try {
    framed = win.top !== win.self;
  } catch {
    framed = true;
  }
  if (framed) return "framed";
  const sw = win.navigator && win.navigator.serviceWorker;
  if (sw && typeof sw.getRegistrations === "function") {
    const registrations = await sw.getRegistrations();
    if (registrations.length > 0) return "service-worker";
  }
  return null;
}
