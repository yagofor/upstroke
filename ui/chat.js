// The conversation.
import { call, on } from "./client.js";
import { h, say, has, icon, iconButton, button, logo, markdown, names, clock, segments } from "./dom.js";
import { screen, pictures } from "./screen.js";
import { S, view, go, run, note, problem, members, modelName, shape, look, change } from "./state.js";
import { describe, line, question, plain, facts, show } from "./steps.js";

const link = (url) => run(() => call("app.openLink", { url }));
const isTeam = () => members().length > 1;
const colours = ["r0", "r1", "r2"];

// ---- the top line

export function title() {
  return S.project?.file || S.chat?.title || (S.chat?.project ?? "") || say("window.untitled");
}
export function studioLine() {
  if (S.project) return say("status.connected", { tempo: Number(S.project.tempo).toLocaleString(undefined, { maximumFractionDigits: 2 }) });
  return say(S.silent ? "status.silent" : "status.closed");
}
export function header() {
  const e = h("header", { class: "top", "data-drag": "" }, logo(24),
    h("span", { class: "names" }, h("strong", {}, title()), h("small", {}, studioLine())),
    iconButton("list", say("nav.chats"), () => go("chats")),
    iconButton("plus", say("nav.new"), fresh),
    iconButton("tune", say("nav.settings"), () => go("settings")),
    iconButton("minus", say("nav.shrink"), () => run(() => shape("bar"))));
  return e;
}
export function refreshHeader() {
  const n = document.querySelector(".top .names");
  n?.replaceChildren(h("strong", {}, title()), h("small", {}, studioLine()));
}

export function fresh() {
  if (S.busy) { note(say("error.busy")); return; }
  S.chat = opening = null;
  compared = null;
  go("chat");
}
let opening = null; // { id, events }: what happens while a chat is being read
export async function openChat(id) {
  const mine = (opening = { id, events: [] });
  let chat;
  try { chat = await call("chat.get", { id }); } catch (e) { if (opening !== mine) return; opening = null; throw e; }
  if (opening !== mine) return; // another chat was chosen in the meantime
  opening = null;
  for (const m of chat.messages) if (m.role === "assistant") m.parts ??= [];
  S.chat = chat;
  S.busy = !!chat.busy;
  for (const u of mine.events) apply(u); // only what is newer than the copy
  await sync();
  if (S.chat !== chat) return;
  compared = null;
  go("chat");
  if (chat.messages.at(-1)?.failure) reasons();
}
/** Asks which changes FL Studio's server still knows, and which side of each is in place. */
async function sync() {
  const last = S.chat?.messages.at(-1);
  if (!last || !changesOf(last).some((s) => s.change)) return;
  const r = await call("studio.changes").catch(() => null);
  S.run = r?.run ?? null;
  S.sides = new Map((r?.list?.changes ?? []).map((c) => [c.change, c.showing]));
}
/** Loads what the ways out of a failure need: other accounts, and when the limit returns. */
async function reasons() {
  const p = members()[0]?.provider;
  await Promise.all([...S.info.providers.map((id) => look(id).catch(() => {})), call("provider.limits", { id: p }).then((l) => { S.limits[p] = l; }, () => {})]);
  soon();
}

// ---- the display

const targets = () => {
  const last = S.chat?.messages.at(-1), busy = new Set(), hit = new Set(), out = new Set();
  for (const p of last?.parts ?? []) {
    const s = p.step;
    if (!s || s.risk === "read" || !s.args) continue;
    const key = s.args.channel !== undefined ? "c" + s.args.channel : s.args.track !== undefined && s.tool !== "playlist_track_set" ? "t" + s.args.track : "";
    if (!key) continue;
    if (s.state === "waiting" && s.risk === "risky") out.add(key);
    else if (s.state === "running" || s.state === "waiting") busy.add(key);
    else if (s.state === "done") hit.add(key);
  }
  return { busy, hit, out };
};
function levels() {
  const t = targets(), shown = compared?.show !== "before";
  return S.overview.channels.slice(0, 40).map((c) => {
    const is = (set) => set.has("c" + c.channel) || (c.mixer_track > 0 && set.has("t" + c.mixer_track));
    return { level: c.muted ? 0.04 : c.volume, mark: is(t.out) ? "out" : is(t.busy) ? "busy" : shown && is(t.hit) ? "hit" : "" };
  });
}
function display() {
  if (S.overview?.channels?.length) return screen(S.overview.channels.map((c) => c.name).join(", ").slice(0, 200), 80, pictures.levels(levels));
  return screen(studioLine(), 80, (...a) => pictures.wave(S.busy)(...a));
}
export async function refreshOverview() {
  if (!S.project) { S.overview = null; return; }
  const had = !!S.overview;
  S.overview = await call("studio.overview").catch(() => null);
  if (had !== !!S.overview && S.view === "chat" && S.shape === "panel" && S.chat && !document.querySelector(".compose :focus")) go();
}

// ---- one turn

const kept = new Map(); // question cards by step, so that a slide is not cut off by new text
const opened = new Set();

function label(member) {
  const i = Math.max(0, members().findIndex((m) => m.id === member));
  const m = members()[i];
  const role = { planner: "role.planner", maker: "role.maker", listener: "role.listener" }[m?.id];
  return h("p", { class: "who " + (colours[i] ?? "r0") }, role ? say(role) : m?.name || m?.model || "");
}

function answer(m, last) {
  const box = h("div", { class: "answer" });
  const live = last && S.busy, steps = [];
  let who = null;
  if (last && isTeam() && m.parts?.length) box.append(lanes(m));
  for (const p of m.parts ?? []) {
    if (p.kind === "step") { steps.push(p.step); continue; }
    if (p.kind !== "text" || !p.text?.trim()) continue;
    if (isTeam() && (p.member ?? "") !== who) { who = p.member ?? ""; box.append(label(who || members()[0].id)); }
    box.append(...markdown(p.text, link));
  }
  if (live) {
    const now = m.parts?.at(-1);
    const doing = steps.filter((s) => s.state === "running").at(-1);
    const waits = steps.filter((s) => s.state === "waiting");
    if (!waits.length) box.append(h("p", { class: "now", "aria-live": "polite" }, doing ? line(doing) : now?.kind === "search" ? say("chat.searched", { name: now.text }) : say("chat.thinking")));
    box.append(h("ul", { class: "steps" }, steps.filter((s) => s.state !== "waiting" && s !== doing).slice(-5).map((s) => h("li", { class: s.state }, line(s)))));
    const noted = steps.find((s) => s.note?.startsWith("notes_script_"));
    if (noted) box.append(notesHelp(noted.note === "notes_script_press_again"));
    for (const s of waits) box.append(kept.get(s.id) ?? ask(s));
    return box;
  }
  const done = changesOf(m);
  if (done.length) box.append(changes(m, done, last));
  if (steps.length) {
    const d = h("details", { class: "all", open: opened.has(m.id), ontoggle: (e) => (e.target.open ? opened.add(m.id) : opened.delete(m.id)) },
      h("summary", {}, say("chat.steps", { n: steps.length })),
      h("ul", { class: "steps" }, steps.map((s) => h("li", { class: s.state }, line(s)))));
    box.append(d);
  }
  if (last && S.chat.unsaved) box.append(h("section", { class: "card ask" }, h("h3", {}, say("chat.unsaved")), h("p", { class: "quiet" }, say("chat.unsavedDetail")),
    h("div", { class: "buttons" }, button(say("error.retry"), "main", () => run(async () => { const chat = S.chat; await call("chat.save", { id: chat.id }); chat.unsaved = false; redrawLast(); })))));
  if (m.failure) box.append(failure(m, last));
  else if (m.stopped || m.cut) box.append(h("p", { class: "quiet" }, say(m.cut ? "chat.cut" : "chat.stopped")));
  return box;
}

const untouched = new Set(["ask_teammate", "transport", "window_show"]); // these leave the project as it is
/** The steps that changed the project, or may have, without those that the model has taken back itself. */
export function changesOf(m) {
  const steps = (m.parts ?? []).map((p) => p.step).filter((s) => s && s.risk !== "read" && (s.state === "done" || s.state === "unsure") && !untouched.has(s.tool));
  const key = (s) => s.run + " " + (s.change || s.args?.change);
  const back = new Set(steps.filter((s) => s.reverted && s.state === "done").map((s) => s.run + " " + s.reverted));
  const own = new Set(steps.filter((s) => s.change && !compares(s) && !s.reverted).map(key));
  const cancels = (s) => s.reverted && own.has(s.run + " " + s.reverted); // a change of an earlier answer that was taken back is news
  // Switching between before and after counts here only for a change of an earlier answer: for one of
  // this answer, FL Studio's server tells which side is in place.
  return steps.filter((s, i) => (compares(s) ? s.state === "unsure" || (!own.has(key(s)) && !steps.slice(i + 1).some((x) => compares(x) && key(x) === key(s))) : s.state === "unsure" || !cancels(s)) && (s.reverted || !back.has(key(s))));
}
const compares = (s) => s.tool === "change_compare";

// ---- the change card, and before/after

// These write a changed copy of the project file.
const inCopy = new Set(["effect_move", "clips_edit"]);

let compared = null; // { message, show, undone, extra: Map(step id → changes), waiting }

function state(m) {
  if (compared?.message === m.id) return compared;
  // stuck: it stopped half way. other: another project is open now. failed: steps that did not go back.
  const st = (compared = { message: m.id, show: "after", undone: false, conflict: null, stuck: false, other: false, failed: new Set() });
  const sides = changesOf(m).flatMap((s) => pairs(s, st)).map((p) => S.sides?.get(p.change) ?? "after");
  if (sides.length && sides.every((x) => x === "before")) { st.show = "before"; st.undone = true; } else st.stuck = sides.includes("before") || sides.includes("mixed"); // mixed: one change went back in part
  return st;
}
/** A step's own change and what the user has moved since, as far as it can go back. */
const pairs = (s, st) => (st.other || s.state !== "done" || compares(s) || s.reverted ? [] : [s, ...(s.later ?? [])].filter((x) => x.change && x.canRevert && x.run && x.run === S.run && (!S.sides || S.sides.has(x.change))));
/** What stays changed in the open project when the rest goes back. */
const stays = (done, st) => done.filter((s) => !inCopy.has(s.tool) && (st.failed.has(s.id) || pairs(s, st).length !== 1 + (s.later?.length ?? 0)));
const listed = (steps) => [...new Set(steps.map((s) => { const d = describe(s); return d.target ? d.target + " (" + d.tool + ")" : d.tool; }))].join(", ");

function changes(m, done, last) {
  const st = last ? state(m) : null;
  const card = h("section", { class: "card changes" }, done.map((s) => {
    const d = describe(s), v = d.values[0];
    const head = h("button", { type: "button", class: "row", "aria-expanded": String(opened.has(s.id)), onclick: () => { opened.has(s.id) ? opened.delete(s.id) : opened.add(s.id); redrawLast(); } },
      h("span", { class: "grow" }, h("strong", {}, d.target || d.tool), " ", h("span", { class: "quiet" }, d.values.length === 1 ? v.label : d.target ? d.tool : "")),
      d.values.length === 1 ? h("strong", { class: "value" }, v.text) : null, icon("down", 18));
    const row = h("div", {}, head);
    if (opened.has(s.id)) {
      const live = st && pairs(s, st).length > 0;
      const control = live && s.project && d.values.find((x) => x.range);
      row.append(control ? fader(s, control, st) : facts(s));
      if (inCopy.has(s.tool)) row.append(h("p", { class: "hint" }, say("change.copy")));
      else if (s.tool === "notes_write") row.append(h("p", { class: "hint" }, say("change.notes")));
      else if (live === false) row.append(h("p", { class: "hint" }, say("change.noCompare")));
    }
    if (s.state === "unsure") row.append(h("p", { class: "hint" }, say("change.unsure")));
    else if (inCopy.has(s.tool)) row.append(h("p", { class: "hint" }, say("change.fileCopy")));
    return row;
  }));
  const can = st && !S.busy && done.some((s) => pairs(s, st).length);
  if (!can) return st?.other ? h("div", { class: "result" }, card, h("p", { class: "quiet" }, say("change.otherProject"))) : card;
  const rest = stays(done, st);
  const both = h("div", { class: "compare" },
    segments(say("change.before") + " / " + say("change.after"), [["before", say("change.before")], ["after", say("change.after")]], st.show, (v) => compare(m, done, v, false)),
    button(say(st.undone ? "change.redo" : "change.undo"), "key", () => compare(m, done, st.undone ? "after" : "before", !st.undone)));
  const out = [card, both];
  if (st.stuck) out.unshift(h("p", { "aria-live": "polite" }, say("change.stuck")));
  else if (st.undone) out.unshift(h("p", { "aria-live": "polite" }, say(rest.length ? "change.undonePart" : "change.undone", { names: listed(rest) })));
  else if (rest.length) out.push(h("p", { class: "quiet" }, say("change.notCovered", { names: listed(rest) })));
  if (st.conflict) out.push(conflict(m, done, st));
  return h("div", { class: "result" }, out);
}

function fader(step, v, st) {
  const input = h("input", { type: "range", min: v.range[0], max: v.range[1], step: v.range[2], value: v.value, "aria-label": describe(step).target + " " + v.label,
    oninput: (e) => { v.value = Number(e.target.value); place(); showValue(e.target, v); },
    onchange: () => inTurn(st, async () => {
      if (st.show === "before") await toSide(changesOf(S.chat.messages.at(-1)), st, "after"); // the value belongs to the changed project
      if (st.conflict || st.stuck || st.other) return;
      const value = v.value;
      try {
        const r = await call("studio.adjust", { chat: S.chat.id, step: step.id, tool: step.tool, args: step.args, name: v.name, value, project: step.project });
        step.later = [...(step.later ?? []), r];
        if (r.change) S.sides?.set(r.change, "after");
      } catch (e) {
        if (e.code === "other_project") st.other = true;
        if (e.code === "outcome_unknown") st.failed.add(step.id);
        throw e;
      }
    }) });
  const cap = h("i", { class: "cap" });
  const place = () => { cap.style.left = `calc(22px + ${(v.value - v.range[0]) / (v.range[1] - v.range[0])} * (100% - 78px))`; };
  place();
  return h("div", { class: "screen fader" }, h("i", { class: "slot" }), h("i", { class: "ticks" }), cap, input);
}
function showValue(input, v) {
  const e = input.closest(".changes > div")?.querySelector(".value");
  if (e) e.textContent = show(v.name, v.value);
}

/** One thing at a time: a fader and a comparison must not overtake each other. */
function inTurn(st, f) {
  return (st.queue = (st.queue ?? Promise.resolve()).then(() => run(f)).then(redrawLast));
}
function compare(m, done, to, undo, force = 0) {
  const st = state(m);
  if (st.waiting) return st.queue;
  st.waiting = true;
  return inTurn(st, async () => { try { await toSide(done, st, to, undo, force); } finally { st.waiting = false; } });
}
/** Puts the values before or after the changes in place. The numbers of changes grow, and
    one value may have been changed more than once: back in reverse, forward in order. */
async function toSide(done, st, to, undo = false, force = 0) {
  st.conflict = null;
  const all = done.flatMap((s) => pairs(s, st).map((p) => ({ change: p.change, run: p.run, step: s }))).sort((a, b) => (to === "before" ? b.change - a.change : a.change - b.change));
  const moved = () => { const n = all.filter((p) => S.sides?.get(p.change) === to).length; return n > 0 && n < all.length; };
  for (const p of all) {
    try {
      await call("studio.compare", { run: p.run, change: p.change, show: to, force: force === p.change });
      (S.sides ??= new Map(all.map((x) => [x.change, st.show]))).set(p.change, to);
    } catch (e) {
      if (e.code === "changed_since") { st.conflict = { change: p.change, step: p.step, to, undo }; st.stuck = moved(); return; }
      if (e.code === "other_project") { st.other = true; return; }
      if (e.code === "change_gone") { S.run = null; throw { code: "generic", detail: say("change.gone") }; }
      st.stuck = e.code !== "cannot_revert" || st.stuck;
      if (e.code !== "cannot_revert") throw e;
      st.failed.add(p.step.id);
    }
  }
  st.stuck = false;
  st.show = to;
  st.undone = undo;
}
/** Before and after for the thin bar. */
export function barCompare(draw) {
  const m = S.chat.messages.at(-1), done = changesOf(m), st = state(m);
  if (!done.some((s) => pairs(s, st).length) || stays(done, st).length || st.stuck) return null; // the window explains what stays
  return segments(say("change.before") + " / " + say("change.after"), [["before", say("change.before")], ["after", say("change.after")]], st.show, (v) => compare(m, done, v, false).then(draw), "short");
}
function conflict(m, done, st) {
  const c = st.conflict, d = describe(c.step);
  return h("section", { class: "card ask" }, h("h3", {}, say("change.conflict", { name: d.target || d.tool })),
    h("div", { class: "buttons" },
      button(say("change.keepYours"), "main", () => { st.conflict = null; redrawLast(); }),
      button(say("change.useMine"), "key", () => compare(m, done, c.to, c.undo, c.change))));
}

// ---- questions

const comparable = new Set(["mixer_set", "mixer_eq", "mixer_route", "channel_set", "tempo_set", "effect_set", "plugin_set"]);

function reply(step, allow, remember = false) {
  return run(async () => {
    await call("chat.answer", { id: S.chat.id, step: step.id, allow, remember });
    kept.delete(step.id);
  });
}

function ask(step) {
  // What the question leaves out is shown at once: nobody should agree to it unseen.
  const more = h("details", { class: "all", open: !plain(step) }, h("summary", {}, say("chat.details")), facts(step));
  let e;
  if (step.canRemember) {
    e = h("section", { class: "card ask", role: "alertdialog", "aria-label": question(step) }, h("h3", {}, question(step)), inCopy.has(step.tool) || comparable.has(step.tool) ? h("p", { class: "quiet" }, say(inCopy.has(step.tool) ? "change.fileCopy" : "ask.compare")) : null, more,
      h("div", { class: "buttons" }, button(say("ask.do"), "main", () => reply(step, true)), button(say("ask.dont"), "key", () => reply(step, false)),
        button(say("ask.always"), "key", () => reply(step, true, true))));
  } else {
    e = h("section", { class: "risk", role: "alertdialog", "aria-label": question(step) }, h("h3", {}, question(step)), h("p", { class: "quiet" }, inCopy.has(step.tool) ? say("change.fileCopy") : say("ask.risky")), more,
      h("div", { class: "slide-row" }, slide(say(step.tool === "notes_write" && step.args?.clear ? "ask.slide" : "ask.slideDo"), () => reply(step, true)), button(say("ask.dont"), "key tall", () => reply(step, false))));
  }
  kept.set(step.id, e);
  return e;
}

/** A yes that cannot be given by accident: slide the cap to the end. */
function slide(text, yes) {
  const fill = h("i", { class: "fill" }), cap = h("i", { class: "grip" }, h("b"), h("b"), h("b"));
  const input = h("input", { type: "range", min: 0, max: 100, step: 1, value: 0, "aria-label": text });
  const place = () => {
    const d = Number(input.value);
    cap.style.left = `calc(${d}% - ${d * 0.6}px)`;
    fill.style.width = `calc(${d}% + ${60 - d * 0.6}px)`;
    fill.style.opacity = d ? 1 : 0;
  };
  // A press in the middle must not jump there: only a drag that began at the cap counts.
  let from = 0;
  input.addEventListener("pointerdown", (e) => { const r = input.getBoundingClientRect(); if (e.clientX - r.left > 64) e.preventDefault(); });
  input.addEventListener("input", () => { const d = Number(input.value); if (d - from > 40 && !from) { input.value = from; } from = Number(input.value); place(); });
  const end = () => {
    if (Number(input.value) >= 97) { input.disabled = true; yes(); } else { input.value = 0; from = 0; place(); }
  };
  input.addEventListener("pointerup", end);
  input.addEventListener("keyup", (e) => { if (Number(input.value) >= 97 && ["ArrowRight", "End", "Enter"].includes(e.key)) end(); });
  place();
  return h("span", { class: "slide" }, fill, h("span", { class: "slide-text" }, text), cap, input);
}

function notesHelp(again) {
  if (again) return h("section", { class: "card ask" }, h("h3", {}, say("notes.press1"), " ", h("span", { class: "two" }, say("notes.press2"))), h("p", {}, h("strong", {}, say("notes.press"))), h("p", { class: "quiet" }, say("notes.pressDetail")));
  const step = (n) => h("li", {}, h("kbd", {}, String(n)), h("span", {}, h("strong", {}, say("notes.step" + n)), h("small", {}, say(`notes.step${n}Detail`))), n === 1 ? h("i", { class: "find" }, icon("wrench", 24)) : null);
  return h("section", { class: "card ask" }, h("h3", {}, say("notes.title1"), " ", h("span", { class: "two" }, say("notes.title2"))), h("ol", { class: "how" }, step(1), step(2), step(3)), h("p", { class: "quiet" }, say("notes.again")));
}

// ---- a team at work, as clips on a playlist

function lanes(m) {
  const ms = members(), rows = ms.map(() => []);
  const w = 46;
  let at = 0;
  for (const p of m.parts) {
    const i = Math.max(0, ms.findIndex((x) => x.id === p.member));
    const text = p.kind === "step" ? describe(p.step).target || describe(p.step).tool : "";
    const lastClip = rows[i].at(-1);
    if (lastClip && lastClip.end === at && !text) { lastClip.end = at += 0.3; continue; }
    if (p.kind === "thought") continue;
    rows[i].push({ from: at, end: (at += text ? 1.5 : 0.8), text });
  }
  const box = h("div", { class: "lanes" }, ms.map((x, i) => {
    const track = h("span", { class: "track" }, rows[i].map((c) => h("i", { class: "clip " + (colours[i] ?? "r0"), title: c.text, style: { left: c.from * w + "px", width: (c.end - c.from) * w - 3 + "px" } }, c.text)));
    return h("div", { class: "lane" }, h("span", { class: "knob " + (colours[i] ?? "r0"), title: x.name || modelName(x) }), track);
  }));
  const e = h("div", { class: "screen team", "aria-hidden": "true" }, box);
  requestAnimationFrame(() => { for (const t of e.querySelectorAll(".track")) t.scrollLeft = 1e6; });
  return e;
}
document.addEventListener("scroll", (e) => { // the lanes move together
  if (e.target.classList?.contains("track")) for (const t of e.target.closest(".lanes").querySelectorAll(".track")) if (t !== e.target) t.scrollLeft = e.target.scrollLeft;
}, true);

// ---- when an answer did not end well

function failure(m, last) {
  const f = m.failure, who = members()[0] ?? {}, service = names[who.provider] ?? "";
  const detail = f.detail ? h("details", { class: "all" }, h("summary", {}, say("chat.details")), h("p", { class: "facts" }, f.detail)) : null;
  const block = (picture, name, one, two, text, ...buttons) => h("section", { class: "failure" }, last ? screen(name, 150, picture) : null,
    h("h2", {}, one, h("br"), h("span", { class: "two" }, two)), text ? h("p", { class: "quiet" }, text) : null, detail, last ? h("div", { class: "column" }, buttons) : null);
  const again = button(say("error.resume"), "main big", () => send(say("error.resume")));
  const other = button(say("error.otherModel"), "key big", () => go("who"));
  if (f.problem === "limit_reached") {
    const at = resetOf(who.provider), text = at && clock(at);
    const next = another(who);
    return block(text ? pictures.clock(text) : pictures.half(), say("error.limit1"), say("error.limit1"), text ? say("error.limit2", { time: text }) : say("error.limitPlain"), say("error.limitDetail", { service }),
      next ? button(say("error.continueWith", { model: next.name }), "main big", () => run(async () => { await choose([next.member]); await send(say("error.resume")); })) : other,
      text ? button(say("error.remind", { time: text }), "key big", (e) => run(async () => { await call("app.remind", { at: Math.floor(at / 1000), text: service + ": " + say("bar.done") }); e.target.disabled = true; })) : null);
  }
  if (f.problem === "signed_out" || f.problem === "not_installed") {
    return block(pictures.torn(), say("error.signin1", { service }), say("error.signin1", { service }), say(f.problem === "signed_out" ? "error.signin2" : "error.not_installed"), say("error.signinDetail"),
      button(say("error.replug"), "main big", () => { S.tab = "models"; go("settings"); }), other);
  }
  return block(f.problem === "studio_unavailable" ? pictures.torn() : pictures.half(), say("error.cut1"), say("error.cut1"), say("error.cut2"), has("error." + f.problem) ? say("error." + f.problem) : "", again, other);
}
function resetOf(provider) {
  const l = (S.limits[provider] ?? []).filter((x) => x.resetsAt).sort((a, b) => b.usedPercent - a.usedPercent)[0];
  return l && l.resetsAt * 1000 > Date.now() ? new Date(l.resetsAt * 1000) : null;
}
function another(now) {
  for (const [id, list] of Object.entries(S.models)) {
    if (id === now.provider || !list?.length || !S.status[id]?.signedIn) continue;
    const m = list.find((x) => x.default) ?? list[0];
    return { name: m.name, member: { id: "main", name: "", provider: id, model: m.id, effort: m.defaultEffort ?? "" } };
  }
  return null;
}

/** Changes who answers, here and in new conversations. */
export async function choose(list, mode = S.settings.mode) {
  await change({ current: list, mode });
  if (S.chat) {
    await call("chat.configure", { id: S.chat.id, members: list, mode });
    S.chat.members = list;
    S.chat.mode = mode;
  }
}

// ---- the text field

let draft = "", images = [];

export async function send(text, pictures = []) {
  if (!members().length) { S.tab = "models"; go("settings"); note(say("error.no_model")); return false; }
  if (!S.chat) S.chat = await call("chat.create", { project: S.project?.name ?? "" });
  if (S.view !== "chat") go("chat");
  await call(S.busy ? "chat.steer" : "chat.send", { id: S.chat.id, text, images: pictures });
  return true;
}

function compose() {
  const area = h("textarea", { rows: 1, "aria-label": say("input.idle"), placeholder: say(S.busy ? "input.working" : "input.idle"), value: draft, maxLength: 20000 });
  const thumbs = h("div", { class: "thumbs" });
  const act = h("button", { type: "submit", class: "send" });
  const grow = () => { area.style.height = "34px"; area.style.height = Math.min(150, Math.max(34, area.scrollHeight)) + "px"; };
  const refresh = () => {
    const pausing = S.busy && !area.value.trim() && !images.length, name = say(pausing ? "input.pause" : "input.send");
    act.replaceChildren(icon(pausing ? "pause" : "up", 22));
    act.title = name; act.setAttribute("aria-label", name);
    act.dataset.pause = pausing ? "yes" : "";
    area.placeholder = say(S.busy ? "input.working" : "input.idle");
    thumbs.replaceChildren(...images.map((x, i) => h("span", {}, h("img", { src: "data:" + x.type + ";base64," + x.data, alt: say("chat.image") }), iconButton("cross", say("chat.removeImage"), () => { images.splice(i, 1); refresh(); }, "mini"))));
  };
  const add = async (files) => {
    for (const f of files) {
      if (!/^image\/(png|jpeg|webp|gif)$/.test(f.type) || f.size > 8 << 20 || images.length >= 6) continue;
      const b = new Uint8Array(await f.arrayBuffer());
      let s = "";
      for (let i = 0; i < b.length; i += 32768) s += String.fromCharCode(...b.subarray(i, i + 32768));
      images.push({ type: f.type, data: btoa(s) });
    }
    refresh();
  };
  const who = members(), label = !who.length ? say("who.title") : who.length > 1 ? say("team.label", { n: who.length }) : modelName(who[0]);
  const form = h("form", { class: "compose card", onsubmit: (e) => {
    e.preventDefault();
    if (act.dataset.pause) { run(() => call("chat.stop", { id: S.chat.id })); return; }
    const text = area.value.trim(), pics = images;
    if (!text && !pics.length) return;
    area.value = draft = ""; images = [];
    grow(); refresh();
    run(async () => {
      let ok = false;
      try { ok = await send(text, pics.map((x) => x.data)); } finally {
        if (!ok) { draft = text; images = pics; if (area.isConnected) { area.value = text; grow(); refresh(); } } // nothing the user wrote is lost
      }
    });
  } }, thumbs, area, h("div", { class: "under" },
    h("button", { type: "button", class: "model", onclick: () => go("who") }, label, icon("down", 16)), h("span", { class: "grow" }), act));
  area.addEventListener("input", () => { draft = area.value; grow(); refresh(); });
  area.addEventListener("keydown", (e) => { if (e.key === "Enter" && !e.shiftKey && !e.isComposing) { e.preventDefault(); form.requestSubmit(); } });
  area.addEventListener("paste", (e) => { if (e.clipboardData.files.length) { e.preventDefault(); add(e.clipboardData.files); } });
  form.addEventListener("dragover", (e) => e.preventDefault());
  form.addEventListener("drop", (e) => { e.preventDefault(); add(e.dataTransfer.files); });
  form.refresh = refresh;
  refresh();
  requestAnimationFrame(grow);
  return form;
}

// ---- the view

function home() {
  if (S.open === false && !S.project) {
    return h("div", { class: "view" }, header(), screen(say("error.closed1"), 270, pictures.flat(), { cls: "wide" }),
      h("main", { class: "words" }, h("h1", {}, say("error.closed1"), h("br"), h("span", { class: "two" }, say("error.closed2"))), h("p", { class: "quiet" }, say("error.closedDetail"))),
      h("div", { class: "column foot" }, button(say("error.openFl"), "main big", () => run(() => call("studio.open", { restart: false }))), button(say("error.seeChats"), "key big", () => go("chats"))));
  }
  if (S.unseen && !S.project) {
    const why = S.unseen === "stale" ? "error.stale" : "error.unseen";
    return h("div", { class: "view" }, header(), screen(say(why + "1"), 270, pictures.unseen(), { cls: "wide" }),
      h("main", { class: "words" }, h("h1", {}, say(why + "1"), h("br"), h("span", { class: "two" }, say(why + "2"))), h("p", { class: "quiet" }, say(why + "Detail"))),
      h("div", { class: "column foot" }, button(say("setup.reopen"), "main big", () => run(() => call("studio.open", { restart: true }))), button(say("setup.lookAgain"), "key big", () => run(async () => { await S.retry(); if (!S.project) note(say("status.silent")); }))));
  }
  const idea = (n) => h("button", { type: "button", class: "idea", onclick: () => run(() => send(say("home.idea" + n))) }, say("home.idea" + n), icon("next", 16));
  return h("div", { class: "view" }, header(),
    S.project ? screen(studioLine(), 270, (...a) => pictures.tempo(S.project?.tempo ?? 120)(...a), { cls: "wide shrink" }) : screen(studioLine(), 270, pictures.wave(false), { cls: "wide shrink" }),
    h("h1", { class: "hello" }, say("home.title1"), h("br"), h("span", { class: "two" }, say("home.title2"))),
    h("div", { class: "ideas" }, idea(1), idea(2), idea(3)), compose());
}

let log, form;
view("chat", () => {
  kept.clear();
  if (!S.chat?.messages.length) { const e = home(); form = e.querySelector("form"); log = null; return e; }
  log = h("main", { class: "log" });
  form = compose();
  const ms = S.chat.messages;
  ms.forEach((m, i) => log.append(turn(m, i >= ms.length - 1)));
  requestAnimationFrame(toLast);
  return h("div", { class: "view" }, header(), display(), log, form);
});
function turn(m, last) {
  if (m.role === "user") {
    const pics = (m.images ?? []).map((name) => {
      const i = h("img", { alt: say("chat.image") });
      call("chat.image", { id: S.chat.id, name }).then((src) => { i.src = src; }, () => i.remove());
      return i;
    });
    return h("div", { class: "asked", id: "m" + m.id }, pics.length ? h("div", { class: "thumbs" }, pics) : null, m.text ? h(m.text.length > 160 ? "p" : "h2", {}, m.text) : null);
  }
  const e = answer(m, last);
  e.id = "m" + m.id;
  return e;
}
function toLast() {
  const asked = log?.querySelectorAll(".asked"), e = asked?.[asked.length - 1];
  if (e) log.scrollTop = e.offsetTop - log.offsetTop - 4;
}
function redrawLast() {
  if (!log) return;
  const m = S.chat.messages.at(-1), old = document.getElementById("m" + m.id);
  if (!old) return;
  // Stay at the bottom only if the user is there: they may be reading above.
  const low = log.scrollHeight - log.scrollTop - log.clientHeight < 60;
  const held = document.activeElement?.closest?.("#m" + m.id) ? document.activeElement : null;
  old.replaceWith(turn(m, true));
  if (held && held.isConnected) held.focus();
  if (low) log.scrollTop = log.scrollHeight;
}
let queued = false;
function soon() {
  if (queued) return;
  queued = true;
  requestAnimationFrame(() => { queued = false; redrawLast(); });
}

const watchers = [];
/** f runs after every change of the conversation. */
export const onChat = (f) => watchers.push(f);

on("chat", (u) => {
  if (u.type === "limits" && u.event?.limits) S.limits[u.provider] = u.event.limits;
  if (u.conversation === opening?.id) opening.events.push(u);
  if (u.conversation === S.chat?.id) apply(u);
});
/** Fits one event into the open chat, unless the copy that was read has it already. */
function apply(u) {
  if (u.seq) { if (u.seq <= (S.chat.seq ?? 0)) return; S.chat.seq = u.seq; }
  const ms = S.chat.messages, m = ms.find((x) => x.id === u.messageId);
  if (u.type === "end" || u.unsaved) S.chat.unsaved = !!u.unsaved;
  if (u.type === "message") {
    ms.push({ parts: [], ...u.message });
    if (u.message.role === "assistant") ms.at(-1).parts ??= [];
    S.sides = null; // new changes are coming
    if (u.message.role === "assistant") {
      S.busy = true;
      if (S.view === "chat" && S.shape === "panel") {
        const writing = document.activeElement?.tagName === "TEXTAREA";
        go();
        if (writing) form.querySelector("textarea").focus();
      }
    }
  } else if (u.type === "part" && m) {
    m.parts[u.index] = u.part;
    if (u.part.step?.run) S.run = u.part.step.run;
    if (u.part.step?.state !== "waiting") kept.delete(u.part.step?.id);
    soon();
  } else if (u.type === "delta" && m?.parts[u.index]) {
    m.parts[u.index].text = (m.parts[u.index].text ?? "") + u.text;
    soon();
  } else if (u.type === "end") {
    S.busy = false;
    const i = ms.findIndex((x) => x.id === u.message?.id);
    if (i >= 0) ms[i] = u.message;
    if (!S.chat.title) S.chat.title = ms[0]?.text?.slice(0, 60);
    form?.refresh?.();
    if (u.message?.failure) reasons();
    soon();
    const chat = S.chat;
    sync().then(() => { if (S.chat === chat && !S.busy && S.sides) { compared = null; soon(); } });
    refreshOverview();
  }
  for (const f of watchers) f(u);
}
