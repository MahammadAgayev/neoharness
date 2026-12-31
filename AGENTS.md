# AGENTS.md

neoharness is a Go TUI and a background server, as tmux has a server, that runs
many OpenCode and Claude Code sessions: a project per folder, and its sessions.

Read first:

- [docs/architecture.md](docs/architecture.md): the server, turns, states, MCP
  tools, artifacts.
- [docs/development.md](docs/development.md): code map, import rules, and how
  to run a scratch server end to end.
- [docs/usage.md](docs/usage.md) and [docs/configuration.md](docs/configuration.md):
  what the person sees and sets.

## Build and test

```sh
./scripts/check.sh    # go vet, go test and go build over all packages
./scripts/install.sh  # builds to ~/.local/bin/neoharness
```

The Go code is one module. `cmd/neoharness` joins the server and TUI in one
binary. The implementation is in `internal/`, and the built-in Lua plugins
are in `internal/lua/builtin/`. The TUI talks to the server through the local API.

The tests need no model and no terminal: a fake agent, a fake client and the
tcell simulation screen. A bug fix starts with a test that fails without it.

## Rules

- The server and the TUI are agent-agnostic. Claude-specific code stays in
  `internal/server/agent/claude`; the others see neutral fields only.
- `cmd/neoharness/architecture_test.go` enforces the import rules in
  `docs/development.md`. Do not work around them.
- Never test on the person's data in `~/.neoharness`. Use a scratch server with
  its own `NEOHARNESS_HOME`, and check its socket exists before you type into
  it. Stop only processes you started.
- The repository is public. Keep employer names, hosts, internal tools and
  screen captures out of code, docs, tests and commits.
- Commit messages start with `neoharness: ` and say what changed for the
  person, in one line.
- Comments say why, only where the code does not. Write simple English.
- When a key, command, setting or prompt changes, update `:help`
  (`internal/app/cmdline.go`) and the docs in the same commit. A `:` command
  is one entry in `internal/app/excmds.go`, and a `:setlocal` option one in
  `internal/shared/options/options.go`; tests fail when `:help` misses either.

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
7. Never move the text the person types or reads, but always show the
   current state. Do not freeze updates by mode: place what changes so it
   moves neither the prompt nor a chat scrolled up. Animate only the running
   glyph.
