# Configuration

## init.lua

neoharness reads `~/.neoharness/init.lua` when it starts, after the built-in
[`defaults.lua`](../api/luaapi/defaults.lua), which lists every default
key, color and setting. Copy a line from there and edit it.

The API is the global `neoharness` table; `require("neoharness")` is the same
table.

```lua
neoharness.o.leader = ","                                 -- default <Space>
neoharness.o.equalalways = false                          -- default true
neoharness.o.compactwarn = 60                             -- default 80; 0 never
neoharness.bind("<leader>s", "ui.sessions")               -- an action
neoharness.bind("gS", ":sessions all<CR>")                -- an ex command, or keys
neoharness.bind("gt", function() neoharness.cmd("sessions") end)
neoharness.bind("Q", "<leader>s", { remap = true })
neoharness.bind("<leader>y", "ui.yank", { mode = { "n", "x" } })
neoharness.unbind("<C-d>")
neoharness.hl("Accent", { fg = "#c4a7e7", ctermfg = 183, bold = true })
neoharness.cmd("sessions")                                 -- runs after start
```

| | |
|---|---|
| `neoharness.o.leader` | the leader; it moves the default binds |
| `neoharness.o.equalalways` | a split or a close makes the windows the same size |
| `neoharness.o.compactwarn` | past this context percent, the status line shows `ctx 82% · /compact` in red: every turn sends the whole context again, so `/compact` then saves tokens |
| `neoharness.bind(lhs, target, opts)` | `target` is an action (a name with a dot, or one of init.lua's), keys, an ex command or a function. `opts`: `mode` (`n`, `x`, `i` or a list; `n` when left out), `args` for the action, `remap`, `ft` |
| `neoharness.unbind(lhs, opts)` | removes a bind; `opts.mode` and `opts.ft` as in bind |
| `ft` | the bind works only in buffers of that filetype, over the global binds, as a buffer-local map in Neovim: `diff`, `chat`, `artifact`, `tool`. `bind("S", "ui.stage", { ft = "diff" })` |
| `neoharness.hl(group, opts)` | `Fg Fg2 Fg3 Accent Wait Alert Run Done Peer Code Separator CursorLine StatusLine StatusLineNC Selection Search CurSearch DiffAdd DiffDelete DiffText`; `fg`, `bg`, `ctermfg`, `ctermbg`, `bold`, `italic`, `underline`. The older names `Text Subtle Muted Iris Gold Love Foam Pine Rose` still work |
| `neoharness.cmd(line)` | runs an ex command |
| `neoharness.ui.select(items, opts, fn)` | the picker over items, strings or `{ label, detail }`; `opts.prompt` is its title; `fn(item, index)` |
| `neoharness.notify(text)` | says text on the command line |

`neoharness.keymap.set(mode, lhs, rhs, opts)` and `keymap.del` are the old
names of bind and unbind. They still work, and init.lua gets a message that
says so.

The actions that run in the TUI:

| Action | Default |
|---|---|
| `ui.sessions` | `<leader>s` |
| `ui.sessions_all` | |
| `ui.pick_session` | `<leader>ps` |
| `ui.grep` | `<leader>pg` |
| `ui.waits` | `<leader>pq` |
| `ui.coordinator` | `<leader>c` |
| `ui.todo` | `<leader>T` |
| `ui.yank` | `<leader>y` |
| `ui.notify` (`text`) | |
| `ui.diff` | `<leader>g` |
| `ui.stage` `ui.unstage` `ui.toggle_stage` `ui.discard` | `s` `u` `-` `X` in `:diff` |
| `ui.toggle_diff` | `=` in `:diff` |
| `ui.open_diff` | `>` in `:diff` |
| `ui.close_diff` | `<` in `:diff` |
| `ui.commit` (`amend`) | `cc`, `ca` in `:diff` |
| `ui.note` | `ga` in `:diff` |
| `ui.stack` `ui.stack_next` `ui.stack_prev` | `]p` `[p` in `:diff` |

`<Plug>(neoharness-sessions)` and the other `<Plug>` names still work as
keys. `:do <action> [KEY=VALUE...]` runs any action, here or in the server.

The colors are Rose Pine Moon, its text levels drawn brighter, so
each reads at its contrast. They go by role: `Fg` what you read, `Fg2` what
you scan, `Fg3` meta, `Accent` where you type, `Wait` what waits for you, `Alert` errors, and `Run`, `Done` and
`Peer` for glyphs and bars. On a terminal without true color (no
`COLORTERM=truecolor`), each role takes its `ctermfg` from the 256 colors,
chosen so waiting, errors and another session's words stay apart. Links
and artifact names have a dotted underline in `Run`, and the command of a
failed tool call a curly one in `Alert`; a terminal without these draws a
plain underline. The
background is never painted, so transparent terminals stay transparent.
`NO_COLOR` is supported.

## The server and the agents

`setup()` calls set the server and the agents. A call sets only the keys it
names, so `init.lua` changes what `defaults.lua` set. They take effect when
the server starts: run `neoharness server restart` after a change.

```lua
require("neoharness").setup({
  reopen_compact = "ask",               -- the coordinator reopens a session past compactwarn: "compact", "ask" or "off"
  auto_compact = 90,                    -- past this context %, a session compacts before its next turn; 0 never
  textwidth = 0,                        -- the widest column of chats and artifacts; 0: the full width
  todos = true,                         -- sessions keep a task list; false: none
  progress = "turn",                    -- OpenCode estimates progress every 30s during long turns; "off" asks only on demand
  coordinator = "claude",               -- the agent coordinators run
  sessions = "quick",                   -- the agent sessions run; left out: the coordinator's
})

require("neoharness.agents").setup({
  claude = {
    command = "claude",                 -- a wrapper that adds credentials works too
    model = "claude-opus-5-5[1m]",      -- for sessions with no /model of their own
    effort = "high",                    -- low, medium, high, xhigh, max; leave out for claude's own
    context_window = 400000,            -- ctx % counts up to this; claude itself can go further
  },
  quick = { kind = "claude", model = "sonnet" },
  oc = { kind = "opencode", permissions = "allow" },  -- opencode runs shell commands and edits without asking
})
```

An agent has a name you choose. `kind` is the adapter that runs it; leave it
out when the name is the kind. The kinds are `claude` and `opencode`. By default
the coordinator and sessions run Claude Code with Opus. Set
`sessions = "opencode"` to use OpenCode with its own default model.

In a project, `:setlocal coordinator=<agent>` and `sessions=<agent>` choose
other agents for it, from each session's next turn. `:setlocal sessions&`
goes back to the config, and `:setlocal` alone shows both. Sessions with no
agent of their own follow the coordinator's here too. A new model or command
restarts claude with `--resume`, so the conversation goes on.

### opencode

An `opencode` agent runs `opencode acp`, so a session can use any model that
opencode reaches. `model` is opencode's name for it, `provider/model`, and
`/model` lists them.

```lua
require("neoharness.agents").setup({
  oc = { kind = "opencode", model = "openai/gpt-6.2-sol", effort = "high" },
})
require("neoharness").setup({ sessions = "oc" })
```

- `command` is `opencode` by default; a wrapper works too. The agent adds
  `acp`.
- The built-in `opencode` agent has `permissions = "allow"`: shell commands
  and edits run without a neoharness approval. Set `permissions = "ask"`
  to use the same approval card as Claude. In that mode,
  `:always` makes the same rules. A read-only command runs without a card:
  one plain `ls`, `cat`, `head`, `tail`, `wc`, `rg`, `grep`, `pwd`, `which`,
  `stat`, `git status`, `git diff`, `git log`, `git show` or a `go vet` with
  no flags. A command joined with `;`, `|`, `&&` or a newline asks, and so
  does one with `$`, a backslash or an unclosed quote, or a flag that runs a
  program or writes a file, such as `rg --pre` or `git diff --output`. The
  check reads the words as the shell runs them, so quotes do not hide a
  flag. A tool that is not a shell, a fetch or a read gets an "always" only
  for the folder, as an edit does. When you deny a call, opencode ends its
  turn.
- The sessions live in opencode's own store, as Claude's live in Claude's:
  `opencode -s ses_…` opens one.
- opencode cannot run a coordinator yet. It calls MCP tools through its own
  `execute` tool, so the neoharness tools cannot be kept apart from the
  rest. A coordinator turn on opencode fails and says so.
- opencode counts a session's cost from its start. The first turn after a
  server restart has no total to count from, so its cost is not counted.
- A session keeps the kind it started with. `:setlocal sessions=` to an
  agent of another kind starts a new conversation on the next turn.

When the coordinator writes to a resolved session, the session comes back with
its conversation. Every turn sends all of it again, so a session whose
context is past `neoharness.o.compactwarn` does what `reopen_compact` says:

- `"ask"` (the default) holds the message and asks you: `/compact` first,
  or send it as it is (`<CR>` on the queued message).
- `"compact"` compacts first, then the message starts the new session.
- `"off"` sends the message.

`:setlocal reopen_compact=<value>` sets it for one project.

A session whose context is past `auto_compact` percent (90 by default)
compacts by itself before its next turn, so a session or a coordinator that
runs for a long time goes on without you. It compacts only between turns,
when a message waits for the session, and never while a permission card
waits. The transcript says `Context 92% full: compacting first.`,
then the message starts the new session from the summary. A session with
nothing to do does not compact. If the summary fails, the session goes on
as it is and does not try again until a `/compact` works. Keep
`compactwarn` below `auto_compact` to see the warning first; `0` turns auto
compact off, and the warning still shows. `:setlocal auto_compact=<n>` sets
it for one project.

`textwidth` is the widest column of reading text, in characters: a
chat's stream and an artifact's page, `0`, the
default, uses the full width of the pane or window. Set it, for example
to `90`, if long lines are hard to read for you. `:setlocal textwidth=<n>`
changes it for one project at once, and
`:setlocal textwidth&` goes back to the config. The name is Vim's
`'textwidth'`: the most columns of text, where `0` means no limit.

With `todos = true` (the default) the session prompt asks each session to
keep a task list for work of more than a few steps. It shows above the
session's prompt and on its row in the sessions list. `todos = false` drops
the request and the lists, so neither shows. The OpenCode progress estimate is
separate. With `progress = "turn"`, OpenCode asks for an estimate after 30
seconds of work, and every 30 seconds while the turn is still running. It
skips a check if the session is waiting for you or an estimate is still
running. Each estimate is a separate model call. Nothing runs automatically
after the turn ends. Set `progress = "off"` to ask only with `:progress`.

Claude Code's own auto-compact stays as it is. It starts only near the
model's whole window, far past `context_window`, so the server compacts first.

`require("neoharness.claude").setup({...})` still works: it sets the entry
`claude`.

`/model` and `/effort` change a session's model and effort; `/model default`
goes back to the setting. With no name they list the choices: the models
come from `claude` itself, with the version each runs now.

## Actions and signals

An action is a thing to run, by name: a built-in one, such as
`session.send`, or one `init.lua` makes. A key, `neoharness do`, a script and
the socket all run the same actions. A signal is a named thing that
happened; `neoharness.on` runs a function when it does. Both run in the
server, so they work with no TUI open.

```lua
local nh = require("neoharness")

nh.action{
  name = "review", title = "Review a PR", args = { pr = "number" },
  run = function(ctx, args)          -- ctx: project, session
    nh.call("session.open", { project = ctx.project,
      name = "review-" .. args.pr, brief = "Review PR #" .. args.pr })
  end,
}

nh.on("turn.done", function(ev)      -- ev: project, session, old, new
  nh.system({ "say", ev.session .. " is done" })
end)
```

```sh
neoharness do review pr=42           # from the project of this folder
neoharness actions                   # the list, with each one's arguments
neoharness events --json | jq ...    # for status bars and pipelines
```

| | |
|---|---|
| `neoharness.action{ name, title, args, where, run }` | `args` gives each argument's type: `string`, `number` or `boolean`, with `?` when it may be left out. `run(ctx, args)` returns the result. `where = "tui"` runs it in the TUI that calls it, where it can use `neoharness.ui` but not `on`, `system` or `defer`; define an action before a bind names it |
| `neoharness.call(name, args)` | runs an action and returns its result; `project` and `session` in `args` say where |
| `neoharness.on(signal, fn)` | `session.state`; `session.waiting` (with `why`), again for each new permission; `turn.done`, when a turn ends, not at a permission inside it; `artifact.written` (with `artifact`) |
| `neoharness.system(cmd, fn)` | runs a command and does not wait; `fn` gets `code`, `stdout` and `stderr` |
| `neoharness.defer(ms, fn)` | runs `fn` later |
| `neoharness.json.encode(v)`, `.decode(s)` | JSON |
| `neoharness.notify(text)` | writes to the server log |

The built-in actions: `project.list`, `session.list`, `session.open`,
`session.send`, `session.stop`, `session.resolve`, `session.reopen`,
`permission.allow`, `permission.always`, `permission.deny`,
`artifact.list`, `artifact.read`, `artifact.write`. The `ui.*` actions run in
the TUI. An action that leaves out `project` or `session` takes the one it
runs from.

One call may run for 5 seconds; after that it stops with an error. Wait
with `neoharness.system` and `neoharness.defer` instead. An error in a
handler goes to the server log. Run `neoharness server restart` after you change
`init.lua`.

## Environment

`NEOHARNESS_HOME` is the data folder, and the folder of `init.lua`, instead
of `~/.neoharness`.

The server gets the environment of the shell that started it (PATH,
`SSH_AUTH_SOCK`, credentials). After you change them, run
`neoharness server restart` from a shell that has the new ones.
