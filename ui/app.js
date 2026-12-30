// Starts the page and keeps it in step with the app.
import { call, on } from "./client.js";
import { setLanguage } from "./dom.js";
import { S, go, run, shape } from "./state.js";
import { refreshHeader, refreshOverview } from "./chat.js";
import "./who.js";
import "./settings.js";
import "./setup.js";
import "./bar.js";

const dark = matchMedia("(prefers-color-scheme: dark)");
function dress() {
  const t = S.settings.theme || (dark.matches ? "dark" : "light");
  document.body.classList.toggle("lv", t === "light");
  document.body.classList.toggle("dv", t !== "light");
  setLanguage(S.settings.language);
}
dark.addEventListener("change", () => { if (S.settings) { dress(); go(); } });

// A file that is dropped beside the text field must not open in place of the page.
for (const e of ["dragover", "drop"]) addEventListener(e, (x) => { if (x.defaultPrevented) return; x.preventDefault(); if (x.dataTransfer) x.dataTransfer.dropEffect = "none"; });

on("settings", (s) => { S.settings = s; dress(); });
on("studio", (s) => { S.open = s.open; if (!s.open) lost(); else setTimeout(ask, 4000); });

let silentSince = 0;
const PATIENCE = 30000; // FL Studio needs a while to start
function lost() {
  const had = S.project;
  S.project = null; S.silent = S.open === true; S.overview = null;
  silentSince = Date.now(); S.unseen = false;
  if (had || S.view === "chat") redraw();
}
// Only screens without unfinished input are drawn again on their own.
function redraw() {
  if (S.view === "chat" && !S.chat && !document.querySelector("textarea")?.value) go();
  else refreshHeader();
}
let asking = false;
async function ask() {
  if (asking || document.hidden || S.busy || S.view === "setup") return;
  asking = true;
  try {
    const p = await call("studio.project"), first = !S.project || S.project.name !== p.name;
    S.project = p; S.open = true; S.silent = S.unseen = false;
    if (first) redraw(); else refreshHeader();
    if (first || !p.name) refreshOverview(); // without a name another project looks the same
  } catch (e) {
    if (e.code === "bridge_busy") { S.open = true; asking = false; return; } // FL Studio answers another program
    if (e.code === "script_outdated") { // after an update: FL Studio still runs our old script
      const news = S.unseen !== "stale";
      S.project = S.overview = null; S.open = S.silent = true; S.unseen = "stale"; asking = false;
      if (news) redraw();
      return;
    }
    if (S.open === undefined) S.open = e.code === "bridge_not_answering";
    if (S.project || S.silent !== S.open) lost();
    else if (S.silent && !S.unseen && Date.now() - silentSince > PATIENCE) { S.unseen = true; redraw(); }
  }
  asking = false;
}
S.retry = ask;
setInterval(ask, 10000);

document.addEventListener("mousedown", (e) => {
  const edge = e.target.dataset?.edge;
  if (e.button === 0 && edge && S.shape === "panel") call("app.drag", { edge });
  else if (e.button === 0 && e.target.closest("[data-drag]") && !e.target.closest("button, input, a, summary")) call("app.drag", { edge: "" });
});
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  if (S.shape === "bar" || S.view === "chat") call("app.hide");
  else if (S.view !== "setup") go("chat");
});
on("shown", () => { document.querySelector(".compose textarea, .bar input")?.focus(); ask(); });

// Ends when the first view is laid out, and on the screen if the window is open.
async function drawn() {
  if (!document.hidden) await Promise.race([new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))), new Promise((r) => setTimeout(r, 3000))]);
  const view = document.querySelector("#app > *");
  if (!view?.textContent || !view.getBoundingClientRect().height) throw new Error("the page is empty");
}

run(async () => {
  S.info = await call("app.info");
  S.settings = S.info.settings;
  S.update = S.info.update;
  dress();
  document.title = S.info.name;
  if (S.settings.ready) go("chat");
  else { S.view = "setup"; await shape("setup"); }
  document.body.dataset.ready = "yes";
  await drawn();
  await call("app.ready"); // only a page that got this far proves that a new version works
  ask();
  const p = S.settings.current[0]?.provider; // for the model's proper name
  if (p) call("provider.models", { id: p }).then((l) => { S.models[p] = l; redraw(); }, () => {});
});
