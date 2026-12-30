// Opens the page in every state, checks that nothing breaks, and takes pictures.
// node tests/ui/shots.js [folder] [only]     LOOK=lang=en and SCALE=2 for the pictures in README.md
const http = require("http"), fs = require("fs"), path = require("path"), { chromium } = require("playwright");
const root = path.join(__dirname, "../../ui"), out = process.argv[2] ?? "shots", only = process.argv[3];
const policy = eval(/const Policy = ([\s\S]*?)\n\n|const Policy = ([\s\S]*?)$/m.exec(fs.readFileSync(path.join(__dirname, "../../internal/window/page.go"), "utf8")).slice(1).find(Boolean));
const types = { html: "text/html", js: "text/javascript", css: "text/css", woff2: "font/woff2" };
fs.mkdirSync(out, { recursive: true });

const settings = async (p, tab) => { await p.locator(".top .tool").nth(2).click(); if (tab) await p.locator(".tabs button").nth(tab).click(); };
const open = async (p) => { await p.locator(".top .tool").nth(0).click(); await p.locator(".open-chat").first().click(); };
const setup = async (p) => { await p.locator(".side .main").click(); };
// name: [query, steps, size]
const scenes = {
  home: ["scene=home"], closed: ["scene=closed"],
  unseen: ["scene=unseen", async (p) => { for (let i = 0; i < 6; i++) { await p.clock.runFor(10000); await p.waitForTimeout(50); } await p.waitForSelector(".column.foot"); if (!/FL (bizi|doesn)/.test(await p.locator("h1").innerText())) throw new Error("another view"); }],
  adjust: ["scene=done", async (p) => {
    await open(p); await p.locator(".row").nth(1).click(); await p.locator(".fader input").focus(); await p.keyboard.press("ArrowLeft"); await p.waitForTimeout(200);
    await p.locator(".compare .key").click(); await p.waitForTimeout(300);
    const order = await p.evaluate(() => calls.filter((c) => c[0] === "studio.compare").map((c) => c[1].change + c[1].show));
    if (order.join() !== "9before,2before,1before") throw new Error("undone in the wrong order: " + order);
  }],
  done: ["scene=done", async (p) => { await open(p); await p.locator(".row").nth(1).click(); }],
  before: ["scene=done", async (p) => { await open(p); await p.locator(".compare .key").click(); }],
  part: ["scene=part", async (p) => { await open(p); const t = () => p.locator(".result").innerText(); if (!/Geri al şunları kapsamaz|doesn’t cover/.test(await t())) throw new Error("nothing says what stays"); await p.locator(".compare .key").click(); await p.waitForTimeout(200); if (!/projede duruyor|stay in your project/.test(await t())) throw new Error("called undone: " + await t()); }],
  stuck: ["scene=done&stuck", async (p) => { await open(p); await p.locator(".compare .key").click(); await p.waitForTimeout(200); if (!/Yarıda kaldı|halfway/.test(await p.locator(".result").innerText())) throw new Error("called undone"); }],
  other: ["scene=done&other", async (p) => { await open(p); await p.locator(".compare .key").click(); await p.waitForTimeout(200); if (await p.locator(".compare").count()) throw new Error("still offered"); }],
  later: ["scene=later", async (p) => { await open(p); await p.waitForTimeout(100); if (!/−(%40|40%)/.test(await p.locator(".row").first().innerText())) throw new Error("the moved value is forgotten"); await p.locator(".compare .key").click(); await p.waitForTimeout(300); const o = await p.evaluate(() => calls.filter((c) => c[0] === "studio.compare").map((c) => c[1].change)); if (o.join() !== "3,2,1") throw new Error("wrong order: " + o); }],
  reopened: ["scene=later&back", async (p) => { await open(p); await p.waitForTimeout(100); if (!/geri aldım|are undone/.test(await p.locator(".result").innerText())) throw new Error("the state is forgotten"); }],
  unsure: ["scene=unsure", async (p) => { await open(p); const t = () => p.locator(".result").innerText(); if (!/Yapılmış da olabilir|may or may not/.test(await t())) throw new Error("not told"); await p.locator(".compare .key").click(); await p.waitForTimeout(200); if (!/projede duruyor|stay in your project/.test(await t())) throw new Error("called undone"); }],
  "back-earlier": ["scene=back-earlier", async (p) => { await open(p); if (await p.locator(".changes .row").count() !== 2 || !/Geri alma|Undo/.test(await p.locator(".result > p.quiet").innerText())) throw new Error("a change of an earlier answer that was taken back is not told"); }],
  "taken-back": ["scene=back", async (p) => { await open(p); if (await p.locator(".changes .row").count() !== 1) throw new Error("a change that is gone is still offered"); }],
  compared: ["scene=compared", async (p) => { await open(p); const t = () => p.locator(".result").innerText(); if (await p.locator(".changes .row").count() !== 2) throw new Error("the rows are wrong: " + await t()); await p.locator(".compare .key").click(); await p.waitForTimeout(200); if (!/projede duruyor|stay in your project/.test(await t())) throw new Error("called undone"); }],
  swap: ["scene=done&swap", async (p) => { await p.locator(".top .tool").nth(0).click(); await p.locator(".open-chat").nth(0).click(); await p.locator(".open-chat").nth(1).click(); await p.waitForTimeout(600); if (/geç geldi/.test(await p.locator(".log").innerText())) throw new Error("the slower chat won"); }],
  exact: ["scene=exact", async (p) => { await open(p); if (!/0\.79641/.test(await p.locator("details.all[open] .facts").innerText())) throw new Error("the exact value is hidden"); }],
  race: ["scene=home&race", async (p) => { await open(p); await p.waitForTimeout(300); const t = await p.locator(".log").innerText(); if (!/Bir iki/.test(t) || /eski/.test(t) || await p.locator(".ask .main").count() !== 1) throw new Error("the work was lost: " + t); }],
  unsaved: ["scene=home&unsaved", async (p) => { await p.locator("textarea").fill("Nasıl?"); await p.keyboard.press("Enter"); await p.waitForSelector(".card.ask"); }],
  off: ["scene=home&phase=off", (p) => settings(p, 2)],
  conflict: ["scene=done&conflict", async (p) => { await open(p); await p.locator(".compare .groove button").first().click(); }],
  long: ["scene=long", open], ask: ["scene=ask", open], copy: ["scene=copy", open], "copy-ask": ["scene=copy-ask", open], risky: ["scene=risky", open], multi: ["scene=multi", open], working: ["scene=working", open], notes: ["scene=notes", open], teamwork: ["scene=teamwork", open],
  // Nothing that is asked may be hidden, and a name cannot pass for a part of the question.
  batch: ["scene=batch", async (p) => { await open(p); if (!/clearPattern/.test(await p.locator("details.all[open] .facts").innerText())) throw new Error("a call is hidden"); }],
  press: ["scene=press", open],
  route: ["scene=route", async (p) => { await open(p); if (await p.locator("details.all[open]").count() !== 1) throw new Error("the destination is hidden"); }],
  trick: ["scene=trick", async (p) => { await open(p); const q = await p.locator(".ask h3").innerText(); if (/\u202e/.test(q) || !/“Kick.*Info:”/.test(q) || await p.locator("details.all[open]").count() !== 1) throw new Error("fooled: " + q); }],
  limit: ["scene=limit", open], signedout: ["scene=signedout", open], cut: ["scene=cut", open],
  who: ["scene=home", (p) => p.locator(".model").click()],
  effort: ["scene=home", async (p) => { await p.locator(".model").click(); await p.locator(".word").nth(1).click(); }],
  mode: ["scene=home", async (p) => { await p.locator(".model").click(); await p.locator(".word").nth(2).click(); }],
  team: ["scene=team", async (p) => { await p.locator(".model").click(); await p.locator(".groove button").nth(1).click(); }],
  models: ["scene=home&two", (p) => settings(p)], rules: ["scene=home", (p) => settings(p, 1)], "rules-here": ["scene=home", async (p) => { await settings(p, 1); await p.locator(".spaced button").nth(1).click(); }], "rules-noname": ["scene=home&noname", (p) => settings(p, 1)], update: ["scene=home", (p) => settings(p, 2)],
  "setup-facts": ["scene=setup&fail=midi_slots_full&at=connect", async (p) => { await setup(p); await p.waitForTimeout(600); await p.locator(".buttons .plain").click(); }, "setup"],
  "models-off": ["scene=home&problems=fl_midi_input_off", async (p) => { await settings(p); await p.locator(".studio button").click(); }],
  "models-busy": ["scene=home&problems=bridge_busy", async (p) => { await settings(p); await p.locator(".studio button").click(); }],
  loading: ["scene=home&phase=downloading", (p) => settings(p, 2)], failed: ["scene=home&phase=failed&error=not_signed", (p) => settings(p, 2)], general: ["scene=home", (p) => settings(p, 3)],
  report: ["scene=home", async (p) => { await settings(p, 3); await p.locator(".switch-row .key").last().click(); }],
  steer: ["scene=working", async (p) => { await open(p); await p.locator("textarea").fill("Yalnız bas"); await p.keyboard.press("Enter"); await p.waitForTimeout(300); if (!(await p.evaluate(() => calls.some((c) => c[0] === "chat.steer" && c[1].text === "Yalnız bas")))) throw new Error("not steered"); }],
  slide: ["scene=risky", async (p) => {
    await open(p);
    const b = await p.locator(".slide").boundingBox(), y = b.y + 30, said = () => p.evaluate(() => calls.filter((c) => c[0] === "chat.answer").length);
    await p.mouse.click(b.x + b.width - 8, y); // a click at the end is not a yes
    await p.mouse.move(b.x + 30, y); await p.mouse.down(); await p.mouse.move(b.x + 150, y, { steps: 8 }); await p.mouse.up(); // nor half a slide
    if (await said()) throw new Error("agreed by accident");
    await p.mouse.move(b.x + 30, y); await p.mouse.down(); await p.mouse.move(b.x + b.width + 20, y, { steps: 20 }); await p.mouse.up();
    if ((await said()) !== 1) throw new Error("the slide does not answer");
  }],
  chats: ["scene=home", (p) => p.locator(".top .tool").nth(0).click()],
  sent: ["scene=home", async (p) => { await p.locator("textarea").fill("Nasıl?"); await p.keyboard.press("Enter"); await p.waitForTimeout(400); if (await p.locator("img[src='x']").count()) throw new Error("text became markup"); if (await p.evaluate(() => document.activeElement.tagName) !== "TEXTAREA") throw new Error("the text field lost the cursor"); }],
  setup: ["scene=setup", null, "setup"],
  stale: ["scene=stale", async (p) => { await p.waitForSelector(".column.foot"); if (!/^Upstroke/.test(await p.locator("h1").innerText())) throw new Error("another view"); }],
  "setup-language": ["scene=setup&lang=tr", async (p) => { await p.locator(".groove button").nth(1).click(); await p.waitForTimeout(200); if (!/^Install/.test(await p.locator("h1").innerText())) throw new Error("still " + await p.locator("h1").innerText()); }, "setup"], "setup-work": ["scene=setup&holdat=connect", setup, "setup"], "setup-account": ["scene=setup", async (p) => { await setup(p); await p.waitForSelector(".services"); }, "setup"],
  "setup-service": ["scene=setup&holdin", async (p) => { await setup(p); await p.locator(".services button").first().click(); await p.waitForTimeout(500); }, "setup"],
  "setup-ready": ["scene=setup&restart", async (p) => { await setup(p); await p.locator(".services button").first().click(); await p.waitForTimeout(1500); }, "setup"],
  "setup-declined": ["scene=setup&fail=permission_declined&at=connect", async (p) => { await setup(p); await p.waitForTimeout(600); }, "setup"],
  "setup-midi": ["scene=setup&fail=midi_slots_full&at=connect", async (p) => { await setup(p); await p.waitForTimeout(600); }, "setup"],
  "setup-nofl": ["scene=setup&fail=fl_studio_not_found&at=find", async (p) => { await setup(p); await p.waitForTimeout(400); }, "setup"],
  bar: ["scene=home", (p) => p.locator(".top .tool").nth(3).click(), "bar"],
  "bar-ask": ["scene=ask", async (p) => { await open(p); await p.setViewportSize({ width: 388, height: 40 }); await p.evaluate(() => document.querySelectorAll(".top .tool")[3].click()); await p.waitForTimeout(100); if (!/^(Yap|Do it)$/.test(await p.locator(".bar .main").innerText())) throw new Error("a short question cannot be answered here"); }, "bar"],
  "bar-exact": ["scene=exact", async (p) => { await open(p); await p.locator(".top .tool").nth(3).click(); await p.waitForTimeout(100); if (/^(Yap|Do it)$/.test(await p.locator(".bar .main").innerText())) throw new Error("approved unseen"); }, "bar"],
  "bar-trick": ["scene=trick", async (p) => { await open(p); await p.locator(".top .tool").nth(3).click(); await p.waitForTimeout(100); if (/^(Yap|Do it)$/.test(await p.locator(".bar .main").innerText())) throw new Error("approved unseen"); }, "bar"],
  "bar-narrow": ["scene=ask", async (p) => { await open(p); await p.setViewportSize({ width: 388, height: 40 }); await p.evaluate(() => document.querySelectorAll(".top .tool")[3].click()); await p.waitForTimeout(100); await p.setViewportSize({ width: 250, height: 40 }); await p.waitForTimeout(200); if (/^(Yap|Do it)$/.test(await p.locator(".bar .main").innerText())) throw new Error("approved unseen"); }, "bar"],
  "bar-risky": ["scene=risky", async (p) => { await open(p); await p.locator(".top .tool").nth(3).click(); }, "bar"],
  "bar-multi": ["scene=multi", async (p) => { await open(p); await p.locator(".top .tool").nth(3).click(); if (await p.locator(".bar .main").innerText() === "Yap") throw new Error("approved unseen"); }, "bar"],
  "bar-work": ["scene=working", async (p) => { await open(p); await p.locator(".top .tool").nth(3).click(); }, "bar"],
};
const sizes = { panel: [440, 800], setup: [640, 460], bar: [388, 40] };

(async () => {
  const server = http.createServer((q, r) => {
    const name = new URL(q.url, "http://x").pathname.slice(1) || "index.html", file = name === "dev.js" ? path.join(__dirname, name) : path.join(root, path.basename(name));
    if (!fs.existsSync(file)) { r.writeHead(404); r.end(); return; }
    r.writeHead(200, { "Content-Type": types[name.split(".").pop()], "Content-Security-Policy": policy });
    r.end(fs.readFileSync(file));
  });
  await new Promise((done) => server.listen(0, "127.0.0.1", done));
  const at = "http://127.0.0.1:" + server.address().port, browser = await chromium.launch();
  let bad = 0;
  for (const [name, [query, steps, kind = "panel"]] of Object.entries(scenes)) for (const look of process.env.LOOK ? [process.env.LOOK] : ["", "theme=light&lang=en"]) {
    if (only && !new RegExp("^(" + only + ")$").test(name)) continue;
    const page = await browser.newPage({ viewport: { width: sizes.panel[0], height: sizes.panel[1] }, deviceScaleFactor: Number(process.env.SCALE ?? 1) }), id = name + (look ? "-light-en" : "");
    const errors = [];
    page.on("console", (m) => m.type() === "error" && !/favicon/.test(m.text() + m.location().url) && errors.push(m.text()));
    page.on("pageerror", (e) => errors.push(String(e.stack)));
    if (kind === "setup") await page.setViewportSize({ width: 640, height: 460 });
    if (name === "unseen") await page.clock.install();
    try {
      await page.goto(at + "/?" + query + (look ? "&" + look : ""));
      await page.waitForSelector("body[data-ready]", { timeout: 5000 });
      await page.waitForTimeout(250);
      page.setDefaultTimeout(4000);
      await steps?.(page);
      await page.setViewportSize({ width: sizes[kind][0], height: sizes[kind][1] });
      await page.waitForTimeout(kind === "panel" && name === "models" ? 1000 : 350);
      const wide = await page.evaluate(() => [...document.querySelectorAll("#app *")].filter((e) => e.getBoundingClientRect().right > innerWidth + 1 && !e.closest(".track, svg, .conceal")).map((e) => e.tagName + "." + e.className).slice(0, 3));
      if (wide.length) errors.push("wider than the window: " + wide);
      const keys = await page.evaluate(() => (document.body.innerText.match(/\b(error|setup|studio|chat|update|general|tool|prop|ask|change)\.[a-zA-Z_]+/g) ?? []).concat(document.body.innerText.match(/\{\w+\}|undefined|NaN/g) ?? []));
      if (keys.length) errors.push("missing words: " + keys);
    } catch (e) { errors.push(String(e).split("\n")[0]); }
    await page.screenshot({ path: path.join(out, id + ".png") });
    if (errors.length) { bad++; console.log(id, errors.join("\n   ")); }
    await page.close();
  }
  await browser.close(); server.close();
  console.log(bad ? bad + " with problems" : "all fine");
  process.exitCode = bad ? 1 : 0;
})();
