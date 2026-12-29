// Draws a recording of record.py as a GIF: node gif.mjs in.json out.gif
import { execFileSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

const [input, output] = process.argv.slice(2);
const demo = JSON.parse(fs.readFileSync(input, "utf8"));
const chrome = process.env.CHROME || (process.platform === "darwin"
  ? "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" : "google-chrome");
const W = 1000, H = 508, HOLD = 3, KEY = 1.8; // KEY: seconds a key stays in the strip
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "nh-gif-"));

const html = `<!doctype html><meta charset="utf-8"><style>
  body { margin: 0; width: ${W}px; height: ${H}px; background: #fdf3ec; font: 17px/22px Menlo, "DejaVu Sans Mono", monospace; overflow: hidden; }
  #term { box-sizing: border-box; height: 452px; padding: 6px 12px; background: #232136; color: #ebe9f8; }
  #screen { position: relative; }
  #screen div { height: 22px; white-space: pre; }
  #screen span, #screen i { display: inline-block; height: 22px; vertical-align: top; }
  #screen i { width: var(--ch); font-style: normal; text-align: center; }
  .bar { background: linear-gradient(currentColor, currentColor) no-repeat 0 0 / 22% 100%; }
  .rule { background: linear-gradient(currentColor, currentColor) no-repeat 50% 0 / 1px 100%; }
  #cursor { position: absolute; top: 0; left: 0; background: #ebe9f8; }
  #keys { display: flex; align-items: center; gap: 10px; height: 56px; padding-left: 20px; }
  kbd { font: 600 17px/1 Menlo, "DejaVu Sans Mono", monospace; padding: 8px 12px; border-radius: 7px; color: #fdf3ec; background: #4d3a33; }
  kbd.old { opacity: .45; }
</style><div id="term"><div id="screen"></div></div><div id="keys"></div><script>
  const demo = ${JSON.stringify(demo).replace(/</g, "\\u003c")};
  const screen = document.getElementById("screen"), keys = document.getElementById("keys");
  const probe = screen.appendChild(document.createElement("span"));
  probe.textContent = "0".repeat(100);
  const ch = probe.getBoundingClientRect().width / 100;
  screen.style.setProperty("--ch", ch + "px");
  probe.remove();
  const glyphs = { "│": "rule", "┃": "bar", "▎": "bar" };
  function row(id) {
    const div = document.createElement("div"), runs = demo.lines[id];
    for (let i = 0; i < runs.length; i += 2) {
      const span = div.appendChild(document.createElement("span"));
      span.style.cssText = demo.styles[runs[i]];
      for (const part of runs[i + 1].match(/[ -~]+|[^ -~]/gu) || []) {
        if (part >= " " && part <= "~") { span.append(part); continue; }
        const g = span.appendChild(document.createElement("i"));
        if (glyphs[part]) g.className = glyphs[part]; else g.textContent = part;
      }
    }
    return div;
  }
  for (let i = 0; i < demo.rows; i++) screen.append(document.createElement("div"));
  const cursor = screen.appendChild(document.createElement("span"));
  cursor.id = "cursor";
  function draw(n, shown) {
    if (n !== null) {
      const f = demo.frames[n];
      for (let i = 2; i < f.length; i += 2) screen.children[f[i]].replaceWith(row(f[i + 1]));
      const [x, y, shape] = f[1];
      cursor.style.cssText = "display:" + (shape ? "" : "none") + ";left:" + x * ch + "px;top:" + y * 22 + "px;width:"
        + (shape === 2 ? "2px" : ch + "px") + (shape === 2 ? "" : ";mix-blend-mode:difference");
    }
    keys.replaceChildren(...shown.map((label, i) => {
      const k = document.createElement("kbd");
      k.textContent = label;
      if (i < shown.length - 1) k.className = "old";
      return k;
    }));
  }
</script>`;
fs.writeFileSync(`${tmp}/gif.html`, html);

const browser = spawn(chrome, ["--headless=new", "--remote-debugging-port=0", `--user-data-dir=${tmp}/profile`,
  "--no-first-run", "--force-color-profile=srgb", `file://${tmp}/gif.html`], { stdio: ["ignore", "ignore", "pipe"] });
try {
  const port = await new Promise((ok) => {
    let log = "";
    browser.stderr.on("data", (d) => { const m = (log += d).match(/ws:\/\/[^:]+:(\d+)/); if (m) ok(m[1]); });
  });
  let tab;
  while (!(tab = (await (await fetch(`http://127.0.0.1:${port}/json`)).json()).find((t) => t.url.endsWith("gif.html")))) {}
  const ws = new WebSocket(tab.webSocketDebuggerUrl), waiting = {};
  await new Promise((ok) => { ws.onopen = ok; });
  ws.onmessage = (e) => { const m = JSON.parse(e.data); waiting[m.id]?.(m); };
  let id = 0;
  const call = (method, params) => new Promise((ok, fail) => {
    waiting[++id] = (m) => (m.error || m.result.exceptionDetails ? fail(new Error(JSON.stringify(m))) : ok(m.result));
    ws.send(JSON.stringify({ id, method, params }));
  });
  await call("Emulation.setDeviceMetricsOverride", { width: W, height: H, deviceScaleFactor: 1, mobile: false });
  while (!(await call("Runtime.evaluate", { expression: "typeof draw === 'function'" })).result.value) {}

  // A picture for each moment the screen or the strip changes, at most 12 a second.
  const last = demo.frames.at(-1)[0];
  const times = [...new Set([...demo.frames.map((f) => f[0]), ...demo.keys.flatMap(([t]) => [t, t + KEY])]
    .map((t) => Math.round(t * 12) / 12))].sort((a, b) => a - b);
  let next = 0, list = "", file;
  for (const [i, t] of times.entries()) {
    for (; next < demo.frames.length && Math.round(demo.frames[next][0] * 12) / 12 <= t; next++) {
      await call("Runtime.evaluate", { expression: `draw(${next}, [])` });
    }
    const shown = demo.keys.filter(([at]) => Math.round(at * 12) / 12 <= t && t < Math.round((at + KEY) * 12) / 12).map(([, k]) => k);
    await call("Runtime.evaluate", { expression: `draw(null, ${JSON.stringify(shown)})` });
    const { data } = await call("Page.captureScreenshot", { format: "png" });
    file = `${tmp}/${String(i).padStart(4, "0")}.png`;
    fs.writeFileSync(file, Buffer.from(data, "base64"));
    const until = times[i + 1] ?? Math.max(t, last) + HOLD;
    list += `file '${file}'\nduration ${(until - t).toFixed(3)}\n`;
  }
  fs.writeFileSync(`${tmp}/list.txt`, `${list}file '${file}'\n`);
  ws.close();
  execFileSync("ffmpeg", ["-v", "error", "-y", "-f", "concat", "-safe", "0", "-i", `${tmp}/list.txt`, "-fps_mode", "vfr", "-vf",
    "split[a][b];[a]palettegen=max_colors=64:stats_mode=full[p];[b][p]paletteuse=dither=none:diff_mode=rectangle", output]);
  console.log(`${times.length} pictures, ${Math.round(fs.statSync(output).size / 1024)} KB`);
} finally {
  browser.kill();
  await new Promise((ok) => (browser.exitCode === null && browser.signalCode === null ? browser.on("exit", ok) : ok()));
  fs.rmSync(tmp, { recursive: true, force: true, maxRetries: 5 });
}
