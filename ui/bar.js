// The window as one thin line.
import { call } from "./client.js";
import { h, svg, say, button, iconButton } from "./dom.js";
import { S, view, go, run, shape } from "./state.js";
import { send, onChat, barCompare, changesOf } from "./chat.js";
import { line, question, plain } from "./steps.js";

let over = 0; // when the last answer ended

function meter(kind) {
  const list = S.overview?.channels?.length && kind !== "ask" ? S.overview.channels.slice(0, 7).map((c) => c.volume) : [0.9, 0.3, 0.2, 0.2];
  let d = "";
  list.forEach((v, i) => { for (let k = 0; k < Math.max(1, Math.round(v * 5)); k++) d += `M${4 + i * 4.6} ${21 - k * 4.4}h.01`; });
  const e = svg('<svg class="meter" aria-hidden="true" height="24" fill="none" stroke-width="3" stroke-linecap="round"><path/></svg>');
  const w = 8 + (list.length - 1) * 4.6;
  e.setAttribute("width", w); e.setAttribute("viewBox", `0 0 ${w} 24`);
  e.classList.add("is-" + kind);
  e.firstElementChild.setAttribute("d", d);
  return h("span", { class: "handle", "data-drag": "" }, e);
}

view("bar", () => {
  const open = iconButton("open", say("nav.open"), () => run(() => shape("panel")), "mini");
  const last = S.chat?.messages.at(-1), steps = (last?.parts ?? []).map((p) => p.step).filter(Boolean);
  const wait = S.busy && steps.find((s) => s.state === "waiting");
  if (wait) {
    const no = button(say(wait.risk === "risky" ? "ask.keep" : "ask.dont"), "key", () => run(() => call("chat.answer", { id: S.chat.id, step: wait.id, allow: false, remember: false })));
    const text = h("span", { class: "grow text asks", title: question(wait) }, question(wait)), look = button(say("ask.look"), "main", () => run(() => shape("panel")));
    // Only a small step whose question is seen whole is approved from here, never a risky one.
    if (wait.canRemember && plain(wait)) requestAnimationFrame(() => {
      if (!text.isConnected || text.scrollWidth > text.clientWidth || text.scrollHeight > text.clientHeight + 4) return;
      look.replaceWith(button(say("ask.do"), "main", () => run(() => call("chat.answer", { id: S.chat.id, step: wait.id, allow: true, remember: false }))));
      if (text.scrollWidth > text.clientWidth || text.scrollHeight > text.clientHeight + 4) go(); // cannot happen: this button is the smaller one
    });
    return h("div", { class: "bar" }, meter("ask"), text, no, look);
  }
  if (S.busy) {
    const now = steps.filter((s) => s.state === "running").at(-1);
    return h("div", { class: "bar" }, meter("work"), h("span", { class: "grow text", "aria-live": "polite" }, now ? line(now) : say("chat.thinking")), iconButton("pause", say("input.pause"), () => run(() => call("chat.stop", { id: S.chat.id })), "mini key"), open);
  }
  const n = last?.role === "assistant" ? changesOf(last).length : 0;
  if (n && over && Date.now() - over < 60000) {
    const both = barCompare(() => go());
    return h("div", { class: "bar" }, meter("done"), h("button", { type: "button", class: "grow text plain", onclick: () => { over = 0; go(); } }, say("change.count", { n })), both, open);
  }
  const input = h("input", { "aria-label": say("input.idle"), placeholder: say("input.idle"), onkeydown: (e) => {
    if (e.key !== "Enter" || e.isComposing || !input.value.trim()) return;
    const text = input.value;
    input.value = "";
    run(() => send(text)).then((ok) => { if (!ok) input.value = text; });
  } });
  return h("div", { class: "bar" }, meter("idle"), S.project ? h("strong", {}, String(Math.round(S.project.tempo))) : null, input, open);
});

// The question must still be seen whole when the letters or the window change.
const again = () => { if (S.shape === "bar" && document.querySelector(".bar .asks")) go(); };
addEventListener("resize", again);
document.fonts?.addEventListener?.("loadingdone", again);

let queued = false;
onChat((u) => {
  if (u.type === "end") over = Date.now();
  if (S.shape !== "bar" || queued || u.type === "delta") return;
  queued = true;
  requestAnimationFrame(() => { queued = false; if (S.shape === "bar") go(); });
});
