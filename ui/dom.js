// Small helpers for building the page. Text from models, projects and tools
// only ever becomes text nodes; svg() is for the constant drawings below.
import { words } from "./words.js";

let lang = "en";

export function setLanguage(code) {
  const c = (code || navigator.language).slice(0, 2);
  lang = words[c] ? c : "en";
  document.documentElement.lang = lang;
}
export const language = () => lang;
export const languages = [["tr", "Türkçe"], ["en", "English"]];

// Turkish picks the ending of a time by its last spoken number: 14:00’te, 16:00’da.
function ending(time) {
  const [h, m] = time.split(":").map(Number), n = m || h;
  const last = n % 10 ? n % 10 : n;
  return { 1: "de", 2: "de", 3: "te", 4: "te", 5: "te", 6: "da", 7: "de", 8: "de", 9: "da", 0: "da", 10: "da", 20: "de", 30: "da", 40: "ta", 50: "de" }[last];
}

/** The sentence for a key, in the user's language, with {names} filled in. */
export function say(key, values = {}) {
  const s = words[lang][key];
  if (s === undefined) return key;
  return s.replace(/\{(\w+)\}(’te)?/g, (all, k, end) => (k in values ? values[k] : all) + (end ? "’" + ending(String(values[k])) : ""));
}
export const has = (key) => key in words.en;

/** Splits a sentence at its {names}, so that they can become elements. */
export function parts(key) {
  return words[lang][key].split(/(\{\w+\})/).filter(Boolean);
}

export function h(tag, props = {}, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props ?? {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k === "class") e.className = v;
    else if (k === "style") Object.assign(e.style, v);
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else if (k in e && !k.startsWith("aria") && k !== "role") e[k] = v;
    else e.setAttribute(k, v === true ? "true" : v);
  }
  e.append(...kids.flat(9).filter((x) => x !== null && x !== undefined && x !== false));
  return e;
}

/** An element from a constant drawing. Never pass it anything from outside. */
export function svg(text) {
  const t = document.createElement("template");
  t.innerHTML = text;
  return t.content.firstElementChild;
}

const paths = {
  list: '<path d="M4 7h16M4 12h16M4 17h9"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  tune: '<path d="M4 8h9M19 8h1M4 16h1M11 16h9"/><circle cx="16" cy="8" r="2.6"/><circle cx="8" cy="16" r="2.6"/>',
  wrench: '<path d="M4.5 19.5l8-8M12.5 11.5a5 5 0 0 1 6-7l-3 3 .5 1.9 1.9.5 3-3a5 5 0 0 1-7 6"/>',
  minus: '<path d="M5 12h14"/>',
  back: '<path d="M15 5l-7 7 7 7"/>',
  next: '<path d="M9 5l7 7-7 7"/>',
  down: '<path d="M7 10l5 5 5-5"/>',
  up: '<path d="M12 19V5M6 11l6-6 6 6"/>',
  pause: '<path d="M9 6v12M15 6v12"/>',
  cross: '<path d="M6 6l12 12M18 6L6 18"/>',
  check: '<path d="M5 12.5l4.5 4.5L19 7.5"/>',
  open: '<path d="M14 5h5v5M10 19H5v-5M19 5l-6 6M5 19l6-6"/>',
};
export const icon = (name, size = 20) =>
  svg(`<svg aria-hidden="true" width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${paths[name]}</svg>`);
export const logo = (size = 24) =>
  svg(`<svg class="logo" aria-hidden="true" width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3.6" stroke-linecap="round"><path d="M4 11.5v3.7a4.8 4.8 0 0 0 9.6 0v-3.7"/><path class="accent" d="M20 4.2v7"/></svg>`);

export function iconButton(name, label, onclick, cls = "tool") {
  return h("button", { type: "button", class: cls, title: label, "aria-label": label, onclick }, icon(name, cls === "send" ? 22 : 20));
}
export const button = (label, cls, onclick) => h("button", { type: "button", class: cls, onclick }, label);

/** Two or more choices in a groove, one of them pressed. */
export function segments(label, options, value, pick, cls = "") {
  return h("div", { class: "groove " + cls, role: "group", "aria-label": label },
    options.map(([v, text]) => h("button", { type: "button", "aria-pressed": String(v === value), onclick: () => pick(v) }, text)));
}

export function toggle(title, detail, on, change) {
  return h("label", { class: "switch-row" },
    h("span", { class: "grow" }, h("strong", {}, title), h("small", {}, detail)),
    h("span", { class: "switch" }, h("input", { type: "checkbox", checked: on, onchange: (e) => change(e.target.checked) }), h("i")));
}

export const names = { antigravity: "Antigravity", codex: "Codex", claude: "Claude Code" };
export const clock = (d) => `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;

// ---- answers

function inline(text, link) {
  const out = [];
  const re = /`([^`\n]+)`|\*\*([^*\n]+)\*\*|\*([^*\s][^*\n]*)\*|\[([^\]\n]+)\]\((https?:\/\/[^\s)]+)\)|(https?:\/\/[^\s<>()]+[^\s<>().,;:!?])/g;
  let at = 0;
  for (const m of text.matchAll(re)) {
    out.push(text.slice(at, m.index));
    if (m[1]) out.push(h("code", {}, m[1]));
    else if (m[2]) out.push(h("strong", {}, inline(m[2], link)));
    else if (m[3]) out.push(h("em", {}, m[3]));
    // The address is shown on hover, because the text may say something else.
    else out.push(h("a", { href: "#", title: m[5] ?? m[6], onclick: (e) => { e.preventDefault(); link(m[5] ?? m[6]); } }, m[4] ?? m[6]));
    at = m.index + m[0].length;
  }
  out.push(text.slice(at));
  return out;
}

/** The small part of Markdown that fits a chat: paragraphs, lists, headings, code. */
export function markdown(text, link) {
  const out = [];
  let list = null, para = [];
  const flush = () => {
    if (para.length) out.push(h("p", {}, para.flatMap((l, i) => (i ? [h("br"), inline(l, link)] : [inline(l, link)]))));
    para = [];
  };
  const lines = text.replace(/\r/g, "").split("\n");
  for (let i = 0; i < lines.length; i++) {
    const l = lines[i];
    if (/^\s*```/.test(l)) {
      flush(); list = null;
      const code = [];
      while (++i < lines.length && !/^\s*```/.test(lines[i])) code.push(lines[i]);
      out.push(h("pre", {}, code.join("\n")));
      continue;
    }
    const item = /^\s*(?:([-*•])|(\d+)[.)])\s+(.*)$/.exec(l);
    const head = /^#{1,6}\s+(.*)$/.exec(l);
    if (item) {
      flush();
      const tag = item[1] ? "UL" : "OL";
      if (list?.tagName !== tag) out.push((list = h(tag.toLowerCase())));
      list.append(h("li", {}, inline(item[3], link)));
    } else if (head) {
      flush(); list = null;
      out.push(h("p", { class: "head" }, inline(head[1], link)));
    } else if (!l.trim()) {
      flush();
      if (!/^\s*(?:[-*•]|\d+[.)])\s/.test(lines[i + 1] ?? "")) list = null;
    } else {
      list = null;
      para.push(l);
    }
  }
  flush();
  return out;
}
