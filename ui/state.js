// What the page knows, and how its parts reach each other.
import { call } from "./client.js";
import { say, has } from "./dom.js";

export const S = {
  info: null, settings: null, update: null,
  status: {}, models: {}, limits: {}, // by provider
  open: undefined, project: null, silent: false, unseen: false, overview: null, // FL Studio; unseen: silent for longer than a start takes, or "stale": it runs our old script
  retry: null, // looks for FL Studio now
  chat: null, busy: false, run: null, // run: the MCP server's start, see docs/ui-api.md
  sides: null, // which side of each change is in place, by its number; null while that was not asked
  view: "chat", tab: "models", shape: "panel",
};

const views = {};
export const view = (name, draw) => { views[name] = draw; };
let leave = null;

/** Shows a view. A view returns its element, and may have a leave() function. */
export function go(name = S.view) {
  S.view = name;
  leave?.();
  const e = views[S.shape === "bar" ? "bar" : name]();
  leave = e.leave ?? null;
  document.getElementById("app").replaceChildren(e);
  document.body.dataset.view = S.shape === "bar" ? "bar" : name;
}

let timer;
export function note(text = "") {
  const n = document.getElementById("note");
  n.textContent = text;
  clearTimeout(timer);
  if (text) timer = setTimeout(() => note(), 9000);
}

/** Words for an error of the app: { code, detail }. */
export function problem(e) {
  const code = e?.code;
  for (const k of ["error." + code, "studio." + code]) if (has(k)) return say(k);
  if (code === "limit_reached") return say("error.limit1");
  if (code === "signed_out") return say("error.signin2");
  if (code === "studio_unavailable" || code === "fl_studio_not_running") return say("status.closed");
  return say("error.generic") + (e?.detail ? " " + String(e.detail).slice(0, 200) : code ? ` (${code})` : e ? ` (${e})` : "");
}

/** Runs something the user asked for and says if it did not work. */
export async function run(f) {
  note();
  try { return await f(); } catch (e) {
    if (e?.code !== "interrupted") note(problem(e));
    return undefined;
  }
}

export async function change(fields) {
  S.settings = await call("settings.change", fields);
  return S.settings;
}

export async function shape(name) {
  S.shape = name;
  await call("app.shape", { name });
  go();
}

export const members = () => (S.chat?.members?.length ? S.chat.members : S.settings.current) ?? [];

/** The name of a member's model, as its tool gives it. */
export function modelName(m) {
  return S.models[m.provider]?.find((x) => x.id === m.model)?.name ?? m.model;
}

/** Loads a tool's state, models and limits. Each is quick to fail when signed out. */
export async function look(id, again = false) {
  if (again) { delete S.models[id]; delete S.limits[id]; }
  S.status[id] ??= { installed: false }; // stays when the tool does not answer
  const s = (S.status[id] = await call("provider.status", { id }));
  if (s.signedIn) {
    S.models[id] ??= await call("provider.models", { id }).catch(() => undefined);
  }
  return s;
}
