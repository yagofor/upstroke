// The lit dot display. Each picture says how bright the dot at (x, y) is.
import { h } from "./dom.js";

const P = 10, FRAME = 1000 / 24; // dot size in canvas pixels; slow enough to leave FL Studio its time
const BLUE = "#8fb4ff", DEEP = "#4f7dff", RED = "#ff6b57", SUN = "#ffd24a", WHITE = "#ffffff";
const still = matchMedia("(prefers-reduced-motion: reduce)");

/** paint(x, y, t, columns, rows) returns [brightness, colour] or nothing.
 *  calm pictures are drawn only when something changes. */
export function screen(label, height, paint, { calm = false, cls = "" } = {}) {
  const c = h("canvas", { role: "img", "aria-label": label });
  const box = h("div", { class: "screen " + cls, style: { height: height + "px" } }, c);
  let mouse = null, last = 0, wanted = false, seen = false;
  const draw = (t) => {
    const C = Math.floor(c.width / P), R = Math.floor(c.height / P), g = c.getContext("2d");
    g.clearRect(0, 0, c.width, c.height);
    for (let y = 0; y < R; y++) for (let x = 0; x < C; x++) {
      let [b, col] = paint(x, y, t, C, R) ?? [0];
      if (mouse) b = Math.min(1, b + Math.max(0, 0.75 - Math.hypot(x - mouse[0] * C, y - mouse[1] * R) / 9));
      g.globalAlpha = 0.13 + 0.87 * Math.max(0, b);
      g.fillStyle = b > 0.02 && col ? col : WHITE;
      g.beginPath();
      g.arc(x * P + 5, y * P + 5, 1.7 + 2.5 * Math.max(0, b), 0, 7);
      g.fill();
    }
  };
  const frame = (t) => {
    wanted = false;
    if (!c.isConnected) { if (seen) return; } else seen = true;
    if (t - last >= FRAME) { last = t; draw(still.matches ? 2 : t / 1000); }
    if (!(calm || still.matches) || t - last < 0) ask();
  };
  const ask = () => { if (!wanted) { wanted = true; requestAnimationFrame(frame); } };
  box.redraw = () => { last = 0; ask(); };
  new ResizeObserver(() => {
    if (!c.clientWidth) return;
    c.width = c.clientWidth * 2; c.height = c.clientHeight * 2;
    box.redraw();
  }).observe(c);
  c.addEventListener("pointermove", (e) => {
    const r = c.getBoundingClientRect();
    mouse = [(e.clientX - r.left) / r.width, (e.clientY - r.top) / r.height];
    ask();
  });
  c.addEventListener("pointerleave", () => { mouse = null; box.redraw(); });
  return box;
}

const digits = { 0: "0e11111111110e", 1: "040c040404040e", 2: "0e11010204081f", 3: "1f02040201110e", 4: "02060a121f0202", 5: "1f101e0101110e", 6: "0608101e11110e", 7: "1f010204080808", 8: "0e11110e11110e", 9: "0e11110f01020c", "%": "18190204081303" };

/** Whether the dot is part of a number written in the middle, K dots thick. */
function glyph(x, y, C, R, text, K, dy = 0) {
  const w = (c) => (c === "." || c === ":" ? K : 5 * K);
  let all = -K;
  for (const c of text) all += w(c) + K;
  let u = x - Math.floor((C - all) / 2);
  const v = Math.floor((y - Math.floor((R - 7 * K) / 2) - dy) / K);
  if (v < 0 || v > 6 || u < 0) return false;
  for (const c of text) {
    if (u < w(c)) return c === "." ? v === 6 : c === ":" ? v === 2 || v === 4 : !!((parseInt((digits[c] ?? "00000000000000").substr(v * 2, 2), 16) >> (4 - Math.floor(u / K))) & 1);
    u -= w(c);
    if (u < K) return false;
    u -= K;
  }
  return false;
}
const size = (C, text, big) => { // the largest thickness that fits
  let units = 0;
  for (const c of text) units += c === "." || c === ":" ? 2 : 6;
  return Math.max(1, Math.min(big, Math.floor((C - 4) / units)));
};
const noise = (x, y) => Math.abs(Math.sin(x * 12.9898 + y * 78.233) * 43758.5453) % 1;

function logoAt(x, y, C, R, s) {
  const u = (x - C / 2) / s + 12, v = (y - R / 2) / s + 12.6;
  const d = v < 15.2 ? Math.min(Math.hypot(u - 4, Math.min(0, v - 11.5)), Math.hypot(u - 13.6, Math.min(0, v - 11.5))) : Math.abs(Math.hypot(u - 8.8, v - 15.2) - 4.8);
  return Math.hypot(u - 20, v - Math.max(4.2, Math.min(11.2, v))) < 1.75 ? 2 : d < 1.75 ? 1 : 0;
}

export const pictures = {
  /** The tempo, with a light that counts the beats. */
  tempo: (bpm) => (x, y, t, C, R) => {
    const text = String(Math.round(bpm));
    if (glyph(x, y, C, R, text, size(C, text, 4), -5)) return [1, WHITE];
    const b = (t * bpm) / 60, w = 13, u = x - Math.floor((C - 4 * w + 3) / 2), i = Math.floor(u / w);
    if (y >= R - 9 && y < R - 6 && u >= 0 && i < 4 && u % w < 10) return i === Math.floor(b) % 4 ? [0.55 + 0.45 * (1 - (b % 1)), BLUE] : [0.14, WHITE];
  },
  /** Channel levels. now() gives [{ level 0–1, was, mark }] ; mark is "hit", "busy" or "out". */
  levels: (now) => (x, y, t, C, R) => {
    const list = now(), w = 6, room = Math.floor((C - 6) / w), n = Math.min(list.length, room);
    const z = x - Math.floor((C - n * w + 2) / 2), i = Math.floor(z / w);
    if (z < 0 || i >= n || z % w > 3 || y < 2 || y > R - 3) return;
    const c = list[i], q = R - 2 - y, top = Math.max(1, c.level * (R - 4)), was = Math.max(1, (c.was ?? c.level) * (R - 4));
    if (q > Math.max(top, was)) return;
    if (q > top) return [0.2, WHITE];
    if (c.mark === "out") return [0.7 + 0.3 * Math.sin(t * 3), RED];
    if (c.mark === "busy") return [0.6 + 0.4 * Math.sin(t * 5 - q * 0.4), BLUE];
    return c.mark === "hit" ? [1, BLUE] : [0.5, WHITE];
  },
  /** Shown while there is no project data to draw. */
  wave: (busy) => (x, y, t, C, R) => {
    const m = R / 2, s = Math.sin(x * 0.16 - t * (busy ? 4 : 1)) * Math.sin(x * 0.05 + t * 0.4) * (R / 2 - 2);
    return Math.abs(y - m - s) < 1.2 ? [busy ? 0.9 : 0.5, busy ? BLUE : WHITE] : undefined;
  },
  flat: () => (x, y, t, C, R) => {
    const m = Math.floor(R / 2);
    if (y === m || y === m + 1) return [0.28 + 0.3 * Math.max(0, Math.sin(t * 1.2)) * Math.max(0, 1 - Math.abs(x - C / 2) / 30), WHITE];
  },
  /** A call that nobody answers. */
  unseen: () => (x, y, t, C, R) => {
    const d = Math.hypot(x - 14, y - R / 2), r = (t * 9) % 46;
    if (d < 5) return [1, BLUE];
    if (x > C - 18 && x < C - 8 && Math.abs(y - R / 2) < 9) return [0.22, WHITE];
    const k = Math.max(0, 1 - Math.abs(d - r) / 2) * (1 - r / 46);
    if (x > 14 && x < C - 20 && Math.abs(y - R / 2) < d * 0.7 && k > 0) return [k, BLUE];
  },
  torn: () => (x, y, t, C, R) => {
    const g = x - C / 2, k = Math.max(0, (Math.abs(g) - 7) / 34), m = R / 2 + (g < 0 ? -2 : 2);
    if (Math.abs(g) < 7) { const r = noise(x, y); return Math.abs(y - R / 2) < 7 && r > 0.86 ? [0.45 + 0.45 * Math.sin(t * 5 + r * 60), RED] : undefined; }
    const height = 2 + (R / 3.2) * k * (0.55 + 0.45 * Math.abs(Math.sin(x * 0.9 + 1) * Math.cos(x * 0.37)));
    if (Math.abs(y - m) < height) return [g < 0 ? 0.85 : 0.3, WHITE];
  },
  half: () => (x, y, t, C, R) => {
    const f = x / C, height = 3 + (R / 2.7) * Math.abs(Math.sin(x * 0.21) * Math.cos(x * 0.57 + 1)) * (0.5 + 0.5 * Math.sin(f * 3.14));
    if (Math.abs(y - R / 2) > height / 1.6) return;
    if (Math.abs(f - 0.58) < 0.012) return [0.7 + 0.3 * Math.sin(t * 4), BLUE];
    return f < 0.58 ? [0.85, WHITE] : [0.12, WHITE];
  },
  clock: (text) => (x, y, t, C, R) => {
    if (glyph(x, y, C, R, text, size(C, text, 3))) return [1, WHITE];
    if (y > R - 7 && y < R - 3 && x > 4 && x < C - 5) return [0.75, SUN];
  },
  /** now() gives { text, phase, part } for the update page. */
  update: (now) => (x, y, t, C, R) => {
    const { text, phase, part } = now(), f = x / C;
    if (glyph(x, y, C, R, text, size(C, text, 3))) return [1, WHITE];
    if (phase === "failed") {
      const g = (x - 5) / (C - 10);
      return y > R - 7 && y < R - 3 && g >= 0 && g <= 1 ? (g < 0.62 ? [0.8, g > 0.57 ? RED : DEEP] : [0.18, WHITE]) : undefined;
    }
    if (phase === "loading" || phase === "ready") {
      if (f < part + 0.03 * Math.sin(y * 0.5 + t * 4)) return [0.55 + 0.2 * Math.sin(x * 0.3 + y * 0.2 - t * 3), DEEP];
      return;
    }
    const d = Math.hypot(x - C / 2, (y - R / 2) * 1.3), w = Math.sin(d * 0.42 - t * (phase === "checking" ? 7 : 2.2));
    return [Math.max(0, w) * 0.5 * Math.min(1, Math.max(0, d - 26) / 16), BLUE];
  },
  sky: (light) => (x, y, t, C, R) => {
    const X = x + 0.5 - C / 2, Y = y + 0.5 - R / 2, d = Math.hypot(X, Y);
    if (light) {
      if (d < 6.5) return [1, SUN];
      const ray = Math.cos(Math.atan2(Y, X) * 10 + t * 0.5);
      return d > 8 && d < 12.5 && ray > 0.55 ? [0.9, SUN] : [d > 12.5 ? Math.max(0, 0.34 - d / 110) : 0, SUN];
    }
    if (d < 10 && Math.hypot(X - 5, Y + 3.5) > 8.6) return [1, WHITE];
    const r = noise(x, y);
    if (d > 12 && r > 0.975) return [0.35 + 0.3 * Math.sin(t * 1.4 + r * 900), BLUE];
  },
  /** The logo fills up during the setup. now() gives { part, state }. */
  setup: (now) => (x, y, t, C, R) => {
    const { part, state } = now(), l = logoAt(x, y, C, R, Math.min(C, R) / 30), up = 1 - (y - R * 0.3) / (R * 0.42);
    if (l) {
      if (up > part) return [0.16, WHITE];
      if (state === "failed" && part - up < 0.07) return [0.9, RED];
      if (state === "running" && part - up < 0.07) return [1, BLUE];
      return [l === 2 ? 0.75 + 0.25 * Math.sin(t * 3) : 0.95, l === 2 ? BLUE : WHITE];
    }
    if (state === "failed") return;
    const w = Math.sin(y * 0.22 - t * (state === "running" ? 3 : 1.1) + Math.sin(x * 0.2 + t * 0.4));
    return [Math.max(0, w - 0.55) * 0.5, BLUE];
  },
};
