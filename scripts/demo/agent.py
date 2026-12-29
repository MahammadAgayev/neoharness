#!/usr/bin/env python3
"""A scripted agent for the recordings: speaks Claude Code's stream,
edits real files, and asks for permission over the server's MCP tool."""
import json
import sys
import time
import urllib.request

ids = 0
context = 21000


def emit(**record):
    print(json.dumps(record), flush=True)


def tool(name, wait, /, output="", run=None, **args):
    global ids, context
    ids += 1
    context += 2300
    call = f"call{ids}"
    emit(type="assistant", message={
        "content": [{"type": "tool_use", "id": call, "name": name, "input": args}],
        "usage": {"input_tokens": context}})
    if run:
        run()
    time.sleep(wait)
    emit(type="user", message={"content": [
        {"type": "tool_result", "tool_use_id": call, "content": output}]})


def edit(path, old, new, wait=0.7):
    def run():
        with open(path) as f:
            text = f.read()
        assert old in text, old
        with open(path, "w") as f:
            f.write(text.replace(old, new, 1))
    tool("Edit", wait, run=run, file_path=path, old_string=old, new_string=new)


def write(path, text, wait=0.9):
    def run():
        with open(path, "w") as f:
            f.write(text)
    tool("Write", wait, run=run, file_path=path, content=text)


def say(text, end=True):
    emit(type="stream_event", event={"type": "message_start"})
    for i, word in enumerate(text.split(" ")):
        emit(type="stream_event", event={"type": "content_block_delta", "delta": {
            "type": "text_delta", "text": (" " if i else "") + word}})
        time.sleep(0.045)
    emit(type="assistant", message={"content": [{"type": "text", "text": text}]})
    if not end:
        return
    emit(type="result", subtype="success", result=text, modelUsage={
        "demo": {"contextWindow": 400000}}, usage={"input_tokens": context})


def harness(name, /, **args):
    """Calls a tool of the neoharness server, as a real agent does."""
    server = json.loads(sys.argv[sys.argv.index("--mcp-config") + 1])["mcpServers"]["neoharness"]
    headers = {**server["headers"], "Content-Type": "application/json",
               "Accept": "application/json, text/event-stream"}

    def post(body):
        req = urllib.request.Request(server["url"], json.dumps({"jsonrpc": "2.0", **body}).encode(), headers)
        with urllib.request.urlopen(req) as res:
            if res.headers.get("Mcp-Session-Id"):
                headers["Mcp-Session-Id"] = res.headers["Mcp-Session-Id"]
            res.read()
    post({"id": 1, "method": "initialize", "params": {
        "protocolVersion": "2025-03-26", "capabilities": {},
        "clientInfo": {"name": "demo", "version": "1"}}})
    post({"method": "notifications/initialized"})
    post({"id": 2, "method": "tools/call", "params": {
        "name": name, "arguments": args}})


def permit(**args):
    """Blocks until the person answers the card."""
    harness("permission_prompt", tool_name="Bash", input=args)


TESTS = '''import todo


def test_add(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)
    todo.main(["add", "milk"])
    assert todo.load() == ["milk"]


def test_done(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)
    todo.main(["add", "milk"])
    todo.main(["done", "1"])
    assert todo.load() == []
'''


ADD = '        items.append(" ".join(args[1:]))\n'
ADD_DUE = '''        text, _, due = " ".join(args[1:]).partition(" --due ")
        if due:
            text += f" (due {date.fromisoformat(due)})"
        items.append(text)
'''
LIST = '            print(f"{n}. {item}")\n'
LIST_LATE = '''            late = " (due " in item and item[-11:-1] < str(date.today())
            print(f"{n}. {item}" + ("  late" if late else ""))
'''


def turn(prompt):
    if "Cover add and done" in prompt:
        tool("Read", 1.2, "38 lines", file_path="todo.py")
        write("test_todo.py", TESTS, 1.5)
        permit(command="pip install pytest")
        tool("Bash", 1.4, "Successfully installed pytest", command="pip install pytest")
        tool("Bash", 1.6, "2 passed in 0.03s", command="pytest -q")
        say("Both tests pass. I found one bug: `done 0` removes the **last** task, "
            "because Python reads index `-1` as the end of the list.")
    elif "@builder" in prompt:
        tool("mcp__neoharness__read_session", 1.8, "builder adds due dates",
             run=lambda: harness("read_session", name="builder", tail=20), name="builder", tail=20)
        tool("Read", 1.4, "42 lines", file_path="todo.py")
        say("`builder` is adding due dates now. After that, I would build:\n\n"
            "1. **Fix `done 0`**: it drops the last task\n"
            "2. **Weekly tasks**: reuse the due date\n"
            "3. **Sort by date**: once `builder` is done")
    elif "mark late" in prompt:
        say("I will keep the date with each task, then mark the late ones in the list.", end=False)
        tool("Read", 1.6, "38 lines", file_path="todo.py")
        edit("todo.py", "import sys\n", "import sys\nfrom datetime import date\n", 1.6)
        edit("todo.py", ADD, ADD_DUE, 3)
        edit("todo.py", LIST, LIST_LATE, 4)
        tool("Bash", 4, "1. pay rent (due 2026-12-01)  late", command="python todo.py list")
        write("test_todo.py", TESTS, 6)
        tool("Bash", 6, "2 passed in 0.03s", command="pytest -q")
        say("Done. Try it:\n\n"
            "- `add pay rent --due 2026-12-01` keeps the date\n"
            "- `list` shows `late` after an overdue task")
    elif "every Python" in prompt:
        for v in ("3.11", "3.12", "3.13"):
            tool("Bash", 2.2, "2 passed", command=f"uv run -p {v} pytest -q")
        say("All green on Python 3.11, 3.12 and 3.13.")
    elif "due date" in prompt:
        tool("Read", 0.9, "38 lines", file_path="todo.py")
        edit("todo.py", "import sys\n", "import sys\nfrom datetime import date\n")
        edit("todo.py", ADD, ADD_DUE, 1.0)
        tool("Bash", 0.9, "1. buy milk (due 2027-01-15)", command="python todo.py list")
        say("`add` now takes a due date:\n\n"
            "- `add buy milk --due 2027-01-15` saves the date with the task\n"
            "- a date that does not exist stops with an error\n\n"
            "Tasks without `--due` work as before.")
    else:
        tool("Read", 0.8, "42 lines", file_path="todo.py")
        edit("todo.py", "        items.pop(int(args[1]) - 1)\n",
             "        n = int(args[1])\n"
             "        if not 1 <= n <= len(items):\n"
             '            sys.exit(f"no task {n}")\n'
             "        items.pop(n - 1)\n", 1.0)
        say("Fixed. `done` now refuses a number that is not on the list.")


emit(type="system", subtype="init", model="demo")
for line in sys.stdin:
    record = json.loads(line)
    if record.get("type") == "user":
        turn(json.dumps(record["message"]))
