# Development

```sh
./check.sh -race     # go vet and go test over every module
./install.sh
```

The tests need no model and no real terminal: they use a fake agent, a fake
client and the tcell simulation screen.

## Releases

A tag `v*` makes a GitHub release (`.github/workflows/release.yml`):

```sh
git tag v0.1.0
git push origin v0.1.0
```

The workflow runs the Go and desktop unit tests. It then builds the binary
for macOS, Linux and Windows on amd64 and arm64, and the macOS app for arm64
and x64, with the tag as the app's version. It publishes them with
`checksums.txt` and notes made from the commits. The app is signed ad hoc,
not notarized; the README says how to open it the first time.

## Code map

The Go code is four modules in one `go.work`, built into one binary:

| Module | What it holds | Requires |
|---|---|---|
| `api` | what the hub and its clients share: the wire types and the API client | nothing |
| `hub` | the hub and everything that runs turns | `api` |
| `tui` | the terminal UI | `api` |
| `cmd/neoharness` | the binary: it joins the hub and the TUI | all three |

The TUI cannot import the hub, and the hub cannot import the TUI: a module
builds only against the modules its go.mod requires. go.work would let such
an import through, so `check.sh` also builds each module without it.

| Package | What it does |
|---|---|
| `cmd/neoharness` | CLI: the `hub` commands, starts the hub in the background, opens the TUI, file lists and `!` commands, locally or over ssh; `architecture_test.go` enforces the import rules |
| `api/model` | shared types; a leaf package |
| `api/hubapi` | the local API client (unix socket, SSE) |
| `api/linediff` | line diff for the artifact merge and diff mode |
| `hub` | the core: queues, turns, state, routing, permissions, slash commands, artifacts |
| `hub/workspace` | disk storage of workspaces, threads, transcripts, artifacts |
| `hub/hubserver` | the local API server |
| `hub/mcpserver` | MCP tools to hub methods |
| `hub/tunnel` | ssh reverse tunnel per remote host |
| `hub/agent` | the agent interface: one `Run` per turn, and a `Provider` per kind that lives as long as the hub |
| `hub/agent/claude` | the Claude Code adapter |
| `hub/prompts` | system prompts and notes for agents |
| `hub/procgroup` | process groups, so a stop ends a turn's children too |
| `tui` | the terminal UI |
| `desktop/` | the macOS app (Electron, React); a hub API client like the TUI, see [desktop.md](desktop.md) |

Import rules, enforced by the modules and by tests:

- `tui` requires only `api`; `hub` requires no `tui`; `api` requires neither.
- The `hub` package imports no adapter, MCP, API server or tunnel.
- `model` and `linediff` are leaves. `workspace` and `hubapi` import only
  `model`.

Keep Claude-specific code in `hub/agent/claude`. The hub and the TUI see
only neutral fields.

To add an agent kind, write an `agent.Provider` in `hub/agent/<kind>`
and add it to `kinds` in `cmd/neoharness/hub.go`. `init.lua` then names it
as an agent's `kind`.

## End-to-end runs on a scratch hub

Do not test on your real data. Run a scratch hub with its own home and port
in a throwaway tmux session, and drive it with `tmux send-keys`:

```sh
T=$(mktemp -d); mkdir -p $T/home $T/dir
cat > $T/home/init.lua <<'EOF'
require("neoharness").setup({ mcp_port = 47999 })
require("neoharness.agents").setup({ claude = { model = "haiku" } })
EOF
tmux new-session -d -s nhe2e -x 160 -y 45
tmux set -t nhe2e remain-on-exit on
tmux respawn-pane -k -c $T/dir -t nhe2e "env NEOHARNESS_HOME=$T/home neoharness"
test -S $T/home/hub.sock || echo "NOT the scratch hub — stop here"
```

- If a hub answers on the real socket, a TUI with the real home uses it.
  Always check that the scratch socket exists before you type.
- The scratch hub runs on after the TUI closes. Stop it when you are done:
  `NEOHARNESS_HOME=$T/home neoharness hub stop`.
- `:new` leaves you in Insert mode.
- Use `send-keys -l` for text with special characters.
