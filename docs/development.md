# Development

```sh
./scripts/check.sh -race     # go vet and go test over every module
./scripts/install.sh
```

The tests need no model and no real terminal: they use a fake agent, a fake
client and the tcell simulation screen.

## GitHub Actions

Pull requests and pushes to `main` run `./scripts/check.sh` on Linux and macOS and
build the CLI on Windows.

The landing page is [`docs/index.html`](index.html). Preview it locally by
opening the file in a browser. The `pages` workflow publishes the page and
its demo when either changes on `main`. In the repository's **Settings →
Pages**, set **Source** to **GitHub Actions** before the first deploy. Run
the `pages` workflow manually if the page was unchanged when Pages was enabled.

## Releases

A tag `v*` makes a GitHub release (`.github/workflows/release.yml`):

```sh
git tag v0.1.0
git push origin v0.1.0
```

To run it manually, open [Actions → release](https://github.com/MahammadAgayev/neoharness/actions/workflows/release.yml),
click **Run workflow**, choose a branch (usually `main`), and enter a version
tag such as `v0.1.0`. If the tag exists, the workflow builds that tag. If
it is new, the workflow tags the selected commit after the tests and builds pass.

The workflow runs the tests. It then builds the binary for macOS, Linux and
Windows on amd64 and arm64, and publishes them with `checksums.txt` and notes
made from the commits.

## Code map

The Go code is five modules in one `go.work`, built into one binary:

| Module | What it holds | Requires |
|---|---|---|
| `api` | what the server and its clients share: the wire types and the API client | nothing |
| `plugins` | the built-in Lua plugins | nothing |
| `server` | the server and everything that runs turns | `api`, `plugins` |
| `tui` | the terminal UI | `api` |
| `cmd/neoharness` | the binary: it joins the server and the TUI | all of them |

The TUI cannot import the server, and the server cannot import the TUI: a module
builds only against the modules its go.mod requires. go.work would let such
an import through, so `scripts/check.sh` also builds each module without it.

| Package | What it does |
|---|---|
| `cmd/neoharness` | CLI: the `server` commands, starts the server in the background, opens the TUI, file lists and `!` commands; `architecture_test.go` enforces the import rules |
| `api/model` | shared types; a leaf package |
| `api/serverapi` | the local API client (unix socket, SSE) |
| `api/linediff` | line diff for the artifact merge and diff mode |
| `api/luaapi` | the server's `neoharness` Lua table, modules, and conversion of Lua values to Go and TUI configuration data |
| `api/render` | runs a plugin's renderer (`plugins/markdown.lua`) in a Lua state of its own; `tui/docview.go` draws its marks and `neovim-plugins/` does the same in Neovim |
| `api/md` | markdown headings and code fences, so the server and the TUI read a document the same way |
| `api/oneline` | one line of a text: its first line, or all of it cut to a length |
| `server` | the core: queues, turns, state, routing, permissions, slash commands, artifacts |
| `server/workspace` | disk storage of workspaces, sessions, transcripts, artifacts |
| `server/apiserver` | the local API server |
| `server/mcpserver` | MCP tools to server methods |
| `server/agent` | the agent interface: one `Run` per turn, and a `Provider` per kind that lives as long as the server |
| `server/agent/claude` | the Claude Code adapter |
| `server/agentproc` | an agent CLI as one process per conversation that speaks JSON lines, and the pool that keeps it between turns |
| `server/prompts` | system prompts and notes for agents |
| `server/procgroup` | process groups, so a stop ends a turn's children too |
| `tui` | the terminal UI |

Import rules, enforced by the modules and by tests:

- `tui` requires only `api`; `server` requires `api` and `plugins`, no `tui`; `api` requires neither. Of outside modules, `api` requires only gopher-lua, for `api/luaapi` and `api/render`.
- The `server` package imports no adapter, MCP or API server.
- Only `cmd/neoharness` imports an adapter (`server/agent/<kind>`). An adapter
  imports only `server/agent`, `server/agentproc`, `server/procgroup`,
  `api/linediff` and `api/oneline`.
- `model` and `linediff` are leaves. `workspace` and `serverapi` import only
  `model`.

Keep Claude-specific code in `server/agent/claude`. The server and the TUI see
only neutral fields.

To add an agent kind, write an `agent.Provider` in `server/agent/<kind>`
and add it to `kinds` in `cmd/neoharness/serve.go`. `init.lua` then names it
as an agent's `kind`. A CLI that makes its own conversation ids returns the
id in `Result.Conversation`, and returns `Lost` for an id it did not make. A
CLI that asks before a tool call over its own protocol asks the person
through `Request.Permit`; `agent.CommandScope`, `FolderScope` and `ReadOnly`
give it the same rules as Claude's. A CLI that asks over the MCP
`permission_prompt` tool, as Claude does, gives `mcpserver.Handler` an
`agent.PermissionPrompt`.

## End-to-end runs on a scratch server

Do not test on your real data. Run a scratch server with its own home in a throwaway tmux session, and drive it with `tmux send-keys`:

```sh
T=$(mktemp -d); mkdir -p $T/home $T/dir
cat > $T/home/init.lua <<'EOF'
require("neoharness.agents").setup({ claude = { model = "haiku" } })
EOF
tmux new-session -d -s nhe2e -x 160 -y 45
tmux set -t nhe2e remain-on-exit on
tmux respawn-pane -k -c $T/dir -t nhe2e "env NEOHARNESS_HOME=$T/home neoharness"
test -S $T/home/server.sock || echo "NOT the scratch server — stop here"
```

- If a server answers on the real socket, a TUI with the real home uses it.
  Always check that the scratch socket exists before you type.
- The scratch server runs on after the TUI closes. Stop it when you are done:
  `NEOHARNESS_HOME=$T/home neoharness server stop`.
- Use `send-keys -l` for text with special characters.
