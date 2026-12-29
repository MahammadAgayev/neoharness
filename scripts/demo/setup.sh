#!/bin/sh
# Records the demo with a scratch server and a scripted agent.
set -eu
cd "$(dirname "$0")/../.."
repo=$PWD
D=$(mktemp -d /tmp/neoharness-demo.XXXXXX)
export NEOHARNESS_HOME="$D/home"
cleanup() {
    if [ -S "$NEOHARNESS_HOME/server.sock" ]; then
        "$D/neoharness" server stop
    fi
    rm -rf "$D"
}
trap cleanup EXIT
mkdir -p "$D/home" "$D/todo"
cp scripts/demo/agent.sh "$D/agent.sh"
cat > "$D/home/init.lua" <<'EOF'
neoharness.o.chat_layout = "turns"
require("neoharness").setup({ agent = "claude" })
require("neoharness.agents").setup({ claude = { command = "sh ../agent.sh", model = "demo" } })
EOF
go build -o "$D/neoharness" ./cmd/neoharness
cat > "$D/todo/todo.py" <<'EOF'
"""A tiny todo list kept in todo.txt."""
import sys

FILE = "todo.txt"


def load():
    try:
        with open(FILE) as f:
            return [line.rstrip("\n") for line in f]
    except FileNotFoundError:
        return []


def save(items):
    with open(FILE, "w") as f:
        f.write("".join(i + "\n" for i in items))


def main(args):
    items = load()
    if not args or args[0] == "list":
        for n, item in enumerate(items, 1):
            print(f"{n}. {item}")
    elif args[0] == "add":
        items.append(" ".join(args[1:]))
        save(items)
    elif args[0] == "done":
        items.pop(int(args[1]) - 1)
        save(items)


if __name__ == "__main__":
    main(sys.argv[1:])
EOF
cd "$D/todo"
git init -q
git add .
git -c user.name=demo -c user.email=demo@example.com commit -qm init

cd "$D"
vhs "$repo/docs/demo/demo.tape"
test -s demo.gif
cp demo.gif "$repo/docs/demo/demo.gif"
