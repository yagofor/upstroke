// Who works: one model, or a team of three.
import { h, svg, say, has, parts, names, button, iconButton, icon } from "./dom.js";
import { S, view, go, run, look, members, change } from "./state.js";
import { choose, fresh } from "./chat.js";

export function backHeader(title, to = "chat") {
  return h("header", { class: "top back", "data-drag": "" }, iconButton("back", say("nav.back"), () => go(to), "round"), h("h1", {}, title));
}

const effortWord = (e) => (has("effort." + e) ? say("effort." + e) : e);
const effortDetail = (e) => say({ none: "effort.lowDetail", minimal: "effort.lowDetail", low: "effort.lowDetail", medium: "effort.mediumDetail", high: "effort.highDetail" }[e] ?? "effort.maxDetail");

/** Every model of every connected account. */
export function allModels() {
  return S.info.providers.flatMap((id) => (S.status[id]?.signedIn ? S.models[id] ?? [] : []).map((m) => ({ ...m, provider: id })));
}

let part = "model", team = null, role = 0, loading = false;

export async function loadModels(done) {
  if (loading) return;
  loading = true;
  await Promise.all(S.info.providers.map((id) => look(id).catch(() => {})));
  loading = false;
  done?.();
}

function tabs(now) {
  const t = (id, text) => h("button", { type: "button", "aria-pressed": String(now === id), onclick: () => go(id) }, text);
  return h("div", { class: "groove spaced", role: "group", "aria-label": say("who.title") }, t("who", say("who.one")), t("team", say("who.team")));
}

function waiting(list) {
  if (list.length) return null;
  return loading ? h("p", { class: "empty quiet" }, say("who.loading"))
    : h("div", { class: "empty" }, h("p", { class: "quiet" }, say("who.none")), button(say("connect.plug"), "main big", () => { S.tab = "models"; go("settings"); }));
}

view("who", () => {
  if (!allModels().length || S.info.providers.some((id) => !S.status[id])) loadModels(() => S.view === "who" && go());
  const list = allModels(), mode = S.chat?.mode ?? S.settings.mode;
  const none = waiting(list);
  if (none) return h("div", { class: "view" }, backHeader(say("who.title")), tabs("who"), none);
  const mine = members()[0], model = list.find((m) => m.provider === mine?.provider && m.id === mine?.model) ?? list.find((m) => m.default) ?? list[0];
  const efforts = model.efforts ?? [], effort = efforts.includes(mine?.effort) ? mine.effort : model.defaultEffort ?? efforts[0] ?? "";
  if (part === "effort" && !efforts.length) part = "model";
  const single = (m, e) => run(async () => { await choose([{ id: "main", name: "", provider: m.provider, model: m.id, effort: e ?? "" }], mode); go(); });
  const word = (id, text) => h("button", { type: "button", class: "word", "aria-pressed": String(part === id), onclick: () => { part = id; go(); } }, text);
  const modes = [["ask", "mode.ask"], ["auto", "mode.free"], ["view", "mode.look"]];
  const fill = { "{model}": () => word("model", model.name), "{effort}": () => word("effort", effortWord(effort)), "{mode}": () => word("mode", say(modes.find((m) => m[0] === mode)[1])) };
  const sentence = h("p", { class: "sentence" }, parts(efforts.length ? "who.sentence" : "who.sentencePlain").map((x) => (fill[x] ? fill[x]() : x)));
  let choice;
  if (part === "effort") choice = knob(efforts, efforts.indexOf(effort), (i) => single(model, efforts[i]));
  else if (part === "mode") choice = wheel(modes.map(([, k]) => [say(k), say(k + "Detail")]), modes.findIndex((m) => m[0] === mode), (i) => run(async () => { await choose(members().length ? members() : S.settings.current, modes[i][0]); go(); }));
  else choice = wheel(list.map((m) => [m.name, names[m.provider]]), list.indexOf(model), (i) => single(list[i], list[i].defaultEffort));
  return h("div", { class: "view" }, backHeader(say("who.title")), tabs("who"), sentence, h("div", { class: "screen dial" }, choice), h("p", { class: "small quiet" }, say("who.source")));
});

/** A list that turns like a wheel: click, scroll or use the arrow keys. */
function wheel(items, at, pick) {
  const box = h("div", { class: "wheel", role: "listbox", tabindex: "0" }, h("i", { class: "window" }));
  for (let j = at - 2; j <= at + 2; j++) {
    const o = items[j], far = Math.abs(j - at);
    box.append(o ? h("button", { type: "button", class: "far" + far, role: "option", tabindex: "-1", "aria-selected": String(!far), onclick: () => far && pick(j) }, h("span", {}, o[0]), h("small", {}, o[1])) : h("span", { class: "gap" }));
  }
  const move = (d) => { if (items[at + d]) pick(at + d); };
  let sum = 0;
  box.addEventListener("wheel", (e) => { e.preventDefault(); sum += e.deltaY; if (Math.abs(sum) >= 60) { move(Math.sign(sum)); sum = 0; } }, { passive: false });
  box.addEventListener("keydown", (e) => { const d = { ArrowDown: 1, ArrowUp: -1 }[e.key]; if (d) { e.preventDefault(); move(d); } });
  requestAnimationFrame(() => box.focus({ preventScroll: true }));
  return box;
}

function knob(efforts, at, pick) {
  const n = efforts.length, angle = (i) => (n > 1 ? -135 + (i * 270) / (n - 1) : 0);
  const point = (a) => `${(125 + 112 * Math.sin((a * Math.PI) / 180)).toFixed(1)} ${(125 - 112 * Math.cos((a * Math.PI) / 180)).toFixed(1)}`;
  const face = svg('<svg aria-hidden="true" width="250" height="250" viewBox="0 0 250 250"><defs><radialGradient id="metal" cx=".35" cy=".22" r=".95"><stop offset="0" stop-color="#4c5058"/><stop offset=".6" stop-color="#24262b"/><stop offset="1" stop-color="#141518"/></radialGradient></defs><circle cx="125" cy="125" r="112" fill="none" stroke="#3a3d44" stroke-width="10" stroke-dasharray="2 9.7"/><path class="arc" fill="none" stroke-width="10" stroke-dasharray="2 9.7"/><circle cx="125" cy="132" r="88" fill="#000"/><circle cx="125" cy="125" r="88" fill="url(#metal)"/><circle cx="125" cy="125" r="87" fill="none" stroke="#fff" stroke-opacity=".1"/><path class="hand" d="M125 48v26" stroke-width="8" stroke-linecap="round"/></svg>');
  const text = h("p", { class: "quiet", "aria-live": "polite" });
  const place = (i) => {
    const a = angle(i);
    face.querySelector(".arc").setAttribute("d", i ? `M${point(-135)}A112 112 0 ${a + 135 > 180 ? 1 : 0} 1 ${point(a)}` : "M0 0");
    face.querySelector(".hand").setAttribute("transform", `rotate(${a} 125 125)`);
    text.textContent = effortWord(efforts[i]) + ". " + effortDetail(efforts[i]);
  };
  place(at);
  return h("div", { class: "knob-box" }, h("span", {}, face, h("input", { type: "range", min: 0, max: n - 1, step: 1, value: at, "aria-label": say("who.effortLabel"), oninput: (e) => place(Number(e.target.value)), onchange: (e) => pick(Number(e.target.value)) })), text);
}

// ---- the team

const art = [
  '<svg aria-hidden="true" viewBox="0 0 100 100"><defs><radialGradient id="t0" cx=".35" cy=".25" r=".9"><stop offset="0" stop-color="#8fabff"/><stop offset=".5" stop-color="#4f7dff"/><stop offset="1" stop-color="#2146b8"/></radialGradient></defs><ellipse cx="50" cy="88" rx="36" ry="8" opacity=".5"/><circle cx="50" cy="48" r="40" fill="#1b3fa6"/><circle cx="50" cy="48" r="38" fill="none" stroke="#3560dd" stroke-width="5" stroke-dasharray="3 3.6"/><circle cx="50" cy="45" r="32" fill="url(#t0)"/><path d="M50 18v16" stroke="#fff" stroke-width="5" stroke-linecap="round" transform="rotate(38 50 45)"/></svg>',
  '<svg aria-hidden="true" viewBox="0 0 100 100"><defs><linearGradient id="t1" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#ffe89a"/><stop offset=".45" stop-color="#ffd24a"/><stop offset=".55" stop-color="#e5ad17"/><stop offset="1" stop-color="#ffcf3d"/></linearGradient></defs><ellipse cx="50" cy="90" rx="30" ry="7" opacity=".5"/><rect x="46" y="0" width="8" height="98" rx="4"/><rect x="22" y="12" width="56" height="74" rx="10" fill="#a87c08"/><rect x="22" y="9" width="56" height="74" rx="10" fill="url(#t1)"/><path d="M30 22h40M30 30h40M30 62h40M30 70h40" stroke="#b98a0d" stroke-width="2.5" stroke-linecap="round"/><path d="M24 46h52" stroke="#2b2003" stroke-width="4"/></svg>',
  '<svg aria-hidden="true" viewBox="0 0 100 100"><defs><radialGradient id="t2" cx=".4" cy=".3" r=".8"><stop offset="0" stop-color="#5b5e66"/><stop offset="1" stop-color="#15161a"/></radialGradient><linearGradient id="t3" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#ffc4da"/><stop offset="1" stop-color="#f27fae"/></linearGradient></defs><ellipse cx="50" cy="92" rx="34" ry="6" opacity=".5"/><rect x="16" y="7" width="68" height="84" rx="16" fill="#b34f78"/><rect x="16" y="4" width="68" height="84" rx="16" fill="url(#t3)"/><circle cx="50" cy="24" r="8" fill="url(#t2)"/><circle cx="50" cy="58" r="24" fill="#101114"/><circle cx="50" cy="58" r="20" fill="url(#t2)"/><circle cx="50" cy="57" r="8" fill="#0c0d0f"/><circle cx="47" cy="54" r="2.4" fill="#8d919b"/></svg>',
];
// Written for the models, so always in English.
const roles = [
  { id: "planner", key: "role.planner", lookOnly: true, instructions: "Planner. Break the request into a few concrete steps and hand each to the right teammate. The maker makes every change, one task at a time. After a change that affects the sound, let the listener check it, and send the maker back at most twice. Then tell the user what changed." },
  { id: "maker", key: "role.maker", lookOnly: false, instructions: "Maker. You are the only one who changes the project. Do exactly the step you were given, check that it took effect, and report the old and the new values." },
  { id: "listener", key: "role.listener", lookOnly: true, instructions: "Listener. Check the result with the tools: levels, panning, EQ, notes and what overlaps. Say plainly whether the goal is met, and name the value that is off if it is not. Never claim to have heard audio that no tool measured." },
];

function startTeam(list) {
  const now = members();
  if (now.length === 3 && now.every((m, i) => m.id === roles[i].id)) return now.map((m) => ({ provider: m.provider, model: m.model }));
  const own = S.settings.teams.find((t) => t.id === "main")?.members;
  if (own?.length === 3 && own.every((m) => list.some((x) => x.provider === m.provider && x.id === m.model))) return own.map((m) => ({ provider: m.provider, model: m.model }));
  // A different account for each role if there are several: they see different things.
  const by = [...new Set(list.map((m) => m.provider))].map((p) => { const l = list.filter((m) => m.provider === p); return l.find((m) => m.default) ?? l[0]; });
  return roles.map((_, i) => { const m = by[i % by.length]; return { provider: m.provider, model: m.id }; });
}

view("team", () => {
  if (S.info.providers.some((id) => !S.status[id])) loadModels(() => S.view === "team" && go());
  const list = allModels(), none = waiting(list);
  if (none) return h("div", { class: "view" }, backHeader(say("who.title")), tabs("team"), none);
  if (!team || !team.every((t) => list.some((m) => m.provider === t.provider && m.id === t.model))) team = startTeam(list);
  const r = roles[role], mine = list.find((m) => m.provider === team[role].provider && m.id === team[role].model);
  const fill = { "{role}": () => h("span", { class: "r" + role }, say(r.key)), "{model}": () => h("span", { class: "ink" }, mine.name) };
  return h("div", { class: "view" }, backHeader(say("who.title")), tabs("team"),
    h("div", { class: "screen trio" }, roles.map((x, i) => h("button", { type: "button", class: "r" + i, "aria-pressed": String(i === role), onclick: () => { role = i; go(); } }, svg(art[i]), say(x.key)))),
    h("section", { class: "role", "aria-live": "polite" }, h("h2", {}, parts("role.sentence").map((x) => (fill[x] ? fill[x]() : x))), h("p", { class: "quiet" }, say(r.key + "Detail")),
      h("div", { class: "chips" }, list.map((m) => h("button", { type: "button", class: "chip", title: names[m.provider], "aria-pressed": String(m === mine), onclick: () => { team[role] = { provider: m.provider, model: m.id }; go(); } }, m.name)))),
    h("div", { class: "column foot" }, h("p", { class: "small quiet" }, say("team.note")),
      button(say("team.start"), "main big", () => run(async () => {
        const all = roles.map((x, i) => { const m = list.find((y) => y.provider === team[i].provider && y.id === team[i].model); return { id: x.id, name: x.id, provider: m.provider, model: m.id, effort: m.defaultEffort ?? "", instructions: x.instructions, lookOnly: x.lookOnly }; });
        await change({ teams: [...S.settings.teams.filter((t) => t.id !== "main"), { id: "main", name: say("who.team"), members: all }] });
        await choose(all);
        if (S.chat?.messages.length || S.busy) go("chat"); else fresh();
      }))));
});
