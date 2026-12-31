# Development

```sh
./scripts/check.sh -race     # go vet, go test and go build over all packages
./scripts/install.sh         # builds to ~/.local/bin; on Windows, .\scripts\install.ps1
```

The tests need no model and no real terminal: they use a fake agent, a fake
client and the tcell simulation screen.

## GitHub Actions

Pull requests and pushes to `main` run `./scripts/check.sh` on Linux and macOS and
build the CLI on Windows. They also run the release installers.

The landing page is [`docs/index.html`](index.html). Preview it locally by
opening the file in a browser. Its terminal plays
[`docs/demo/demo.js`](demo/demo.js), a recording of the real app with a
scripted agent; `python3 scripts/demo/record.py page` records it again in
about a minute, and `record.py gif` makes the README's GIF. The `pages` workflow publishes the page and
its demo when either changes on `main`, with the release installers
[`install.sh`](install.sh) and [`install.ps1`](install.ps1), which the
README and the page tell people to run. In the repository's **Settings →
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

The root `go.mod` covers the whole application. `cmd/neoharness` joins the
server and the TUI into one binary. Go keeps packages in `internal/` private
to this repository. The built-in Lua plugins live in `internal/lua/builtin/`.

| Package directory | What it does |
|---|---|
| `cmd/neoharness` | CLI: starts the server, opens the TUI, and runs the `server` and `!` commands |
| `internal/app` | the client: the event loop, the server's state, `:` commands, the mouse, and what the screen shows |
| `internal/app/markdown` | runs the optional Markdown renderer plugin in a Lua state of its own; `internal/styled/docview.go` draws its marks. The plugin under `neovim-plugins/` is for Neovim |
| `internal/editor` | Neovim's part: windows and their layout, modes, keys, motions and operators over buffers. It knows no server, and asks the app through its own `Host` interface |
| `internal/buffers` | what a window can show: an open file, a chat, git's changes, help, or a plugin's lines. A buffer knows its data and draws itself as lines |
| `internal/buffers/internal/fileio` | reads and writes local editor files, preserving permissions and line endings |
| `internal/buffers/internal/outline` | Markdown headings and code fences for the file editor |
| `internal/styled` | text with colors for a terminal: spans, lines, the theme, and Markdown and JSON drawn as lines |
| `internal/tui` | the terminal only: the screen, the event queue, and the clipboard. It knows no buffer, window or session |
| `internal/client` | the local API client and the request paths it shares with the server |
| `internal/server` | runs turns and coordinates state changes, persistence, and updates |
| `internal/server/entities` | workspace and session state, and rules for resolving, reopening, and accepting messages |
| `internal/server/store` | disk storage of workspaces, sessions and transcripts |
| `internal/server/apiserver` | handles requests from `internal/client` |
| `internal/server/mcpserver` | MCP tools to server methods |
| `internal/server/agent` | the agent interface: one `Run` per turn, and a `Provider` per kind that lives as long as the server |
| `internal/server/agent/claude` | the Claude Code adapter |
| `internal/server/agentproc` | an agent CLI as one process per conversation that speaks JSON lines, and the pool that keeps it between turns |
| `internal/server/prompts` | system prompts and notes for agents |
| `internal/server/procgroup` | process groups, so a stop ends a turn's children too |
| `internal/scripting` | what a plugin, the shell and a key can ask of the server: sessions, projects, permissions, state, the journal, buffers. It also turns session updates into the named events of Lua and `neoharness events`. It knows no Lua, and asks the server through its own `Server` interface |
| `internal/lua` | the Lua engine: runs `init.lua` and the plugins, gives them the API as the `neoharness` table, and converts values between Lua and Go |
| `internal/lua/builtin` | the built-in plugins, Lua files only |
| `internal/shared/protocol` | shared data: session views, updates, transcript entries, and plugin messages |
| `internal/shared/options` | workspace option definitions, validation, and display values |
| `internal/shared/actionargs` | parse and check arguments to actions |
| `internal/shared/linediff` | line diff for file conflict views and tool output |
| `internal/shared/oneline` | one line of a text: its first line, or all of it cut to a length |

`entities.Session` decides whether a message can reopen a session. The server
holds the lock, cancels work when needed, and saves and publishes the result.
The store saves the entity's state. Timers and running agents stay in the server,
and `protocol.SessionView` is what clients see.

Import rules, checked in `cmd/neoharness/architecture_test.go`:

- The app and server cannot import each other. `shared` is only a folder, for
  packages that both sides use. They import nothing of ours outside it.
- Plugins are built in layers too: `scripting`, then `lua`, then the files in
  `lua/builtin`. None of the three imports the server. Only
  `cmd/neoharness` imports `lua`.
- Only `lua` and `app/markdown` import the Lua engine.
- The app is built in layers: `styled`, then `buffers`, then `editor`, then
  `app`. `editor` imports only `buffers` and `styled` from this repository, and
  `tui` only `styled`. Only `app` imports `editor` and `tui`.
- The `server` package imports no adapter, MCP or API server.
- Only `cmd/neoharness` imports an adapter (`internal/server/agent/<kind>`).
  An adapter can use the agent interface, `agentproc`, `procgroup`, `linediff`,
  and `oneline`.
- `protocol`, `actionargs`, `linediff`, and `fileio` are leaves. `entities`,
  `client` and `options` import only `protocol` from this repository.
  `store` can also import `entities`.

To give plugins a new function, write it in `internal/scripting` with Go types,
then give it a name in `internal/lua`: add the name to `Names` in `table.go`, and in
`attach.go` a function that converts the arguments and calls it.

Keep Claude-specific code in `internal/server/agent/claude`. The server and the TUI see
only neutral fields.

To add an agent kind, write an `agent.Provider` in `internal/server/agent/<kind>`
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
require("neoharness").setup({ agent = "claude" })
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
