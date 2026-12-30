// Says in plain words what a tool call does, from its arguments.
import { h, say, has, language } from "./dom.js";

const number = (v, digits = 1) => Number(v).toLocaleString(language(), { maximumFractionDigits: digits });
const signed = (v, digits) => (v > 0 ? "+" : v < 0 ? "−" : "") + number(Math.abs(v), digits);
const percent = (v) => say("unit.percent", { n: number(v * 100, 0) });

const format = {
  volume_db: (v) => signed(v, 2) + " dB",
  volume: percent, level: percent, mix: percent, frequency: percent, width: percent,
  gain: (v) => { const n = Math.round((v - 0.5) * 200); return (n > 0 ? "+" : n < 0 ? "−" : "") + percent(Math.abs(n) / 100); },
  pan: (v) => (Math.abs(v) < 0.005 ? say("pan.center") : say(v < 0 ? "pan.left" : "pan.right", { n: number(Math.abs(v) * 100, 0) })),
  stereo_separation: (v) => signed(v * 100),
  bpm: (v) => number(v, 3) + " BPM",
  name: (v) => "“" + v + "”",
};
const range = { volume_db: [-30, 5.6, 0.1], volume: [0, 1, 0.01], gain: [0, 1, 0.01], pan: [-1, 1, 0.01], stereo_separation: [-1, 1, 0.01] };
const adjustable = { mixer_set: ["volume_db", "volume", "pan", "stereo_separation"], mixer_eq: ["gain"], channel_set: ["volume", "pan"] };
const aim = new Set(["track", "channel", "slot", "band", "pattern", "current_name", "plugin", "to", "on"]);

// What the text shows of a number: how much it is scaled, and how many digits are left.
const kept = { volume_db: [1, 2], stereo_separation: [100, 1], bpm: [1, 3], gain: [200, 0] };
for (const k of ["volume", "level", "mix", "frequency", "width", "pan"]) kept[k] = [100, 0];
/** Whether the text of a value leaves out a part of the number. */
function rounded(name, v) {
  if (typeof v !== "number") return false;
  const [scale, digits] = kept[name] ?? [1, 2], x = (name === "gain" ? v - 0.5 : v) * scale;
  return Math.abs(x - Number(x.toFixed(digits))) > 1e-12; // less is only how a computer counts
}

export function show(name, v) {
  if (typeof v === "boolean") return say(v ? "state.on" : "state.off");
  return format[name] ? format[name](v) : typeof v === "number" ? number(v, 2) : String(v);
}

/** What a step is about: the target's name and the values it sets. */
export function describe(step) {
  const a = { ...(step.args && typeof step.args === "object" ? step.args : {}) };
  for (const x of step.later ?? []) if (x.change) a[x.name] = x.value;
  const tool = has("tool." + step.tool) ? say("tool." + step.tool) : step.title || step.tool;
  // Two things can have the same name, so a question needs the place too.
  const place = step.tool === "playlist_track_set" ? say("target.playlist", { n: a.track })
    : a.channel !== undefined && !/^(mixer|effect)_/.test(step.tool) ? say("target.channel", { n: a.channel + 1 })
      : a.track !== undefined ? say("target.track", { n: a.track })
        : a.pattern !== undefined ? say("target.pattern", { n: a.pattern }) : "";
  const target = a.current_name || a.plugin || place || (step.tool === "tempo_set" ? say("target.project") : "");
  const values = [];
  for (const [k, v] of Object.entries(a)) {
    const key = k === "volume_db" ? "volume" : k;
    if (aim.has(k) || v === null || typeof v === "object" || !has("prop." + key)) continue;
    const r = adjustable[step.tool]?.includes(k) ? range[k] : null;
    values.push({ name: k, label: say("prop." + key, { n: a.band ?? "" }), value: v, text: show(k, v), range: r });
  }
  return { tool, target: String(target ?? ""), place, values };
}

/** One line for a running step. */
export function line(step) {
  const d = describe(step);
  return [d.target && d.target + ": ", d.values.length ? d.values.map((v) => v.label + " " + v.text).join(", ") : d.tool].filter(Boolean).join("");
}

// Names come from the project, so they may try to read like a part of the question.
const marks = /[\u0000-\u001f\u007f-\u009f\u061c\u200b-\u200f\u2028-\u202e\u2060-\u206f\ufeff]/g;
const longest = 40;
const clean = (name) => String(name).replace(marks, " ");
/** A name in quotes; its own writing direction cannot reach the text around it. */
function named(step, target) {
  if (!step.args?.current_name && !step.args?.plugin) return target;
  const name = clean(target), place = describe(step).place;
  return (place ? place + " " : "") + "\u2068“" + (name.length > longest ? name.slice(0, longest) + "…" : name) + "”\u2069";
}

// What the question shows, or what only repeats which thing is meant.
const told = new Set(["track", "channel", "band", "pattern", "current_name"]);

/** Whether one short question says everything that the step would do. */
export function plain(step) {
  const d = describe(step), known = new Set(d.values.map((v) => v.name));
  const v = d.values[0];
  return d.values.length === 1 && clean(d.target) === d.target && d.target.length <= longest && clean(v.text) === v.text && v.text.length <= longest && !rounded(v.name, v.value) &&
    !("track" in step.args && "channel" in step.args) && Object.keys(step.args).every((k) => told.has(k) || known.has(k));
}

/** The question for a step that waits. */
export function question(step) {
  const d = describe(step), target = named(step, d.target);
  if (plain(step)) return say("ask.question", { target, what: d.values[0].label, value: d.values[0].text });
  return (target ? target + ": " : "") + say("ask.questionPlain", { what: d.tool });
}

// One of several FL Studio functions in a row reads like code: name(…).
const entry = (x) => (typeof x?.function === "string" && Array.isArray(x.arguments) && Object.keys(x).length === 2 ? x.function + "(" + x.arguments.map((a) => JSON.stringify(a)).join(", ") + ")" : JSON.stringify(x));

/** All arguments in full: nothing that is asked may be left out here. A list has one line for each entry. */
export function facts(step) {
  const d = describe(step);
  const box = h("dl", { class: "facts" });
  for (const v of d.values) box.append(h("dt", {}, v.label), h("dd", {}, clean(v.text) + (rounded(v.name, v.value) ? " (" + v.value + ")" : "")));
  const known = new Set(d.values.map((v) => v.name));
  for (const [k, v] of Object.entries(step.args ?? {})) {
    if (known.has(k)) continue;
    const list = Array.isArray(v) && v.some((x) => x && typeof x === "object");
    const text = list ? v.map((x, i) => i + 1 + ". " + entry(x)).join("\n") : typeof v === "object" ? JSON.stringify(v) : String(v) + (k === "channel" && d.place ? " (" + d.place + ")" : ""); // FL counts channels from 0 for programs, and from 1 on the screen
    box.append(h("dt", {}, k.replace(/_/g, " ") + (list ? " (" + v.length + ")" : "")), h("dd", { class: list ? "whole" : "" }, text.replace(/[\u061c\u200b-\u200f\u202a-\u202e\u2060-\u206f\ufeff]/g, "\ufffd")));
  }
  return box;
}
