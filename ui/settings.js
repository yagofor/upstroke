// Settings: accounts, instructions, updates, everything else. And the chat list.
import { call, on } from "./client.js";
import { h, svg, say, has, names, button, icon, iconButton, segments, toggle, clock, logo, language, languages } from "./dom.js";
import { screen, pictures } from "./screen.js";
import { S, view, go, run, note, problem, look, change } from "./state.js";
import { backHeader } from "./who.js";
import { openChat, fresh } from "./chat.js";

view("settings", () => {
  const tabs = [["models", "tab.models"], ["rules", "tab.rules"], ["update", "tab.update"], ["general", "tab.general"]];
  const body = { models: accounts, rules, update, general }[S.tab]();
  return h("div", { class: "view" }, backHeader(say("nav.settings")),
    h("nav", { class: "groove tabs", "aria-label": say("nav.settings") }, tabs.map(([id, k]) => h("button", { type: "button", "aria-current": S.tab === id ? "page" : null, "aria-pressed": String(S.tab === id), onclick: () => { S.tab = id; go(); } }, say(k)))),
    h("div", { class: "page " + S.tab }, body));
});
const again = (tab) => { if (S.view === "settings" && S.tab === tab && S.shape === "panel") go(); };

// ---- accounts: a cable for each

const X = [72, 206, 340], cable = ["#7f9eff", "#ffd24a", "#ff9ec4"];
const doing = {}; // provider → "installing" or "waiting"
const pulled = [0, 0, 0]; // how far each plug is in, 0 to 1

function accounts() {
  const ids = S.info.providers;
  for (const id of ids) {
    const limits = () => {
      if (!S.status[id].signedIn || S.limits[id]) return;
      S.limits[id] = []; // asked once
      call("provider.limits", { id }).then((l) => { S.limits[id] = l; again("models"); }, () => {});
    };
    if (S.status[id]) { limits(); continue; }
    S.status[id] = { loading: true };
    look(id, true).catch(() => { S.status[id] = { installed: false }; }).then(() => { limits(); again("models"); });
  }
  const board = svg('<svg class="board" aria-hidden="true" viewBox="0 0 412 250"><defs><linearGradient id="plate" x1="0" y1="0" x2="0" y2="1"><stop class="p1" offset="0"/><stop class="p2" offset="1"/></linearGradient></defs><rect x="1" y="1" width="410" height="104" rx="22" fill="url(#plate)" stroke="#fff" stroke-opacity=".1"/>' +
    X.map((x, i) => `<circle cx="${x}" cy="58" r="21" fill="#2c2f35"/><circle cx="${x}" cy="58" r="21" fill="none" stroke="#fff" stroke-opacity=".18"/><circle cx="${x}" cy="58" r="11"/><circle class="lamp" cx="${x + 36}" cy="34" r="4"/>`).join("") +
    X.map((_, i) => `<path class="wire" fill="none" stroke="#000" stroke-opacity=".5" stroke-width="11" stroke-linecap="round" transform="translate(0 5)"/><path class="wire" fill="none" stroke="${cable[i]}" stroke-width="9" stroke-linecap="round"/>`).join("") +
    X.map((_, i) => `<g class="plug"><rect x="-3.5" y="-20" width="7" height="16" rx="3" fill="#d9dbe0"/><rect x="-10" y="-6" width="20" height="34" rx="7" fill="${cable[i]}"/><path d="M-10 4h20M-10 11h20" stroke="#000" stroke-opacity=".3" stroke-width="2"/></g>`).join("") + "</svg>");
  const place = (i) => {
    const k = pulled[i], y = 178 - 94 * k, a = ((1 - k) * [70, -62, -74][i] * Math.PI) / 180, px = X[i] + (1 - k) * [34, -30, -34][i];
    const ex = px - Math.sin(a) * 26, ey = y + Math.cos(a) * 26;
    board.querySelectorAll(".plug")[i].setAttribute("transform", `translate(${px.toFixed(1)} ${y.toFixed(1)}) rotate(${((a * 180) / Math.PI).toFixed(1)})`);
    const d = `M${ex.toFixed(1)} ${ey.toFixed(1)}C${(ex - Math.sin(a) * 40).toFixed(1)} ${(ey + Math.cos(a) * 40 + 10).toFixed(1)} ${X[i] - 26} 190 ${X[i]} 262`;
    board.querySelectorAll(".wire")[2 * i].setAttribute("d", d);
    board.querySelectorAll(".wire")[2 * i + 1].setAttribute("d", d);
    board.querySelectorAll(".lamp")[i].classList.toggle("lit", k > 0.95);
  };
  ids.forEach((id, i) => {
    place(i);
    const to = S.status[id]?.signedIn ? 1 : 0, from = pulled[i];
    if (to === from) return;
    const began = performance.now(), time = matchMedia("(prefers-reduced-motion: reduce)").matches ? 1 : 650;
    const move = (t) => {
      const p = Math.min(1, Math.max(0, (t - began) / time));
      pulled[i] = from + (to - from) * (1 - (1 - p) ** 3);
      place(i);
      if (p < 1 && board.isConnected) requestAnimationFrame(move); else pulled[i] = to;
    };
    requestAnimationFrame(move);
  });
  const card = (id) => {
    const s = S.status[id] ?? {}, d = doing[id];
    let text, label, act, main = false;
    if (d === "installing") [text, label] = [say("connect.installing"), null];
    else if (d === "waiting") [text, label, act] = [say("connect.waiting"), say("connect.cancel"), () => run(() => call("provider.cancelSignIn", { id }))];
    else if (s.loading) [text, label] = [say("studio.checking"), null];
    else if (s.signedIn) {
      const l = S.limits[id];
      text = l?.length ? say("connect.left", { n: Math.max(0, Math.round(100 - Math.max(...l.map((x) => x.usedPercent)))) }) : s.plan || say("connect.on");
      [label, act] = [say("connect.unplug"), () => run(async () => { try { await call("provider.signOut", { id }); } finally { await look(id, true); go(); } })];
    } else {
      main = true;
      [text, label] = s.installed ? [say("connect.installed"), say("connect.plug")] : [say("connect.missing"), say("connect.install")];
      act = () => run(() => connect(id, () => again("models")));
    }
    return h("section", { class: "card account", "aria-label": names[id] }, h("h3", {}, names[id]), h("p", { class: "quiet", title: s.account ?? "" }, text), label ? button(label, main ? "main" : "key", act) : h("span", { class: "spinner" }));
  };
  return [h("h2", { class: "slogan" }, say("connect.title1"), h("br"), h("span", { class: "two" }, say("connect.title2"))),
    h("div", { class: "cables" }, board, h("div", { class: "cards" }, ids.map(card))),
    h("p", { class: "small quiet" }, say("connect.privacy")), studio()];
}

/** Installs a tool if it is missing, then signs in. draw runs at every step. */
export async function connect(id, draw) {
  try {
    if (!S.status[id]?.installed) {
      doing[id] = "installing"; draw("installing");
      S.status[id] = await call("provider.install", { id });
    }
    if (!S.status[id].signedIn) {
      doing[id] = "waiting"; draw("waiting");
      S.status[id] = await call("provider.signIn", { id });
    }
    delete doing[id];
    await look(id, true);
    if (!S.status[id].signedIn) throw { code: "not_signed_in" };
    if (!S.models[id]?.length) throw { code: "no_models" };
    draw("done");
    call("provider.limits", { id }).then((l) => { S.limits[id] = l; draw("done"); }, () => {});
  } catch (e) {
    delete doing[id];
    await look(id).catch(() => {});
    draw("failed");
    throw e;
  }
}

// ---- FL Studio's own line

let report = null, testing = false;
let around = false; // our own port could not be added, so the next try may use loopMIDI
on("setup", (e) => { if (e.step === "connect") around = e.state === "failed"; });

export function studioState(r) {
  const p = r?.problems ?? [];
  const first = ["fl_studio_not_found", "fl_user_data_not_found", "loopmidi_restart_needed", "midi_port_declined", "midi_slots_full", "folder_not_writable", "fl_studio_running_twice"].find((c) => p.includes(c));
  if (first) return { text: say("studio." + first), fix: first === "fl_studio_running_twice" ? null : "prepare" };
  if (["script_missing", "script_outdated", "midi_port_missing"].some((c) => p.includes(c))) return { text: say("studio.missing"), fix: "prepare" };
  if (["fl_midi_input_off", "bridge_not_answering", "fl_studio_restart_needed"].some((c) => p.includes(c))) return { text: say("studio." + ["fl_midi_input_off", "bridge_not_answering", "fl_studio_restart_needed"].find((c) => p.includes(c))), fix: "restart" };
  if (p.includes("bridge_busy")) return { text: say("studio.bridge_busy"), fix: null };
  if (p.includes("fl_studio_not_running")) return { text: say("status.closed"), fix: "open" };
  return { text: say("studio.ok"), good: true };
}
function studio() {
  const st = report && studioState(report), on = S.project && (!st || st.good);
  const text = testing ? say("studio.checking") : on ? (st ? say("studio.ok") : say("studio.connected", { version: S.project.studio })) : st ? st.text : say(S.silent ? "status.silent" : "status.closed");
  const work = (f) => () => run(async () => { testing = true; again("models"); try { await f(); } finally { testing = false; again("models"); } });
  const test = async () => { report = await call("studio.status"); };
  const acts = { prepare: ["studio.fix", async () => { try { report = await call("studio.prepare", { loopmidi: around }); } catch (e) { if (e.code === "midi_port_missing") around = true; if (e.code === "permission_declined") around = false; throw e; } }], restart: ["studio.restart", async () => { await call("studio.open", { restart: true }); report = null; }], open: ["error.openFl", async () => { await call("studio.open", { restart: false }); report = null; }] };
  const fix = st && acts[st.fix];
  return h("section", { class: "screen studio", "aria-label": "FL Studio" }, h("i", { class: "lamp" + (on ? " lit" : "") }), h("span", { class: "grow", "aria-live": "polite" }, h("strong", {}, "FL Studio"), h("small", {}, text)),
    testing ? h("span", { class: "spinner" }) : fix ? button(say(fix[0]), "main", work(fix[1])) : button(say("connect.test"), "key", work(test)));
}

// ---- instructions, as strips of tape

let here = false, typed = "";
function rules() {
  const name = S.project?.name, only = here && name;
  const text = only ? S.settings.projects?.[name] ?? "" : S.settings.instructions, list = text.split("\n").filter((x) => x.trim());
  const save = (l) => run(async () => { const t = l.join("\n"); await change(only ? { projects: { [name]: t } } : { instructions: t }); go(); document.querySelector(".rule-form input")?.focus(); });
  const input = h("input", { "aria-label": say("rules.placeholder"), placeholder: say("rules.placeholder"), value: typed, maxLength: 400, oninput: (e) => { typed = e.target.value; } });
  return [h("h2", { class: "slogan" }, say("rules.title1"), h("br"), h("span", { class: "two" }, say("rules.title2"))),
    h("ul", { class: "tapes card" }, list.map((x, i) => h("li", { class: "tape t" + (i % 4) }, h("span", {}, x), iconButton("cross", say("rules.remove"), () => save(list.filter((_, k) => k !== i)), "peel")))),
    name ? [segments(say("tab.rules"), [[false, say("rules.everywhere")], [true, say("rules.here", { name })]], !!only, (v) => { here = v; go(); }, "spaced"), only ? h("p", { class: "small quiet spaced" }, say("rules.byName")) : null] : S.project ? h("p", { class: "small quiet spaced" }, say("rules.noName")) : null,
    h("form", { class: "rule-form", onsubmit: (e) => { e.preventDefault(); const t = typed.trim(); if (t) { typed = ""; save([...list, t]); } } }, input, h("button", { type: "submit", class: "main big" }, say("rules.add"))),
    h("p", { class: "small quiet" }, say("rules.privacy"))];
}

// ---- updates

function update() {
  const u = S.update, mb = u.size ? say("update.size", { n: Math.max(1, Math.round(u.size / 1e6)) }) : "";
  const news = u.notes?.[language()]?.[0] ?? u.notes?.en?.[0] ?? "";
  const when = u.checked ? new Date(u.checked) : null;
  const part = u.size ? (u.done ?? 0) / u.size : 0;
  const all = {
    idle: [say(when ? "update.current" : "general.about", { name: S.info.name, version: u.running }), when ? say("update.at", { time: when.toDateString() === new Date().toDateString() ? clock(when) : when.toLocaleDateString(language()) }) : say("update.never"), say("update.again"), "update.check", u.running],
    checking: [say("update.checking"), say("update.ask"), null, null, u.running],
    available: [say("update.available"), [news, mb].filter(Boolean).join(" "), say("update.install"), "update.install", u.version],
    downloading: [say("update.loading"), say("update.loadingDetail"), say("connect.cancel"), "update.cancel", "%" + Math.round(part * 100)],
    installing: [say("update.loading"), say("update.loadingDetail"), null, null, "%100"],
    restart: [say("update.ready"), say("update.readyDetail"), say("update.restart"), "app.restart", u.version],
    failed: [say("error.update1"), say("error.update2", { version: u.running }) + " " + (has("error." + u.error) ? say("error." + u.error) : say("update.failed")), say("error.retry"), u.version ? "update.install" : "update.check", u.running],
    off: [say("general.about", { name: S.info.name, version: u.running }), say("update.off"), null, null, u.running],
  };
  const s = all[u.phase] ?? all.off;
  const phase = { downloading: "loading", installing: "loading", restart: "ready", checking: "checking", failed: "failed" }[u.phase] ?? "";
  const own = S.settings.updates;
  return [screen(s[4], 190, pictures.update(() => ({ text: s[4], phase, part: u.phase === "downloading" ? part : 1 }))),
    h("section", { class: "news", "aria-live": "polite" }, h("h2", {}, s[0]), h("p", { class: "quiet" }, s[1]), u.rolledBack ? h("p", { class: "quiet" }, say("update.rolledBack", { version: u.rolledBack })) : null),
    s[2] ? button(s[2], "main big", () => run(() => call(s[3]))) : null,
    h("div", { class: "rows end" },
      toggle(say("update.auto"), say("update.autoDetail"), own.auto, (v) => run(() => change({ updates: { ...own, auto: v } }))),
      toggle(say("update.beta"), say("update.betaDetail"), own.channel === "test", (v) => run(() => change({ updates: { ...own, channel: v ? "test" : "stable" } }))),
      S.info.canSendReports ? toggle(say("update.reports"), say("update.reportsDetail"), S.settings.diagnostics, (v) => run(() => change({ diagnostics: v }))) : null,
      u.canGoBack ? button(say("update.back"), "plain", () => run(() => call("update.goBack"))) : null,
      h("p", { class: "small quiet" }, say("update.source")))];
}
on("update", (u) => { S.update = u; again("update"); });

// ---- everything else

const FAR = 760, NEAR = 76; // the button's distance from FL Studio's right edge
function general() {
  const s = S.settings, light = document.body.classList.contains("lv");
  const b = s.button, top = b.corner === "tr" && b.y <= 14, p = top ? Math.max(0, Math.min(100, ((FAR - b.x) / (FAR - NEAR)) * 100)) : 100;
  const where = (v, t) => say(!t ? "general.placeOwn" : v > 97 ? "general.place" : v < 12 ? "general.placeBar" : "general.placeOwn");
  const text = h("small", {}, where(p, top)), mark = h("span", { class: "mark" }, logo(22));
  const put = (v) => { mark.style.left = `calc(172px + ${v / 100} * (100% - 278px))`; };
  put(p);
  return [screen(say(light ? "general.light" : "general.dark"), 140, pictures.sky(light)),
    segments(say("general.theme"), [["dark", say("general.dark")], ["light", say("general.light")], ["", say("general.system")]], s.theme, (v) => run(async () => { await change({ theme: v }); go(); }), "under-screen"),
    h("div", { class: "rows" },
      h("div", { class: "line" }, h("strong", { class: "grow" }, say("general.language")), segments(say("general.language"), languages, language(), (v) => run(async () => { await change({ language: v }); go(); }), "short")),
      h("div", { class: "place" }, h("p", {}, h("strong", {}, say("general.icon")), " ", text),
        h("span", { class: "bar-picture" }, h("i", { class: "menu" }), svg('<svg aria-hidden="true" width="60" height="46" viewBox="0 0 60 46" fill="none" stroke="#9a9da3" stroke-width="1.6"><path d="M6 26h9M25 18h9v9h-9zM45 18l9 9M54 18l-9 9"/></svg>'), mark,
          h("input", { type: "range", min: 0, max: 100, value: p, "aria-label": say("general.icon"), oninput: (e) => { put(Number(e.target.value)); text.textContent = where(Number(e.target.value), true); },
            onchange: (e) => run(() => change({ button: { corner: "tr", x: Math.round(FAR - (Number(e.target.value) / 100) * (FAR - NEAR)), y: 10 } })) }))),
      h("div", { class: "line" }, h("strong", { class: "grow" }, say("general.shortcut")), h("span", { class: "keys" }, ["Ctrl", "Alt", "U"].map((k) => h("kbd", {}, k)))),
      toggle(say("general.startup"), say("general.startupDetail"), s.autostart, (v) => run(() => change({ autostart: v }))),
      toggle(say("general.notify"), say("general.notifyDetail"), s.notify, (v) => run(() => change({ notify: v }))),
      toggle(say("general.web"), say("general.webDetail"), s.web, (v) => run(() => change({ web: v }))),
      h("div", { class: "switch-row" }, h("span", { class: "grow" }, h("strong", {}, say("general.report")), h("small", {}, say("general.reportDetail"))), button(say("general.reportCopy"), "key", () => run(async () => { await call("report.copy"); note(say("general.reportCopied")); })))),
    h("div", { class: "about" }, h("span", {}, say("general.about", { name: S.info.name, version: S.info.version })), h("span", {}, button(say("general.quit"), "plain", () => call("app.quit")), button(say("general.remove"), "plain", () => run(() => call("app.uninstall")))))];
}

// ---- all chats

let query = "", list = [];
view("chats", () => {
  const box = h("main", { class: "chats" });
  const draw = () => {
    const q = query.trim().toLocaleLowerCase(language()), mine = S.project?.name, groups = new Map();
    for (const c of list) {
      if (q && !(c.title + " " + (c.project ?? "")).toLocaleLowerCase(language()).includes(q)) continue;
      const k = mine && c.project === mine ? say("chats.this", { name: mine }) : mine ? say("chats.other") : c.project || say("chats.noProject");
      groups.set(k, [...(groups.get(k) ?? []), c]);
    }
    const order = [...groups].sort(([a], [b]) => (mine ? (a === say("chats.other")) - (b === say("chats.other")) : 0));
    box.replaceChildren(...order.flatMap(([k, l]) => [h("h2", {}, k), ...l.map(row)]), groups.size ? "" : h("p", { class: "quiet", "aria-live": "polite" }, say(list.length ? "chats.none" : "chats.empty")));
  };
  const row = (c) => {
    const d = new Date(c.updated), days = Math.round((new Date().setHours(0, 0, 0, 0) - new Date(d).setHours(0, 0, 0, 0)) / 864e5);
    const when = days <= 0 ? say("chats.today") + " " + clock(d) : days === 1 ? say("chats.yesterday") : d.toLocaleDateString(language(), { day: "numeric", month: "long" });
    const foreign = c.project && c.project !== S.project?.name ? c.project : "";
    const del = h("button", { type: "button", class: "plain delete", onclick: () => {
      if (!del.dataset.sure) { del.dataset.sure = "yes"; del.textContent = say("chats.sure"); setTimeout(() => { delete del.dataset.sure; del.textContent = say("chats.delete"); }, 3000); return; }
      run(async () => { await call("chat.delete", { id: c.id }); if (S.chat?.id === c.id) { S.chat = null; S.busy = false; } list = list.filter((x) => x !== c); draw(); });
    } }, say("chats.delete"));
    return h("div", { class: "chat-row" }, h("button", { type: "button", class: "open-chat", onclick: () => run(() => openChat(c.id)) }, dots(c),
      h("span", { class: "grow" }, h("strong", {}, c.title || say("window.untitled")), h("small", {}, [foreign, when, c.changes ? say("change.count", { n: c.changes }) : ""].filter(Boolean).join(", ")))), del);
  };
  run(async () => { list = await call("chat.list"); draw(); });
  draw();
  const top = backHeader(say("nav.chats"));
  top.append(h("span", { class: "grow" }), button(say("chats.new"), "key", fresh));
  return h("div", { class: "view" }, top, h("input", { type: "search", class: "search", "aria-label": say("chats.search"), placeholder: say("chats.search"), value: query, oninput: (e) => { query = e.target.value; draw(); } }), box);
});
/** A small pattern that belongs to this chat alone, so that it is recognized. */
function dots(c) {
  const d = [...c.id.slice(0, 10)].map((x, i) => Array.from({ length: 1 + (parseInt(x, 16) % 6) }, (_, k) => `M${10 + i * 7} ${42 - k * 6}h.01`).join("")).join("");
  const e = svg('<svg aria-hidden="true" width="84" height="48" viewBox="0 0 84 48"><path fill="none" stroke-width="3.6" stroke-linecap="round"/></svg>');
  e.firstElementChild.setAttribute("d", d);
  return h("span", { class: "dots" + (c.busy ? " busy" : "") }, e);
}
