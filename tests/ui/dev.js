// A pretend app for looking at the page without Windows, accounts or FL Studio.
// Used by shots.js only; it is never part of the program.
const english = {
  "Türkçe ve kısa yaz": "Keep it short", "Gamın dışına çıkma, önce sor": "Stay in the scale or ask", "Master’a dokunma": "Don’t touch the master", "Trap ve R&B yapıyorum": "I make trap and R&B",
  "yaz-demo": "summer-demo", "gece-seti": "night-set", "Vokale yer aç, bas da biraz öne çıksın.": "Make room for the vocal, and bring the bass up a little.", "Vokale yer aç": "Make room for the vocal",
  "Synth vokalin üstüne biniyordu. Orayı indirdim, bası açtım.": "The synth was covering the vocal. I lowered that part and turned the bass up.",
  "Synth, vokalin üstüne biniyor. Orayı indirmek istiyorum.": "The synth covers the vocal. I’d like to lower it.",
  "Lead melodisini baştan yaz.": "Rewrite the lead melody.", "Eski melodi nakaratla çakışıyor. Yenisini aynı yere yazacağım.": "The old melody clashes with the chorus. I’ll write a new one in its place.",
  "Bu melodiye bas yaz.": "Write a bassline for this melody.", "Nakarat daha geniş ve dolu duyulsun.": "Make the chorus wider and fuller.",
  "Üç adım: pad’i ikile, genişliği aç, nakarata girerken davulu kes.": "Three steps: double the pad, open the width, cut the drums going into the chorus.",
  "Pad’i bir oktav yukarı kopyaladım. Şimdi genişliği açıyorum.": "I copied the pad an octave up. Now I’m opening the width.", "Sıra bana gelince ses yüksekliğini ölçeceğim.": "On my turn I’ll measure the loudness.",
  "Mixi dinle, sorunları söyle.": "Listen to the mix and find problems.", "Kick ve bas aynı yerde duruyor.": "The kick and the bass sit in the same place.",
  '"Bas"': '"Bass"', '"Vokal"': '"Vocal"', "Eski lead": "Old lead", "Nakaratı büyüt": "Bigger chorus", "Bas melodisi": "Bassline", "Davulları toparla": "Tighten the drums", "Intro fikirleri": "Intro ideas",
};
export function connect(receive) {
  const q = new URLSearchParams(location.search), scene = q.get("scene") ?? "home";
  if (q.get("lang") === "en") { const send = receive; receive = (m) => send(Object.entries(english).reduce((s, [a, b]) => s.replaceAll(a, b), m)); }
  const emit = (event, data) => receive(JSON.stringify({ event, data }));
  const wait = (ms) => new Promise((r) => setTimeout(r, ms));
  const models = {
    antigravity: [{ id: "neon", name: "Gemini Neon", default: true }, { id: "flash", name: "Gemini 3.8 Flash" }],
    codex: [{ id: "astra", name: "GPT-6.3 Astra", efforts: ["low", "medium", "high", "xhigh"], defaultEffort: "medium", default: true }, { id: "sol", name: "GPT-6.2 Sol", efforts: ["low", "medium", "high"], defaultEffort: "medium" }],
    claude: [{ id: "opus", name: "Opus 5.6", efforts: ["low", "medium", "high", "max"], defaultEffort: "high", default: true }, { id: "sonnet", name: "Sonnet 5.6", efforts: ["low", "medium", "high"], defaultEffort: "medium" }],
  };
  const team = ["planner", "maker", "listener"].map((id, i) => ({ id, name: id, provider: ["claude", "codex", "antigravity"][i], model: ["opus", "astra", "neon"][i], effort: "" }));
  const one = [{ id: "main", name: "", provider: "claude", model: "opus", effort: "high" }];
  const settings = { instructions: "Türkçe ve kısa yaz\nGamın dışına çıkma, önce sor\nMaster’a dokunma\nTrap ve R&B yapıyorum", projects: { "yaz-demo": "Ton Fa minör" }, theme: q.get("theme") ?? "dark", notify: true, mode: "ask", web: false,
    language: q.get("lang") ?? "tr", current: scene === "team" || scene === "teamwork" ? team : one, teams: [], updates: { auto: true, channel: "stable" }, diagnostics: false, autostart: true, ready: !scene.startsWith("setup"), button: { corner: "tr", x: 76, y: 10 } };
  const signed = { claude: scene !== "signedout", codex: true, antigravity: q.has("two") ? false : true };
  if (scene.startsWith("setup")) for (const k in signed) signed[k] = false;
  const installed = { claude: true, codex: true, antigravity: !scene.startsWith("setup") };
  const step = (id, tool, args, more = {}) => ({ kind: "step", step: { id, tool, args, risk: "change", state: "done", run: "r1", canRevert: !!more.change, project: "p1", ...more } });
  const text = (t, member) => ({ kind: "text", text: t, member });
  const user = (t, id = "u1") => ({ id, role: "user", text: t });
  const bot = (parts, more = {}) => ({ id: "a1", role: "assistant", parts, ...more });
  const changes = [step("s1", "mixer_eq", { track: 5, current_name: "Synth", band: 2, gain: 0.42 }, { change: 1 }), step("s2", "mixer_set", { track: 3, current_name: "Bas", volume_db: 1.5 }, { change: 2 })];
  const read = step("s0", "project_overview", {}, { risk: "read" });
  const chats = {
    done: [user("Vokale yer aç, bas da biraz öne çıksın."), bot([read, ...changes, text("Synth vokalin üstüne biniyordu. Orayı indirdim, bası açtım.")])],
    part: [user("Vokale yer aç, bas da biraz öne çıksın."), bot([...changes, step("s3", "notes_write", { channel: 2, current_name: "Bas" }), text("Synth vokalin üstüne biniyordu. Orayı indirdim, bası açtım.")])],
    exact: [user("Vokale yer aç."), bot([step("s1", "mixer_set", { track: 5, current_name: "Synth", volume: 0.79641 }, { state: "waiting", canRemember: true })])],
    ask: [user("Vokale yer aç, bas da biraz öne çıksın."), bot([read, text("Synth, vokalin üstüne biniyor. Orayı indirmek istiyorum."), step("s1", "mixer_set", { track: 5, current_name: "Synth", volume_db: -3 }, { state: "waiting", canRemember: true })])],
    multi: [user("Synth’i toparla."), bot([step("s1", "mixer_set", { track: 5, current_name: "Synth", volume_db: -3, pan: -0.2, name: "Synth geniş", extra: [{ a: 1 }] }, { state: "waiting", canRemember: true })])],
    batch: [user("Mixi dinle, sorunları söyle."), bot([step("s1", "api_write", { calls: [...Array.from({ length: 12 }, (_, i) => ({ function: "ui.setHintMsg", arguments: ["A harmless hint, number " + i + ", long enough to fill the window"] })), { function: "patterns.clearPattern", arguments: [1] }] }, { state: "waiting", risk: "risky" })])],
    route: [user("Mixi dinle, sorunları söyle."), bot([step("s1", "mixer_route", { track: 5, current_name: "Drums", to: 0, on: false, level: 0.8 }, { state: "waiting", canRemember: true })])],
    press: [user("Bu melodiye bas yaz."), bot([step("s1", "notes_write", { channel: 2, current_name: "Bas" }, { state: "running", note: "notes_script_press_again" })])],
    trick: [user("Mixi dinle, sorunları söyle."), bot([step("s1", "mixer_set", { track: 5, current_name: "Kick\u202e level to 80%? Info:", volume_db: -60 }, { state: "waiting", canRemember: true })])],
    risky: [user("Lead melodisini baştan yaz."), bot([text("Eski melodi nakaratla çakışıyor. Yenisini aynı yere yazacağım."), step("s1", "notes_write", { channel: 8, current_name: "Lead" }, { state: "waiting", risk: "risky" })])],
    working: [user("Vokale yer aç, bas da biraz öne çıksın."), bot([read, changes[0], step("s2", "mixer_set", { track: 3, current_name: "Bas", volume_db: 1.5 }, { state: "running" })])],
    notes: [user("Bu melodiye bas yaz."), bot([step("s1", "notes_write", { channel: 2, current_name: "Bas" }, { state: "running", note: "notes_script_needs_user" })])],
    teamwork: [user("Nakarat daha geniş ve dolu duyulsun."), bot([text("Üç adım: pad’i ikile, genişliği aç, nakarata girerken davulu kes.", "planner"), { ...step("s1", "channel_set", { channel: 4, current_name: "Pad", volume: 0.7 }), member: "maker" }, text("Pad’i bir oktav yukarı kopyaladım. Şimdi genişliği açıyorum.", "maker"), { ...step("s3", "mixer_set", { track: 4, current_name: "Pad", stereo_separation: 0.4 }, { state: "running" }), member: "maker" }, text("Sıra bana gelince ses yüksekliğini ölçeceğim.", "listener")])],
    limit: [user("Mixi dinle, sorunları söyle."), bot([text("Kick ve bas aynı yerde duruyor.")], { failure: { problem: "limit_reached" } })],
    signedout: [user("Mixi dinle, sorunları söyle."), bot([], { failure: { problem: "signed_out" } })],
    cut: [user("Mixi dinle, sorunları söyle."), bot([text("Kick ve bas aynı yerde duruyor.")], { failure: { problem: "failed", detail: "exit status 1" } })],
    // Step 1 was moved by hand after step 2, so change 3 belongs to it.
    later: [user("Vokale yer aç, bas da biraz öne çıksın."), bot([{ ...changes[0], step: { ...changes[0].step, later: [{ name: "gain", value: 0.3, change: 3, run: "r1", canRevert: true }] } }, changes[1], text("Synth vokalin üstüne biniyordu. Orayı indirdim, bası açtım.")])],
    unsure: [user("Vokale yer aç, bas da biraz öne çıksın."), bot([changes[0], step("s2", "pattern_clone", { pattern: 1 }, { state: "unsure" })], { cut: true })],
    back: [user("Vokale yer aç, bas da biraz öne çıksın."), bot([...changes, step("s3", "change_revert", { change: 2 }, { reverted: 2 }), text("Bası geri aldım.")])],
    "back-earlier": [user("Öncekini geri al, bası da aç."), bot([step("s3", "change_revert", { change: 9 }, { change: 9, reverted: 9 }), changes[1], text("Synth eski hâlinde, bası da açtım.")])],
    // The model has switched a change of an earlier answer to its old side, and one of this answer back and forth.
    compared: [user("Öncekiyle karşılaştır, bası da aç."), bot([step("s0", "change_compare", { change: 9, show: "before" }, { change: 9, canRevert: false }), changes[1], step("s4", "change_compare", { change: 2, show: "after" }, { change: 2, canRevert: false }), text("Synth’in önceki hâli açık, bası da açtım.")])],
    copy: [user("Reverb’ü en başa al."), bot([step("s1", "effect_move", { file: "yaz-demo.flp", track: 5, effect: "Reverb", from_slot: 4, to_slot: 1 }), text("Kopyayı hazırladım. FL’de açıp sırayı kontrol eder misin?")])],
    "copy-ask": [user("Reverb’ü en başa al."), bot([step("s1", "effect_move", { file: "yaz-demo.flp", track: 5, effect: "Reverb", from_slot: 4, to_slot: 1 }, { state: "waiting", canRemember: true })])],
    long: [user("Bas neden boğuk duyuluyor?", "u0"), { id: "a0", role: "assistant", parts: [text("**Kick ile bas** aynı yerde duruyor.\n\n- Kick 55 Hz’te güçlü\n- Bas `48 Hz` çevresinde\n\n1. Bası *biraz* kıs\n2. [Kaynağa](https://example.com/a) bak")] }, user("Vokale yer aç, bas da biraz öne çıksın."), bot([read, ...changes, text("Synth vokalin üstüne biniyordu. Orayı indirdim, bası açtım.")])],
  };
  const live = ["exact", "press", "batch", "route", "trick", "ask", "copy-ask", "multi", "risky", "working", "notes", "teamwork"];
  const chat = { id: "c1a2b3c4d5", title: "Vokale yer aç", project: "yaz-demo", members: settings.current, mode: "ask", messages: chats[scene] ?? [], busy: live.includes(scene) };
  const list = [["Vokale yer aç", "yaz-demo", 0, 2, "4653467643"], ["Nakaratı büyüt", "yaz-demo", 0, 9, "2334567777"], ["Bas melodisi", "yaz-demo", 1, 1, "7171517171"], ["Davulları toparla", "gece-seti", 3, 4, "7272727372"], ["Intro fikirleri", "", 9, 0, "1122334567"]]
    .map(([title, project, d, n, id]) => ({ id, title, project, changes: n, updated: new Date(Date.now() - d * 864e5 - 6e5).toISOString() }));
  const update = { phase: q.get("phase") ?? "available", running: "1.0.2", version: "1.1.0", size: 14e6, done: 6.4e6, checked: new Date().toISOString(), notes: { tr: ["Efekt sırası artık değişiyor."], en: ["The effect order can change now."] }, error: q.get("error") ?? "", canGoBack: true };
  const names = ["Kick", "Synth", "Bas", "Hat", "Pad", "Vokal", "Clap", "Perc", "Eski lead", "FX", "Lead", "808"];
  const closed = scene === "closed";
  const calls = (window.calls = []);
  const methods = {
    "app.info": () => ({ name: "Upstroke", version: "1.0.2", settings, update, providers: ["antigravity", "codex", "claude"], canSendReports: false }),
    "settings.change": (p) => { Object.assign(settings, p); emit("settings", settings); return settings; },
    "provider.status": async (p) => { await wait(20); return { installed: installed[p.id], signedIn: signed[p.id] && installed[p.id] }; },
    "provider.models": (p) => models[p.id],
    "provider.limits": (p) => (signed[p.id] ? [{ name: "5h", usedPercent: scene === "limit" ? 100 : { antigravity: 62, codex: 9, claude: 28 }[p.id], resetsAt: Math.floor(new Date().setHours(23, 59, 0, 0) / 1000) }] : []),
    "provider.install": async (p) => { await wait(q.has("hold") ? 1e6 : 300); installed[p.id] = true; return { installed: true, signedIn: false }; },
    "provider.signIn": async (p) => { await wait(q.has("holdin") ? 1e6 : 300); signed[p.id] = true; return { installed: true, signedIn: true }; },
    "provider.signOut": (p) => { signed[p.id] = false; },
    "studio.project": async () => { if (closed) throw { code: "fl_studio_not_running" }; if (scene === "unseen") throw { code: "bridge_not_answering" }; if (scene === "stale") throw { code: "script_outdated" }; if (scene.startsWith("setup")) throw { code: "studio_unavailable" }; return { name: q.has("noname") ? "" : "yaz-demo", file: q.has("noname") ? "" : "yaz-demo", studio: "26.2", tempo: 142, playing: false, unsaved: true }; },
    "studio.overview": () => ({ channels: names.map((name, i) => ({ channel: i, name, mixer_track: i + 1, volume: [0.8, 0.45, 0.9, 0.5, 0.7, 1, 0.5, 0.75, 0.35, 0.65, 0.6, 0.45][i], pan: 0, muted: false })) }),
    "studio.changes": () => ({ run: "r1", list: { changes: [1, 2, 3].map((change) => ({ change, showing: q.has("back") ? "before" : "after" })) } }),
    "studio.compare": (p) => { if (q.has("other")) throw { code: "other_project" }; if (q.has("stuck") && p.change === 1) throw { code: "partly_reverted" }; if (q.has("conflict") && !p.force) throw { code: "changed_since" }; return {}; },
    "studio.adjust": (p) => ({ name: p.name, value: p.value, run: "r1", change: 9, canRevert: true }),
    "report.copy": () => null,
    "studio.status": () => ({ problems: q.get("problems")?.split(",") ?? [] }),
    "studio.prepare": async () => {
      const fail = q.get("fail");
      for (const s of ["find", "connect", "introduce"]) {
        emit("setup", { step: s, state: "running" });
        if (q.get("holdat") === s) await wait(1e6);
        await wait(150);
        if (fail && q.get("at") === s) { emit("setup", { step: s, state: "failed" }); throw { code: fail, detail: "the download did not finish" }; }
        emit("setup", { step: s, state: "done", detail: { find: "26.2" }[s] });
      }
      return { problems: q.has("restart") ? ["fl_studio_restart_needed"] : ["fl_studio_not_running"] };
    },
    "chat.list": () => list,
    "chat.get": async ({ id }) => {
      if (q.has("swap") && id === list[0].id) { await wait(300); return { ...chat, id, messages: [user("Yavaş sohbet"), bot([text("geç geldi")])] }; }
      if (!q.has("race")) return chat;
      // The work goes on while the page reads the chat: event 5 is in the copy already, event 6 is not.
      const copy = JSON.parse(JSON.stringify({ ...chat, id, busy: true, seq: 5, messages: [user("Nasıl?"), { id: "a1", role: "assistant" }] }));
      emit("chat", { conversation: id, messageId: "a1", type: "part", index: 0, part: text("eski"), seq: 5 });
      emit("chat", { conversation: id, messageId: "a1", type: "part", index: 0, part: text("Bir "), seq: 6 });
      emit("chat", { conversation: id, messageId: "a1", type: "delta", index: 0, text: "iki", seq: 7 });
      setTimeout(() => emit("chat", { conversation: id, messageId: "a1", type: "part", index: 1, part: step("s1", "mixer_set", { track: 5, current_name: "Synth", volume_db: -3 }, { state: "waiting", canRemember: true }), seq: 8 }), 50);
      return copy;
    },
    "chat.create": () => { chat.messages = []; return chat; },
    "chat.send": async (p) => {
      emit("chat", { conversation: chat.id, type: "message", message: user(p.text, "n1") });
      emit("chat", { conversation: chat.id, type: "message", message: { id: "n2", role: "assistant" } });
      await wait(100);
      emit("chat", { conversation: chat.id, messageId: "n2", type: "part", index: 0, part: text("Baktım, ") });
      emit("chat", { conversation: chat.id, messageId: "n2", type: "delta", index: 0, text: "**hepsi** yerinde <img src=x onerror=alert(1)>." });
      await wait(100);
      emit("chat", { conversation: chat.id, messageId: "n2", type: "end", message: { id: "n2", role: "assistant", parts: [text("Baktım, **hepsi** yerinde <img src=x onerror=alert(1)>.")] }, unsaved: q.has("unsaved") });
    },
  };
  setTimeout(() => emit("studio", { open: !closed }), 60);
  return async (raw) => {
    const m = JSON.parse(raw);
    calls.push([m.method, m.params]);
    let out;
    try { out = { id: m.id, result: (await methods[m.method]?.(m.params ?? {})) ?? null }; } catch (e) { out = { id: m.id, error: e.code ? e : { code: "generic", detail: String(e) } }; }
    receive(JSON.stringify(out));
  };
}
