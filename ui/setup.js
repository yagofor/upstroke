// The first run: one button, one account, ready.
import { call, on } from "./client.js";
import { h, say, names, button, icon, iconButton, segments, language, languages } from "./dom.js";
import { screen, pictures } from "./screen.js";
import { S, view, go, run, change, shape, problem, look } from "./state.js";
import { connect } from "./settings.js";

const LOOPMIDI = "https://www.tobias-erichsen.de/software/loopmidi.html";
let step = "start", part = 0, goal = 0, error = null, service = "", restart = false, shown = false;
const done = { find: "", connect: "", introduce: "" }; // step → what came out of it
let state = {}; // step → "running", "done", "failed"

const picture = () => {
  part += (goal - part) * 0.06;
  return { part: step === "start" || step === "account" || step === "ready" ? 1 : part, state: error ? "failed" : step === "working" || step === "service" ? "running" : "" };
};
const show = (s) => { step = s; if (S.view === "setup") go(); };

on("setup", (e) => {
  state[e.step] = e.state;
  if (e.state === "done") done[e.step] = e.detail ?? "";
  goal = { find: 0.1, connect: 0.3, introduce: 0.8 }[e.step] + (e.state === "done" ? 0.18 : 0);
  if (step === "working") show(step);
});

async function begin() {
  const loopmidi = shown || error?.code === "loopmidi_restart_needed"; // the user has just read about this way around, or is on it
  error = null; shown = false; state = {}; part = goal = 0;
  show("working");
  try {
    const r = await call("studio.prepare", { loopmidi });
    restart = (r?.problems ?? []).some((p) => ["fl_studio_restart_needed", "fl_midi_input_off", "bridge_not_answering"].includes(p));
    goal = 1;
    await Promise.all(S.info.providers.map((id) => look(id).catch(() => ({}))));
    const next = usable() ? "ready" : "account";
    setTimeout(() => show(next), 700);
  } catch (e) {
    error = { ...e, at: e.code === "midi_port_missing" ? "connect" : Object.keys(state).find((k) => state[k] === "failed") };
    show("working");
  }
}
// The chosen models can answer: each account is connected and has its model.
const usable = () => S.settings.current.length > 0 && S.settings.current.every((m) => S.status[m.provider]?.signedIn && S.models[m.provider]?.some((x) => x.id === m.model));

async function pick(id) {
  service = id; error = null; part = 0; goal = 0.4;
  show("service");
  try {
    await connect(id, (now) => { if (step === "service") { goal = now === "waiting" ? 0.6 : now === "done" ? 1 : goal; show("service"); } });
    await look(id, true);
    if (!usable()) { // nothing chosen yet, or something from before that is not there any more
      const all = S.models[id] ?? [], m = all.find((x) => x.default) ?? all[0];
      if (!m) throw { code: "no_models" };
      await change({ current: [{ id: "main", name: "", provider: id, model: m.id, effort: m.defaultEffort ?? "" }] });
    }
    setTimeout(() => show("ready"), 700);
  } catch (e) {
    if (step !== "service") return;
    if (e?.code === "interrupted") { show("account"); return; }
    error = e;
    show("service");
  }
}
const finish = (f) => run(async () => {
  await change({ ready: true });
  S.view = "chat";
  await shape("panel");
  if (f) await f();
});

const row = (name, st, text) => h("li", { class: st ?? "" }, h("i", { class: "ring" }, icon("check", 16)), h("span", {}, h("strong", {}, name), h("small", {}, text)));

function content() {
  if (step === "start") {
    return [segments(say("general.language"), languages, language(), (v) => run(async () => { await change({ language: v }); go(); }), "short"),
      h("h1", {}, say("setup.title")), h("p", { class: "quiet" }, say("setup.detail")),
      h("p", { class: "small quiet push" }, say("setup.permissionAhead")),
      h("div", { class: "buttons" }, button(say("setup.go"), "main big", begin), h("span", { class: "quiet" }, say("setup.free")))];
  }
  if (step === "working" && error) {
    const none = ["fl_studio_not_found", "fl_user_data_not_found"].includes(error.code), declined = error.code === "permission_declined", midi = error.at === "connect" && error.code !== "loopmidi_restart_needed";
    const text = none ? ["setup.noFl", "setup.noFlDetail"] : declined ? ["setup.declined", "setup.declinedDetail"] : midi ? ["setup.failed", "setup.failedDetail"] : ["setup.failedOther", ""];
    const facts = midi && !none && !declined;
    return [h("h1", {}, say(text[0])),
      facts && shown ? [h("p", { class: "quiet facts" }, [error.code, error.detail].filter(Boolean).join(": ")), h("p", { class: "quiet" }, say("setup.fallback"), " ", h("a", { href: "#", title: LOOPMIDI, onclick: (e) => { e.preventDefault(); run(() => call("app.openLink", { url: LOOPMIDI })); } }, say("setup.manual")))]
        : h("p", { class: "quiet" }, text[1] ? say(text[1]) : problem(error)),
      h("div", { class: "buttons push" }, button(say(none ? "setup.lookAgain" : "error.retry"), "main big", begin),
        facts ? button(say(shown ? "setup.hideDetail" : "setup.showDetail"), "plain", () => { shown = !shown; show(step); })
          : declined ? button(say("setup.later"), "plain", () => { error = null; show("account"); }) : null)];
  }
  if (step === "working") {
    const s = state, w = (k) => (s[k] === "done" ? "done" : s[k] === "running" ? "running" : "");
    return [h("h1", {}, say("setup.running")), h("ul", { class: "progress" },
      row(say("setup.find"), w("find"), s.find === "done" ? (done.find ? say("setup.findDone", { version: done.find }) : say("setup.serviceDone")) : say("setup.findRunning")),
      row(say("setup.connect"), w("connect"), s.connect === "done" ? say(done.connect === "ready" ? "setup.connectReady" : "setup.connectDone") : say(s.connect ? "setup.connectRunning" : "setup.connectWaiting")),
      row(say("setup.introduce"), w("introduce"), say(s.introduce === "done" ? "setup.introduceDone" : s.introduce ? "setup.introduceRunning" : "setup.introduceWaiting"))),
    h("p", { class: "quiet push" }, s.connect === "running" ? say("setup.permission") : "")];
  }
  if (step === "account") {
    const from = { antigravity: "Google", codex: "ChatGPT", claude: "Claude" };
    return [h("h1", {}, say("setup.account")), h("p", { class: "quiet" }, say("setup.accountDetail")),
      h("div", { class: "services" }, S.info.providers.map((id, i) => h("button", { type: "button", class: "key", onclick: () => pick(id) }, h("i", { class: "colour c" + i }), h("span", { class: "grow" }, names[id]), h("small", {}, from[id])))),
      h("div", { class: "buttons push" }, button(say("setup.skip"), "plain", () => show("ready")))];
  }
  if (step === "service") {
    const s = S.status[service] ?? {}, name = names[service];
    if (error) return [h("h1", {}, say("setup.failedOther")), h("p", { class: "quiet" }, problem(error)), h("div", { class: "buttons push" }, button(say("error.retry"), "main big", () => pick(service)), button(say("setup.signinCancel"), "plain", () => { error = null; show("account"); }))];
    return [h("h1", {}, say("setup.preparing", { service: name })), h("ul", { class: "progress" },
      row(name, s.installed ? "done" : "running", say(s.installed ? "setup.serviceDone" : "setup.serviceRunning")),
      row(say("setup.signin"), s.signedIn ? "done" : s.installed ? "running" : "", say(s.signedIn ? "setup.signinDone" : s.installed ? "setup.signinRunning" : "setup.signinWaiting"))),
    s.installed && !s.signedIn ? h("p", { class: "quiet" }, say("setup.signinOpen")) : null,
    h("div", { class: "buttons push" }, s.installed && !s.signedIn ? button(say("setup.signinCancel"), "plain", () => { call("provider.cancelSignIn", { id: service }); show("account"); }) : null)];
  }
  return restart
    ? [h("h1", {}, say("setup.ready")), h("p", { class: "quiet" }, say("setup.restart")), h("div", { class: "buttons push" }, button(say("setup.reopen"), "main big", () => finish(() => call("studio.open", { restart: true }))), button(say("error.later"), "plain", () => finish()))]
    : [h("h1", {}, say("setup.ready")), h("p", { class: "quiet" }, say("setup.readyDetail")), h("div", { class: "buttons push" }, S.open ? button(say("setup.start"), "main big", () => finish()) : button(say("error.openFl"), "main big", () => finish(() => call("studio.open", { restart: false }))))];
}

view("setup", () => h("div", { class: "view setup", "data-drag": "" }, screen(say("setup.title"), 420, pictures.setup(picture)), h("div", { class: "side", "aria-live": "polite" }, content()), iconButton("cross", say("nav.close"), () => call("app.hide"))));
