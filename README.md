# neoharness

**A Vim-style terminal editor for working with coding agents.** Give each
task its own chat, put two sessions side by side, and close the terminal
without stopping their work.

![A scripted demo: two sessions, a live tool preview, and the reply-first chat layout](docs/demo/demo.gif)

## Why use it?

- **The chat is a buffer.** Edit drafts with Vim motions, search the
  transcript, and open tool output in the same window. The optional
  reply-first layout puts the answer above one tool fold that shows the
  latest call while the agent works.
- **Start with one session.** Open more as you need them, or ask a
  coordinator to split the work. Permission cards show what needs you;
  `]q` takes you to the next one. The background server keeps turns running
  when the UI closes.
- **Review where you work.** Read and edit an agent’s Markdown plan; it sees
  your changes as a diff. Open `:diff` to review and stage Git changes by
  line, or send a note on a hunk back to a session.

Claude Code is the default. OpenCode can run sessions, but it can’t run
the coordinator yet. Sessions in a project share its checkout, so give
parallel edits separate files or use separate worktrees.

## Get started

Install Go 1.26.2 or later and put `claude` on your `PATH`:

```sh
git clone https://github.com/MahammadAgayev/neoharness
cd neoharness
./install.sh
```

The script installs to `~/.local/bin`; add it to your `PATH` if needed.
On Windows, use `.\install.ps1` and install [Git for Windows](https://git-scm.com/download/win).

Run `neoharness` from a project folder. Press `i` to write, `Enter` to send,
and `Esc` to return to Normal mode. `:open fix-auth` opens another session;
`:help` shows the keys.

[Usage](docs/usage.md) · [Lua config and agent setup](docs/configuration.md) ·
[Architecture](docs/architecture.md) · [Development](docs/development.md)
