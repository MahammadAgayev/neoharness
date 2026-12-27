# AGENTS.md

neoharness is a Go TUI and a background server, as tmux has a server, that runs
many Claude Code sessions: a project per folder, its sessions and, if wanted,
a coordinator.

Read first:

- [docs/architecture.md](docs/architecture.md): the server, turns, states, MCP
  tools, artifacts.
- [docs/development.md](docs/development.md): code map, import rules, and how
  to run a scratch server end to end.
- [docs/usage.md](docs/usage.md) and [docs/configuration.md](docs/configuration.md):
  what the person sees and sets.

## Build and test

```sh
./scripts/check.sh    # go vet and go test over every module
./scripts/install.sh  # builds to ~/.local/bin/neoharness
```

The Go code is five modules in one `go.work`: `api`, `plugins`, `server`, `tui` and
`cmd/neoharness`, which joins them into one binary. The TUI requires only
`api`, so it cannot import the server.

The tests need no model and no terminal: a fake agent, a fake client and the
tcell simulation screen. A bug fix starts with a test that fails without it.

## Rules

- The server and the TUI are agent-agnostic. Claude-specific code stays in
  `server/agent/claude`; the others see neutral fields only.
- The import rules in `docs/development.md` are enforced by the
  modules and `cmd/neoharness/architecture_test.go`. Do not work around them.
- Never test on the person's data in `~/.neoharness`. Use a scratch server with
  its own `NEOHARNESS_HOME`, and check its socket exists before you type into
  it. Stop only processes you started.
- The repository is public. Keep employer names, hosts, internal tools and
  screen captures out of code, docs, tests and commits.
- Commit messages start with `neoharness: ` and say what changed for the
  person, in one line.
- Comments say why, only where the code does not. Write simple English.
- When a key, command, setting or prompt changes, update `:help`
  (`tui/cmdline.go`) and the docs in the same commit. A `:` command is one
  entry in `tui/excmds.go`, and a `:setlocal` option one in
  `api/model/options.go`; tests fail when `:help` misses either.

## TUI design rules

1. Minimal: names, states, the conversation, the permission and question
   cards, and the status line. The permission card ends with one muted row of its keys. Other key hints and extra data go in `:help`.
2. Vim motions and ex commands, not new shortcuts.
3. Start simple and unfold: a project opens as one window, on the session
   that moved last; the sessions list shows only when you open it; an artifact
   opens in the window, and `<C-o>` goes back.
4. A thing shows its own state. No mode labels, except a muted `visual` /
   `v-line`. The cursor follows the Vim mode: a block in Normal and Visual,
   a line in Insert, no blink. What waits for the person is counted on
   the command line, and marks the terminal title, until it is done.
5. Love only for errors. Gold for what waits for you. One accent (Iris) for
   "you type here". Bold only for names with focus.
6. No all-caps labels.
7. Nothing moves under the person's cursor or attention. Hold still in
   Insert and `:`. Animate only the running glyph.
