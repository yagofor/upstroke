// The page's only connection to the app: named requests and events.
// See docs/ui-api.md for the list.

const waiting = new Map();
const listeners = new Map();
let next = 1;
let send;

function receive(text) {
  let m;
  try { m = JSON.parse(text); } catch { return; }
  if (m.event) {
    for (const f of listeners.get(m.event) ?? []) f(m.data);
  } else if ("result" in m || "error" in m) {
    const w = waiting.get(m.id);
    waiting.delete(m.id);
    if (m.error) w?.reject(m.error); else w?.resolve(m.result);
  } // anything else is an echo of our own request
}

const ready = (async () => {
  const webview = window.chrome?.webview;
  if (webview) {
    webview.addEventListener("message", (e) => receive(e.data));
    send = (text) => webview.postMessage(text);
  } else {
    send = (await import("./dev.js")).connect(receive); // served by cmd/devhost only
  }
})();

/** Runs a method of the app. Rejects with { code, detail }. */
export async function call(method, params = null) {
  await ready;
  return new Promise((resolve, reject) => {
    const id = next++;
    waiting.set(id, { resolve, reject });
    send(JSON.stringify({ id, method, params }));
  });
}

/** Calls f with the data of every event of this name. Returns a stop function. */
export function on(event, f) {
  if (!listeners.has(event)) listeners.set(event, new Set());
  listeners.get(event).add(f);
  return () => listeners.get(event).delete(f);
}
