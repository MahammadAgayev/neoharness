# neoharness

**A different, more fun way to talk to the coding agents you already use.**
neoharness is not another agent. OpenCode and Claude Code still do the work;
you talk to them in a terminal that feels like Neovim. The chat is a buffer,
a second agent is a split, and you can close the terminal while they work.

```sh
curl -fsSL https://mahammadagayev.github.io/neoharness/install.sh | sh
```

[![Build](https://github.com/MahammadAgayev/neoharness/actions/workflows/build.yml/badge.svg)](https://github.com/MahammadAgayev/neoharness/actions/workflows/build.yml)

![A turn runs in builder, the sessions list opens beside it, and a planner session reads builder and plans what is next](docs/demo/demo.gif)

*The real app with a scripted agent.*

## A workflow that feels like Neovim

| What you want to do | How it works |
| --- | --- |
| Write or find something in chat | Edit your draft with Vim motions. Press `/` in Normal mode to search the transcript. Open tool output in the same window and use `<C-o>` to go back. |
| Work on two things at once | Open a second session with `:open tests`. Open the sessions list with `<leader>s` and press `Enter` on a session to see both chats side by side. |
| See what needs you | Press `]q` to jump to the next permission request or failed turn. |
| Review the work | Edit an agent’s Markdown plan in place; the agent gets your edits as a diff. `:diff` shows the work that is not pushed yet, one chunk at a time; `ga` puts a chunk’s place in the agent’s prompt. `:stage` stages files, hunks or lines. |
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

You need [OpenCode](https://opencode.ai) or
[Claude Code](https://code.claude.com/docs/en/setup) on your `PATH`. On macOS and Linux:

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

## Supported agents

neoharness runs the agent you have installed, with your own login and models.
Paste a script into your shell to choose it.

**OpenCode**, the default, with any model it reaches:

```sh
mkdir -p ~/.neoharness
echo 'require("neoharness").setup({ agent = "opencode" })' >> ~/.neoharness/init.lua
```

**Claude Code**:

```sh
mkdir -p ~/.neoharness
echo 'require("neoharness").setup({ agent = "claude" })' >> ~/.neoharness/init.lua
```

The last script you ran wins. neoharness picks it up by itself, and each chat
changes with its next message. In one project, `:setlocal agent=claude`
changes the agent for that project only.

OpenCode runs shell commands and edits without asking you first. To approve
them, set [`permissions = "ask"`](docs/configuration.md#opencode). Claude Code
runs in its auto permission mode and shows you a card when it needs approval.

Sessions in a project share its checkout, so give parallel edits separate files or use separate
worktrees.

## Lua plugins

The [built-in plugins](internal/lua/builtin/) are included in the binary:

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

A saved change loads by itself. To start with no plugins, call
`neoharness.plugins.clear()` before any `use` calls in `init.lua`. A local Lua
file takes precedence over a built-in plugin with the same name. See the
[plugin guide](docs/configuration.md#plugins) for options and examples of
adding commands and widgets.

- **Markdown:** `:e path.md` opens the source. Load a
  [renderer plugin](docs/configuration.md#renderers) for a rendered view in
  neoharness, or use the separate [Neovim plugin](neovim-plugins/README.md).
- **Artifacts:** The [experimental artifact plugin](internal/lua/builtin/wip/README.md)
  is available as a manual install. It adds `:artifacts` and `<leader>pa`.

[Website](https://mahammadagayev.github.io/neoharness/) ·
[Usage](docs/usage.md) · [Lua config and agent setup](docs/configuration.md) ·
[Architecture](docs/architecture.md) · [Development](docs/development.md)
