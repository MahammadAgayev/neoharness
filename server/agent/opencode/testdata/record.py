#!/usr/bin/env python3
"""Records edit-turn.ndjson: what `opencode acp` sends during one turn that
runs `git status`, reads a file and edits it, so the adapter is tested against
opencode's real wire format.

It runs in a new git repo in a temp folder, with a separate opencode store
(OPENCODE_DB), so the recording lands in no one's session list. Each
permission is allowed. Only the agent's lines during the prompt are kept; the
folder becomes /work and the session id ses_test. The command list is left
out, as it names the machine's own commands and plugins.

    OPENCODE_CMD="opencode" python3 -I record.py
"""
import json, os, shlex, shutil, subprocess, sys, tempfile, threading, time

here = os.path.dirname(os.path.abspath(__file__))
cmd = shlex.split(os.environ.get("OPENCODE_CMD", "opencode")) + ["acp"]
work = os.path.realpath(tempfile.mkdtemp(prefix="nhoc"))
subprocess.run(["git", "init", "-q"], cwd=work, check=True)
with open(os.path.join(work, "notes.txt"), "w") as f:
    f.write("hello\nworld\n")
env = dict(os.environ, OPENCODE_DB=os.path.join(work, ".opencode.db"),
           OPENCODE_CONFIG_CONTENT=json.dumps({"agent": {"neoharness": {
               "description": "a neoharness session", "mode": "primary",
               "permission": {"*": "allow", "bash": "ask", "edit": "ask"}}}}))
p = subprocess.Popen(cmd, cwd=work, env=env, text=True, bufsize=1,
                     stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
replies, kept, recording = {}, [], [False]

def send(m):
    p.stdin.write(json.dumps(m) + "\n")
    p.stdin.flush()

def read():
    for line in p.stdout:
        m = json.loads(line)
        if m.get("method") == "session/update" and m["params"]["update"].get("sessionUpdate") == "available_commands_update":
            continue
        if recording[0]:
            kept.append(line.rstrip("\n"))
        if m.get("method") == "session/request_permission":
            send({"jsonrpc": "2.0", "id": m["id"], "result": {"outcome": {"outcome": "selected", "optionId": "once"}}})
        elif "id" in m and "method" not in m:
            replies[m["id"]] = m

threading.Thread(target=read, daemon=True).start()

def call(i, method, params, wait=240):
    send({"jsonrpc": "2.0", "id": i, "method": method, "params": params})
    end = time.time() + wait
    while i not in replies and time.time() < end:
        time.sleep(0.1)
    if i not in replies:
        sys.exit(f"no answer to {method}")
    return replies[i]

call(1, "initialize", {"protocolVersion": 1, "clientCapabilities": {}})
sid = call(2, "session/new", {"cwd": work, "mcpServers": []})["result"]["sessionId"]
call(3, "session/set_config_option", {"sessionId": sid, "configId": "mode", "value": "neoharness"})
call(4, "session/set_config_option", {"sessionId": sid, "configId": "model", "value": "anthropic/claude-haiku-5-5"})
recording[0] = True
call(5, "session/prompt", {"sessionId": sid, "prompt": [{"type": "text", "text":
    "Run `git status`. Then read notes.txt and change the word world to there. Then say done."}]})
p.terminate()

out = os.path.join(here, "edit-turn.ndjson")
with open(out, "w") as f:
    for line in kept:
        f.write(line.replace(work, "/work").replace(sid, "ses_test") + "\n")
shutil.rmtree(work, ignore_errors=True)
print(len(kept), "lines in", out)
