# neoharness

**A terminal workspace for coding agents, built for people who use Neovim.**
Start with one chat. Open a split when you need a second agent. Close the
terminal while they work, then run `neoharness` again to pick up where you
left off.

```sh
curl -fsSL https://mahammadagayev.github.io/neoharness/install.sh | sh
```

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

You need `claude` or `opencode` on your `PATH`. On macOS and Linux:

```sh
curl -fsSL https://mahammadagayev.github.io/neoharness/install.sh | sh
cd your-project
neoharness
```

On Windows, install [Git for Windows](https://git-scm.com/download/win), then
run this in PowerShell:

```powershell
irm https://mahammadagayev.github.io/neoharness/install.ps1 | iex
```

The script puts the [latest release](https://github.com/MahammadAgayev/neoharness/releases/latest)
in `~/.local/bin` and tells you if that is not on your `PATH`. Run it again to
update. To build from source, see [Development](docs/development.md).

Press `i` to write, `Enter` to send, and `Esc` to return to Normal mode.
Press `Tab` to complete `:` commands and run `:help` for the keys.

Claude Code is the default. To use OpenCode for work sessions, put this in
`~/.neoharness/init.lua` before starting the server:

```lua
require("neoharness").setup({ sessions = "opencode" })
```

Sessions in a project share its checkout, so give parallel edits separate files or use separate
worktrees.

## Lua plugins

The [built-in plugins](plugins/) are included in the binary:

| Plugin | What it adds | Default |
|---|---|---|
| `statusline` | Session state, branch, model, and context usage | On |
| `recap` | A short summary of where you left off, via `:recap` | On |
| `progress` | A work estimate when you run `:progress` | On; automatic estimates are off |
| `blocked` | A model check for whether a session is blocked | Off |

Put your own Lua files in `~/.neoharness/plugins/`. For example, save a
plugin as `mine.lua`, then choose what to load in `~/.neoharness/init.lua`:

```lua
neoharness.use("recap", false) -- turn off a built-in plugin
neoharness.use("mine")        -- load plugins/mine.lua
```

Run `:reload` to apply changes. To start with no plugins, call
`neoharness.plugins.clear()` before any `use` calls in `init.lua`. A local Lua
file takes precedence over a built-in plugin with the same name. See the
[plugin guide](docs/configuration.md#plugins) for options and examples of
adding commands and widgets.

- **Markdown:** `:e path.md` opens the source. Load a
  [renderer plugin](docs/configuration.md#renderers) for a rendered view in
  neoharness, or use the separate [Neovim plugin](neovim-plugins/README.md).
- **Artifacts:** The [experimental artifact plugin](plugins/wip/README.md)
  is available as a manual install. It adds `:artifacts` and `<leader>pa`.

[Website](https://mahammadagayev.github.io/neoharness/) ·
[Usage](docs/usage.md) · [Lua config and agent setup](docs/configuration.md) ·
[Architecture](docs/architecture.md) · [Development](docs/development.md)
