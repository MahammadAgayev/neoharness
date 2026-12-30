# Configuration

## init.lua

neoharness reads `~/.neoharness/init.lua` when it starts, after the built-in
[`defaults.lua`](../internal/luaapi/defaults.lua), which lists every default
key, color and setting. Copy a line from there and edit it.

The API is the global `neoharness` table; `require("neoharness")` is the same
table.

### Plugins

The built-in plugins are in [`internal/plugins/lua/`](../internal/plugins/lua): `statusline`,
`recap`, `progress` and `blocked`. Your own go
in `~/.neoharness/plugins`. `defaults.lua` turns on all but `blocked`, and
`init.lua` changes that:

```lua
neoharness.use("recap", false)              -- turn one off
neoharness.use("progress", { every = 30 })  -- give one other options
neoharness.use("mine")                      -- add your own
```

For a bare neoharness, clear the list, then add only what you want:

```lua
neoharness.plugins.clear()
neoharness.use("statusline")
```

`use` loads `~/.neoharness/plugins/<name>.lua`, or the built-in file if you
have none of that name. A plugin reads its options with `local opts = ...`.
Plugins run in the server, once, after `init.lua`.

When you save `init.lua` or a plugin, the server loads all of it again within
about 2 seconds, for every open TUI. `:reload` does it at once. If the new
config has an error, the TUI shows it and the config from before stays. Each
active turn gets a `turn.start` event with `ev.reattached = true` in the new
runtime, so plugins can start their timers again.

[`todo.lua`](../internal/plugins/lua/optional/todo.lua) and the
[experimental artifact plugin](../internal/plugins/lua/wip/) are not built in: copy one to
`~/.neoharness/plugins/` and add its `use` call.

`progress` asks for an estimate only when you type `:progress`. With
`every = 30` it also asks every 30 seconds of a turn; each estimate is a paid
model call and includes earlier results from that turn. The bar shows when
the first check starts, even if there is no estimate yet. A successful turn
with a check shows `100%` for 10 seconds if no work continues in the
background. Set `place = "statusline"` to put the bar in the footer. To
change the marker on drafts and sent messages:

```lua
neoharness.set("prompt.marker", "> ")
```

The footer shows the session name and state, the branch, the model and the
context usage. `neoharness.use("statusline")`, without `full = true`, shows
only the name and state. The `blocked` plugin is another example of a
turn-scoped model question. It uses the same API as `progress`.

Plugin files register work with `neoharness.on(event, function(ctx, ev))`.
Use that form in `init.lua` too. `after` and `every` take seconds. The
`life = "turn"` option cancels a timer at turn end.
`session.ask{ prompt, schema }` returns a validated object or `nil, err`.
It waits without blocking other handlers, including inside `pcall`.
`state.set{ key, value, life }` publishes JSON under the plugin's own
name, and `state.get{ key }` reads it. Turn state is cleared at turn end;
conversation state survives restarts but clears on a new conversation.
Session state lasts until the session is deleted.

Register a widget in your plugin:

```lua
local nh = require("neoharness")
nh.ui.widget{
  place = "above_prompt",
  order = 20,
  render = function(ctx)
    return {{{ text = ctx.session, hl = "Fg3" }}}
  end,
}
```

`render(ctx)` receives `ctx.project`, `ctx.session`, `ctx.turn`, `ctx.view`
and `ctx.state`. It runs when the session or the plugin's state changes, and
after the plugin's own callbacks for that session. It has 20 ms and may only
read.
Return rows of text and highlight groups for `above_prompt`, one row for
`session_row`, or `left` and `right` rows for `statusline`. Widgets at the
same place show in order, lowest first (`50` by default). For a read-only
view, use `place = "view"` with `command` and `title`.

A span is a string or a table:

| | |
|---|---|
| `text`, `hl` | the text and its highlight group |
| `hl_nc` | the group in a pane without focus |
| `bold` | `true` for bold |
| `field` | a value the TUI fills in as it draws, for `%s` in `text`: `glyph`, `state`, `elapsed` or `wake`. An empty one drops the span |
| `rank` | on the right of `statusline`, the lowest positive rank goes first when space runs out |

On an `above_prompt` widget, `fold = true` shows only the first row until `za`
or `<CR>` opens it. Bind `ui.toggle_widget` with `args = { plugin = "name" }`
to open it from a key. `on_open` runs on `za` or `<CR>`, and `on_close` on `q`,
`<Esc>` or a message to the session.

From a key or a command, `ui.pick{ title, items }` returns a choice's ID, and
`ui.input{ title, value, placeholder }` returns a line of text. Both return
`nil, "cancelled"` if dismissed, and wait at most 30 minutes. `cmd(line)` runs an
ex command in that TUI. `ui.notify(text)` works anywhere: with no key or
command behind it, it shows in every TUI of the project.
`ui.buffer` opens a buffer in the window of the TUI that called the action.
`ui.buffer{ file, line }` opens a local text file, which the person can edit;
`line` is optional and starts at 1. `ui.open{ path, line }` is its older name.

`ui.buffer{ name, title, lines }` shows read-only lines, as a `nofile` buffer in
Neovim. It does not update; a new call
with the same `name` takes its place. Each line is a list of spans, and can
have `enter`, which `<CR>` runs:

```lua
nh.action{ name = "spend", command = "spend", run = function()
  local cost = nh.call("project.cost")
  local lines = {}
  for _, s in ipairs(cost.sessions) do
    lines[#lines + 1] = { s.name .. "  ", { text = ("$%.2f"):format(s.cost), hl = "Fg3" }, enter = { cmd = "b " .. s.name } }
  end
  nh.ui.buffer{ name = "spend", title = "spend", lines = lines }
end }
```

`enter` is `{ cmd = "..." }`, an ex command, or `{ notify = "..." }`. A line with
`state = "waiting"` fills in the `glyph` field of its spans. `ui.width(text)`
gives the cells of a text, to line up columns, and `time(text)` the seconds of
a time in an action's result. A `command` can have two words, to add to a
command that exists. [`cost.lua`](../internal/plugins/lua/cost.lua) (`:cost`) is made this way;
`neoharness.use("cost", false)` turns it off. `:sessions all` is part of
neoharness and always there.

`prompt{ text }` adds text to new work prompts.
In this text, `{{data_dir}}`, `{{workspace}}` and `{{name}}` expand to the
project's data folder, the name of its folder and the session name.
Plugin callback contexts include `ctx.data_dir`, the absolute project data
folder. A callback with no project gets an empty string.

Register `turn.context(function(ctx) ... end)` when loading a plugin or
`init.lua`. Return text to put before each message to the agent, or `nil`
to add nothing. Calls run before the agent starts and do not run for
compaction. Callbacks can use `exec` and the plugin's state. They share a
2-second limit per turn and can return up to 64 KB each. The server logs
errors and skips the callback's text. If the time runs out, the turn starts
without callback text. Stopping the turn also stops the wait for context.

`tool{ name, description, args, run }` registers a Lua MCP tool.
`journal{ text }` adds a line to the project's journal, which every session
can read with `read_journal`.
Use `neoharness.hl("GroupName", { fg = "...", bold = true })` to define
a highlight group for a widget. A group set in `init.lua` can override a
plugin's custom group of the same name.

### Renderers

A plugin that returns a table with `ft` and `marks` is a renderer: it draws
the files of that type. The TUI uses renderers for `markdown`; files show as
source by default. To add a renderer, put `markdown.lua` in
`~/.neoharness/plugins/` and add `neoharness.use("markdown")` to `init.lua`:

```lua
local M = { ft = "markdown" }
function M.marks(lines, width) -- a list of marks for each line
  local out = {}
  for i, s in ipairs(lines) do
    local a, b = s:find("TODO", 1, true)
    out[i] = a and { { col = a - 1, stop = b, hl = "Wait" } } or {}
  end
  return out
end
return M
```

The comment at the top of [the Neovim renderer](../neovim-plugins/lua/neoharness-markdown/view.lua)
lists the kinds of marks. `M.width(s)` gives the cells of a text. The function
runs in the TUI, in a Lua state with no `neoharness` table, files or commands,
and has 1 second. If it fails, the document shows its source and the reason.
The line with the cursor always shows its source.

### Settings and maps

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
| `neoharness.o.compactwarn` | past this context percent, the full status line shows `ctx 82% · /compact` in red |
| `neoharness.bind(lhs, target, opts)` | `target` is an action (a name with a dot, or one of init.lua's), keys, an ex command or a function. `opts`: `mode` (`n`, `x`, `i` or a list; `n` when left out), `args` for the action, `remap`, `ft` |
| `neoharness.unbind(lhs, opts)` | removes a bind; `opts.mode` and `opts.ft` as in bind |
| `ft` | the bind works only in buffers of that filetype, over the global binds, as a buffer-local map in Neovim: `diff`, `stage`, `chat`, `file`, `markdown`, `tool`. `bind("S", "ui.stage", { ft = "stage" })` |
| `neoharness.hl(group, opts)` | `Fg Fg2 Fg3 Accent Wait Alert Run Done Peer Code Separator CursorLine StatusLine StatusLineNC Selection Search CurSearch DiffAdd DiffDelete DiffText`; `fg`, `bg`, `ctermfg`, `ctermbg`, `bold`, `italic`, `underline` |
| `neoharness.cmd(line)` | runs an ex command |
| `neoharness.ui.pick{ title, items }` | the picker over items, strings or `{ id, title, detail }`; returns the choice's ID, or `nil, "cancelled"` |
| `neoharness.notify(text)` | says text on the command line |

`init.lua` runs in the server, and so does a function that a bind runs: a key
that calls one waits up to 200 ms for it, so the next key sees what it did,
and goes on when it is slower. `neoharness.cmd`, `notify`, `ui.pick`, `hl`
and changes to `neoharness.o` in such a function apply to the TUI that
pressed the key. At load, `cmd` runs when
the TUI starts and `notify` shows then.

The actions that run in the TUI:

| Action | Default |
|---|---|
| `ui.sessions` | `<leader>s` |
| `ui.pick_session` | `<leader>ps` |
| `ui.grep` | `<leader>pg` |
| `ui.waits` | `<leader>pq` |
| `ui.yank` | `<leader>y` |
| `ui.notify` (`text`) | |
| `ui.diff` | `<leader>g` |
| `ui.ask` | `ga` in `:diff` |
| `ui.stage_list` | `=` in `:diff` |
| `ui.stage` `ui.unstage` `ui.toggle_stage` `ui.discard` | `s` `u` `-` `X` in `:stage` |
| `ui.toggle_diff` | `=` in `:stage` |
| `ui.open_diff` | `>` in `:stage` |
| `ui.close_diff` | `<` in `:stage` |
| `ui.toggle_widget` (`plugin`) | |
| `ui.commit` (`amend`) | `cc`, `ca` in `:stage` |

`:do <action> [KEY=VALUE...]` runs any action, here or in the server.

The colors are Rose Pine Moon, its text levels drawn brighter, so
each reads at its contrast. They go by role: `Fg` what you read, `Fg2` what
you scan, `Fg3` meta, `Accent` where you type, `Wait` what waits for you, `Alert` errors, and `Run`, `Done` and
`Peer` for glyphs and bars. On a terminal without true color (no
`COLORTERM=truecolor`), each role takes its `ctermfg` from the 256 colors,
chosen so waiting, errors and another session's words stay apart. Links
have a dotted underline in `Run`, and the command of a
failed tool call a curly one in `Alert`; a terminal without these draws a
plain underline. The
background is never painted, so transparent terminals stay transparent.
`NO_COLOR` is supported.

## The server and the agents

`setup()` calls set the server and the agents. A call sets only the keys it
names, so `init.lua` changes what `defaults.lua` set. A saved change takes
effect with each session's next turn; a turn that runs keeps its agent.

```lua
require("neoharness").setup({
  auto_compact = 90,                    -- past this context %, a session compacts before its next turn; 0 never
  textwidth = 0,                        -- the widest column of chats and files; 0: the full width
  agent = "quick",                      -- the agent below that sessions run
  first_session = "builder",            -- the session a new project starts with
})

require("neoharness.agents").setup({
  claude = {
    command = "claude",                 -- a wrapper that adds credentials works too
    model = "claude-opus-5-5[1m]",      -- for sessions with no /model of their own
    effort = "high",                    -- low, medium, high, xhigh, max; leave out for claude's own
    context_window = 400000,            -- token budget for ctx % and neoharness auto-compact
  },
  quick = { kind = "claude", model = "sonnet" },
  oc = { kind = "opencode", permissions = "allow" },  -- opencode runs shell commands and edits without asking
})
```

An agent has a name you choose. `kind` is the adapter that runs it; leave it
out when the name is the kind. The kinds are `claude` and `opencode`. The default
is `opencode`, with OpenCode's own default model. Set `agent = "claude"` to
use Claude Code, with Opus.

In a project, `:setlocal agent=<agent>` chooses another agent for it, from
each session's next turn. `:setlocal agent&` goes back to the config, and
`:setlocal` alone shows every setting. A new model or command restarts claude with `--resume`, so the conversation goes on.

### opencode

An `opencode` agent runs `opencode acp`, so a session can use any model that
opencode reaches. `model` is opencode's name for it, `provider/model`, and
`/model` lists them.

```lua
require("neoharness.agents").setup({
  oc = { kind = "opencode", model = "openai/gpt-6.2-sol", effort = "high" },
})
require("neoharness").setup({ agent = "oc" })
```

- `command` is `opencode` by default; a wrapper works too. The agent adds
  `acp`.
- The built-in `opencode` agent uses a `context_window` of 400,000 tokens,
  like the built-in `claude` agent. Set it on each named agent to choose the
  token budget for `ctx %` and neoharness auto-compact. A smaller window
  reported by the model still applies. The full status line warns when
  that happens, for example `ctx 70% · model limit 200000 < 400000`.
  Set `context_window = 0` to use the reported window without a cap.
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
- opencode counts a session's cost from its start. The first turn after a
  server restart has no total to count from, so its cost is not counted.
- A session keeps the kind it started with. `:setlocal agent=` to an
  agent of another kind starts a new conversation on the next turn.

A session whose context is past `auto_compact` percent (90 by default)
compacts by itself before its next turn, so a session that
runs for a long time goes on without you. It compacts only between turns,
when a message waits for the session, and never while a permission card
waits. The transcript says `Context 92% full: compacting first.`,
then the message starts the new session from the summary. A session with
nothing to do does not compact. If the summary fails, the session goes on
as it is and does not try again until a `/compact` works. Keep
`compactwarn` below `auto_compact` to see the warning first; `0` turns auto
compact off, and the warning still shows. `:setlocal auto_compact=<n>` sets
it for one project.

`first_session` is only a name: the session has no special role. A change
counts for new projects; the ones you have keep their sessions.

`textwidth` is the widest column of a chat or file, in characters. The
default, `0`, uses the full width of the pane or window. Set it to `90`,
for example, if long lines are hard to read. `:setlocal textwidth=<n>`
changes it for one project at once, and
`:setlocal textwidth&` goes back to the config. The name is Vim's
`'textwidth'`: the most columns of text, where `0` means no limit.

The Lua budget does not change Claude Code's or OpenCode's own compaction
settings. When OpenCode reports that it compacted its context, neoharness
adds a note to the transcript and keeps the same conversation.

`/model` and `/effort` change a session's model and effort; `/model default`
goes back to the setting. With no name they list the choices: the models
come from `claude` itself, with the version each runs now.

## Actions and events

An action is a thing to run, by name: a built-in one, such as
`session.send`, or one `init.lua` makes. A key, `neoharness do`, a script and
the socket all run the same actions. An event is a named thing that
happened; `neoharness.on` runs a function when it does. Both run in the
server, so they work with no TUI open.

```lua
local nh = require("neoharness")

nh.action{
  name = "review", title = "Review a PR", args = { pr = "number" },
  run = function(ctx, args)          -- ctx: project, session
    return nh.session.open{ name = "review-" .. args.pr, brief = "Review PR #" .. args.pr }
  end,
}

nh.on("turn.done", function(ctx, ev)
  nh.log(ctx.session .. ": " .. ev.why)
end)
```

```sh
neoharness do review pr=42           # from the project of this folder
neoharness actions                   # the list, with each one's arguments
neoharness events --json | jq ...    # for status bars and pipelines
```

| | |
|---|---|
| `neoharness.action{ name, command, title, args, run }` | `args` gives each argument's type: `string`, `number` or `boolean`, with `?` for optional. `run(ctx, args)` returns the result. It runs in the server. A plugin can register an ex command with `command`. |
| `neoharness.call(name, args)` | runs a built-in action, returning its result or `nil, err` |
| `neoharness.invoke(name, args)` | runs a Lua action, returning its result or `nil, err` |
| `neoharness.on(event, fn)` | `fn(ctx, ev)` receives events such as `session.state`, `session.opened`, `session.resolved`, `session.cleared`, `session.waiting`, `turn.start`, `turn.done`, `tool.start`, `tool.done`, `message.sent`, `todo.changed` and `ui.back` (TUI only) |
| `neoharness.exec(argv, opts)` | waits for a command and returns `ok`, `code`, `stdout`, `stderr`, `timed_out`; options are `cwd`, `env`, `stdin`, `timeout` in seconds |
| `neoharness.json.encode(v)`, `.decode(s)` | return `nil, err` on bad input |
| `neoharness.log([level, ]text)` | writes at `debug`, `info`, `warn` or `error`; if no level is given, uses `info` |

The built-in actions: `project.list`, `project.cost` (`all = true` for every project), `session.list`, `session.view`,
`session.events`, `session.open`,
`session.send`, `session.stop`, `session.resolve`, `session.reopen`,
`permission.allow`, `permission.always`, `permission.deny`. The `ui.*` actions run in
the TUI. An action that leaves out `project` or `session` takes the one it
runs from. `project` is the id, such as `-Users-you-work-api`, or the name on
screen, `work/api`; `ctx.project` is the id. The `session.*` actions also have direct Lua methods, for
example `neoharness.session.view{}`.

The server limits each span of Lua work to 5 seconds. A wait in `exec` or
`session.ask` allows other callbacks to run. The TUI limits render calls
to 20 ms and runs them away from the key loop.

## Environment

`NEOHARNESS_HOME` is the data folder, and the folder of `init.lua`, instead
of `~/.neoharness`.

`NEOHARNESS_LOG_LEVEL` sets the lowest level written to `server.log` in
that folder. The default is `error`. Use `warn` to include warnings,
`info` to also include server start and stop, or `debug` to include session
state changes. Each entry has a time, level, message and any extra fields
as `key=value` text. Set the level in the shell that starts or restarts the
server, for example `NEOHARNESS_LOG_LEVEL=debug neoharness server restart`.

The server gets the environment of the shell that started it (PATH,
`SSH_AUTH_SOCK`, credentials). After you change them, run
`neoharness server restart` from a shell that has the new ones.
