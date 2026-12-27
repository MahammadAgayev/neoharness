# neoharness

**A terminal workspace for coding agents, built for people who use Neovim.**
Start with one chat. Open a split when you need a second agent. Close the
terminal while they work, then run `neoharness` again to pick up where you
left off.

[![Build](https://github.com/MahammadAgayev/neoharness/actions/workflows/build.yml/badge.svg)](https://github.com/MahammadAgayev/neoharness/actions/workflows/build.yml)

![A scripted demo: two sessions, a live tool preview, and the reply-first chat layout](docs/demo/demo.gif)

## A workflow that feels like Neovim

| What you want to do | How it works |
| --- | --- |
| Write or find something in chat | Edit your draft with Vim motions. Press `/` in Normal mode to search the transcript. Open tool output in the same window and use `<C-o>` to go back. |
| Work on two things at once | Open a second session with `:open tests`. Open the sessions list with `<leader>s` and press `Enter` on a session to see both chats side by side. |
| See what needs you | Press `]q` to jump to the next permission request or failed turn. |
| Review the work | Edit an agent’s Markdown plan in place; the agent gets your edits as a diff. Use `:diff` to review and stage individual Git hunks or lines, or send a note on a hunk back to the session. |
| Split up a larger task | Open a session for each part. Any session can read the others' activity and chats and send them messages, so ask one to follow up on the rest. |

## Close the UI. Keep the work running.

Like tmux, neoharness has a local background server. The server owns the
agent processes, queues, and session history. Closing a window or quitting
the UI leaves running agents alone. Open the same project again to reconnect
to the existing server and see what happened while you were away. There’s
no new agent process to start just because you reopened the UI.

Use `:stop` when you want to interrupt a turn. Stopping the server ends
active turns; saved conversations are still there when it restarts.

## Get started

Install Go 1.26.2 or later and put `claude` or `opencode` on your `PATH`:

```sh
git clone https://github.com/MahammadAgayev/neoharness
cd neoharness
./scripts/install.sh
```

The script installs to `~/.local/bin`; add it to your `PATH` if needed.
On Windows, use `.\scripts\install.ps1` and install [Git for Windows](https://git-scm.com/download/win).

Run `neoharness` from a project folder. Press `i` to write, `Enter` to send,
and `Esc` to return to Normal mode. Press `Tab` to complete `:` commands
and run `:help` for the keys.

Claude Code is the default. To use OpenCode for work sessions, put this in
`~/.neoharness/init.lua` before starting the server:

```lua
require("neoharness").setup({ sessions = "opencode" })
```

Sessions in a project share its checkout, so give parallel edits separate files or use separate
worktrees.

## Lua plugins

Built-in Lua plugins provide the full status line, task list, and recaps.
The progress plugin asks for an estimate only when you run `:progress`,
unless you turn on automatic estimates.

Put your own Lua files in `~/.neoharness/plugins/`. For example, save a
plugin as `mine.lua`, then choose what to load in `~/.neoharness/init.lua`:

```lua
neoharness.use("todo", false)  -- turn off a built-in plugin
neoharness.use("mine")        -- load plugins/mine.lua
```

Run `:reload` to apply changes without restarting. For a bare setup, call
`neoharness.plugins.clear()` before any `use` calls in `init.lua`.
See the [plugin guide](docs/configuration.md#plugins) for options and examples
of adding commands and widgets.

Open Markdown files with `:e path.md`. They show as source unless you load a
renderer plugin. The [Markdown renderer for Neovim](neovim-plugins/README.md) is a
separate plugin. The [artifact plugin](plugins/wip/) is experimental and
doesn't ship with neoharness.

[Website](https://mahammadagayev.github.io/neoharness/) ·
[Usage](docs/usage.md) · [Lua config and agent setup](docs/configuration.md) ·
[Architecture](docs/architecture.md) · [Development](docs/development.md)
