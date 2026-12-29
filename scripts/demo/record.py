#!/usr/bin/env python3
"""Records the real neoharness on a scratch server with a scripted agent, in a
tmux of its own: the screen's text and colors over time.

  python3 scripts/demo/record.py page   the landing page's docs/demo/demo.js
  python3 scripts/demo/record.py gif    the README's docs/demo/demo.gif

Needs go, git, tmux and python3; the GIF also Chrome, node 22 and ffmpeg."""
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import threading
import time

REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
BG, FG = "#232136", "#ebe9f8"
# The scratch folder shows on the screen; the page shows SHOWN, of the same width.
SHOWN = "/home/you/projects/demo"
TMP = os.path.realpath("/tmp")
D = tempfile.mkdtemp(prefix="n" * (len(SHOWN) - len(TMP) - 9), dir=TMP)
HOME, DIR = f"{D}/home", f"{D}/todo"
ENV = {k: v for k, v in os.environ.items()
       if k not in ("TMUX", "TMUX_PANE", "NO_COLOR") and not k.startswith("NEOHARNESS")}
ENV.update(NEOHARNESS_HOME=HOME, PATH=f"{D}:{ENV['PATH']}", COLORTERM="truecolor",
           TERM="xterm-256color", LANG="en_US.UTF-8", PS1="$ ")


if sys.argv[1:] not in (["page"], ["gif"]):
    sys.exit(__doc__)
GIF = sys.argv[1] == "gif"
COLS, ROWS = 96, 20 if GIF else 26


def sh(*args, **kw):
    return subprocess.run(args, check=True, env=ENV, text=True, capture_output=True, **kw).stdout


def tmux(*args):
    return sh("tmux", "-L", f"nh-{sys.argv[1]}", "-f", "/dev/null", *args)


# --- the screen as styled runs

def style(codes, cur):
    i = 0
    while i < len(codes):
        c = codes[i]
        if c == 0:
            cur = {}
        elif c in (1, 2, 3, 4, 7, 9):
            cur = {**cur, c: True}
        elif c in (22, 23, 24, 27, 29):
            cur = {k: v for k, v in cur.items() if k not in {22: (1, 2), 23: (3,), 24: (4,), 27: (7,), 29: (9,)}[c]}
        elif c in (38, 48):
            key = "fg" if c == 38 else "bg"
            if codes[i + 1] != 2:
                raise SystemExit(f"a color that is not truecolor: {codes}")
            cur = {**cur, key: "#%02x%02x%02x" % tuple(codes[i + 2:i + 5])}
            i += 4
        elif c in (39, 49):
            cur = {k: v for k, v in cur.items() if k != ("fg" if c == 39 else "bg")}
        i += 1
    return cur


def css(s):
    fg, bg = s.get("fg", FG), s.get("bg", "")
    if s.get(7):
        fg, bg = bg or BG, fg
    out = [] if fg == FG else [f"color:{fg}"]
    if bg:
        out.append(f"background:{bg}")
    for k, v in ((1, "font-weight:700"), (2, "opacity:.6"), (3, "font-style:italic"),
                 (4, "text-decoration:underline"), (9, "text-decoration:line-through")):
        if s.get(k):
            out.append(v)
    return ";".join(out)


styles, rows = {}, {}


def index(table, key):
    return table.setdefault(key, len(table))


def parse(screen):
    """Each row is an id in rows: a tuple of (style id, text)."""
    out, cur = [], {}
    for line in screen.split("\n")[:ROWS]:
        runs = []
        for part in re.split(r"(\x1b\[[0-9;:]*m)", line):
            if part.startswith("\x1b["):
                cur = style([int(x or 0) for x in re.split("[;:]", part[2:-1])], cur)
            elif part:
                part = part.replace("\x0f", "").replace("\x0e", "")
                sid = index(styles, css(cur))
                if runs and runs[-1][0] == sid:
                    runs[-1] = (sid, runs[-1][1] + part)
                else:
                    runs.append((sid, part))
        out.append(index(rows, tuple(runs)))
    return out + [index(rows, ())] * (ROWS - len(out))


frames, scenes, stills = [], [], {}
lock, stop, t0 = threading.Lock(), threading.Event(), 0.0


def snap():
    with lock:
        out = tmux("display", "-p", "-t", "p", "#{cursor_x} #{cursor_y} #{cursor_flag} #{cursor_shape}",
                   ";", "capture-pane", "-epN", "-t", "p")
        head, screen = out.split("\n", 1)
        x, y, on, *shape = head.split(" ")
        cursor = [int(x), int(y), 0 if on == "0" else 2 if shape and shape[0] == "bar" else 1]
        frame = [parse(screen), cursor]
        if not frames or frames[-1][1:] != frame:
            frames.append([round(time.time() - t0, 2), *frame])


def record():
    while not stop.is_set():
        snap()
        time.sleep(0.03)


def text():
    return tmux("capture-pane", "-p", "-t", "p")


def wait(pattern, timeout=25):
    end = time.time() + timeout
    while not re.search(pattern, text()):
        if time.time() > end:
            raise SystemExit(f"no {pattern!r} on the screen:\n{text()}")
        time.sleep(0.05)


def keys(*names, pause=0.35):
    for name in names:
        tmux("send-keys", "-t", "p", name)
        time.sleep(pause)


def typed(words, enter=True, delay=0.032):
    for c in words:
        tmux("send-keys", "-t", "p", "-l", c)
        time.sleep(delay)
    time.sleep(0.3)
    if enter:
        keys("Enter")


def scene(name):
    scenes.append([name, round(time.time() - t0, 2)])


def still(name):
    """Marks this moment as a picture for the page."""
    snap()
    stills[name] = len(frames) - 1


def story():
    scene("split")
    typed("neoharness")
    wait("write to builder")
    time.sleep(0.5)
    keys("i")
    typed("Add a due date to tasks")
    wait("Read")
    keys("Escape")
    typed(":vsplit")
    typed(":open tests Cover add and done with tests")
    wait("tests .*running")
    wait("work as before")
    wait("waiting")
    time.sleep(1.4)

    scene("approve")
    time.sleep(0.6)
    keys("]", "q", pause=0.1)
    wait("pip install pytest")
    time.sleep(1.2)
    still("approve")
    keys("Space", "a", pause=0.15)
    wait("end of the list")
    time.sleep(2)

    scene("review")
    typed(":only")
    typed(":diff")
    wait("todo.py")
    time.sleep(0.5)
    typed("/todo.py")
    keys("=")
    wait("fromisoformat")
    time.sleep(0.8)
    typed("/items.pop")
    time.sleep(0.4)
    keys("V", "g", "a")
    typed("done 0 removes the last task. Refuse it.")
    wait("1 comment to send")
    time.sleep(1.2)
    still("review")
    typed(":comments send")
    wait("send 1 comment to")
    time.sleep(1)
    typed("bui")
    wait("builder is done")
    time.sleep(1.2)
    typed(":diff!")
    wait("no task")
    time.sleep(2.2)
    keys("Space", pause=0.6)
    keys("p", pause=0.3)
    keys("s", pause=0.8)
    typed("bui")
    wait("refuses a number")
    time.sleep(2)

    scene("leave")
    keys("i")
    typed("Run the tests on every Python we support")
    wait("3.11")
    keys("Escape")
    typed(":qa")
    time.sleep(0.6)
    typed("neoharness ls")
    time.sleep(2)
    still("leave")
    time.sleep(3)
    typed("neoharness")
    wait("All green")
    time.sleep(2.5)


def gif_story():
    typed("neoharness")
    wait("write to builder")
    time.sleep(1.2)
    keys("i")
    typed("Add due dates, and mark late tasks", enter=False)
    keys("Enter")
    wait("Edit todo.py")
    time.sleep(2.5)
    keys("Escape", pause=0.7)
    keys("Space", pause=0.7)  # the app shows an unfinished command
    keys("s", pause=0.1)
    wait("running · 1")
    time.sleep(2.5)
    typed(":open planner")
    wait("write to planner")
    time.sleep(0.8)
    typed("Read @builder and plan what to build next", enter=False)
    keys("Enter")
    wait("done [0-9:]+ [AP]M")
    time.sleep(2.5)
    keys("Escape", pause=0.7)
    keys("C-o", pause=0.1)
    wait("idle · 1")
    time.sleep(1.8)
    keys("C-w", pause=0.7)
    keys("h", pause=0.1)
    wait("idle · 2")
    time.sleep(2)


def main():
    global t0
    os.makedirs(HOME)
    os.makedirs(DIR)
    shutil.copy(f"{REPO}/scripts/demo/agent.py", D)
    with open(f"{HOME}/init.lua", "w") as f:
        f.write('neoharness.use("recap", false)\n'
                'require("neoharness").setup({ agent = "claude" })\n'
                'require("neoharness.agents").setup({ claude = { command = "python3 ../agent.py", model = "demo" } })\n')
    shutil.copy(f"{REPO}/scripts/demo/todo.py", DIR)
    sh("go", "build", "-o", f"{D}/neoharness", "./cmd/neoharness", cwd=REPO)
    sh("git", "init", "-qb", "main", cwd=DIR)
    sh("git", "add", ".", cwd=DIR)
    sh("git", "-c", "user.name=demo", "-c", "user.email=demo@example.com", "commit", "-qm", "init", cwd=DIR)
    tmux("new-session", "-d", "-s", "p", "-x", str(COLS), "-y", str(ROWS), "-c", DIR, "sh")
    tmux("set", "-g", "status", "off")
    tmux("set", "-g", "default-terminal", "tmux-256color")
    tmux("set", "-as", "terminal-features", ",*:RGB")
    tmux("set", "-g", "escape-time", "0")
    tmux("respawn-pane", "-k", "-c", DIR, "-t", "p", "env TERM=tmux-256color COLORTERM=truecolor sh")
    time.sleep(0.5)
    t0 = time.time()
    recorder = threading.Thread(target=record)
    recorder.start()
    try:
        gif_story() if GIF else story()
    finally:
        stop.set()
        recorder.join()
    save()


def save():
    # A frame is [seconds, cursor, row, id, row, id...]: only the rows that changed.
    packed, last = [], [None] * ROWS
    for at, screen, cursor in frames:
        changed = [v for i, r in enumerate(screen) if r != last[i] for v in (i, r)]
        packed.append([at, cursor, *changed])
        last = screen
    data = {"cols": COLS, "rows": ROWS, "scenes": scenes, "stills": stills, "styles": list(styles),
            "lines": [[v for run in r for v in run] for r in rows], "frames": packed}
    out = json.dumps(data, ensure_ascii=False, separators=(",", ":"))
    out = out.replace(D, SHOWN)
    if GIF:
        with open(f"{D}/gif.json", "w") as f:
            f.write(out)
        subprocess.run(["node", f"{REPO}/scripts/demo/gif.mjs", f"{D}/gif.json", f"{REPO}/docs/demo/demo.gif"], check=True)
    else:
        with open(f"{REPO}/docs/demo/demo.js", "w") as f:
            f.write(f"window.demo={out}\n")
    print(f"{len(frames)} frames, {len(rows)} rows, {len(out) // 1024} KB, {frames[-1][0]:.0f} s")
    print(scenes, stills)


try:
    main()
finally:
    subprocess.run(["tmux", "-L", f"nh-{sys.argv[1]}", "kill-server"], capture_output=True)
    if os.path.exists(f"{HOME}/server.sock"):
        subprocess.run([f"{D}/neoharness", "server", "stop"], env=ENV, capture_output=True)
    shutil.rmtree(D, ignore_errors=True)
