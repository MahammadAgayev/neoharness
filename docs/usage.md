# Usage

## Projects

`neoharness` opens the project of the folder you run it in: the root of its
git checkout, or the folder itself without git. Each git worktree is its own
project. The project's workspace is the one pinned to that folder; the first
time, neoharness makes it, named after the folder, with one session, `main`.

It starts with one window, on the session that moved last. `<leader>s` opens
the sessions list beside it, and `:open <name>` another session in its place.
Each chat loads its recent history when you open it. You can type while it loads.

```
:setlocal coordinator=<agent>   this project's coordinator runs that agent; sessions=<agent> for its sessions
:setlocal reopen_compact=ask    a session the coordinator reopens past compactwarn: compact first, ask you, or off
:setlocal auto_compact=90       past this context %, a session compacts before its next turn; 0 never
:setlocal textwidth=90          the widest column of chats and artifacts; 0, the default, is the full width
:setlocal sessions&      back to the config; sessions? shows it; no argument shows all
```

- `<CR>`, `:b` or `:open` from the sessions list opens the session in the
  list's place, so it shares the screen half and half. `<C-o>` there brings
  the list back. `<leader>s` goes to the list, or brings it back in a column
  of its own.
- `:sessions all` lists every project and its sessions, as `neoharness ls`
  does. It is read-only and does not update; run it again to refresh.
- Each pane has a status line at its foot, a bar as in Vim: its name and
  state on the left; for a chat, its queue, branch, model and context on the
  right. The pane with focus has a brighter bar (`StatusLine`), its name in
  bold, and the branch, model and context in their colors; the others have
  a quieter bar (`StatusLineNC`) and dim text. The last
  row of the screen is the command line, with the project, `◆ N waiting`
  (the count of the waits list) and how many sessions run on its right.
- The screen holds still. A running session's `●` turns to `◉` and back
  every 0.8 s, the live tool row spins 4 times a second, and times change
  once a minute (`now`, `4m`, `1h05m`). A reply streams in as the agent
  writes it, drawn at most 8 times a second. Nothing else moves on its own:
  the `◌` of background work holds still. The
  cursor is a block in Normal and Visual mode and a line in Insert, as in
  Vim, and it does not blink.

## Sessions

A project starts with one session, `main`, and `:open` adds more. For work
you want split, `<leader>c` or `:coordinator` makes a coordinator the first
time and opens it after that: tell it the goal, and it opens sessions for the
parts. It has no tools to read files, run commands or change code: it
manages, and sessions do the work. Sessions cannot message it, so its chat
holds only your talk with it. You can open and close sessions yourself, with
or without one:

```
:open <name>                      open a session, and write its brief in its prompt
:open <name> <brief>              open a session that starts on the brief at once
:resolve [name]                   close a session
:reopen [name]                    bring it back with its conversation
:stop [name]                      stop the running turn of a session
```

A session runs in the project folder. A long brief is easier to write in the
prompt, where `<C-j>` starts a new line. To send a session a message, write
in its chat. With no name, a command acts on the session in the window or on
the sessions list's row. `<Tab>` completes the names: `:reopen` offers the
resolved sessions, `:resolve` the open ones.

| State | Meaning |
|---|---|
| idle | nothing to do |
| running | a turn runs, or messages wait in the queue |
| background | its turn ended, but work it started runs on, such as a shell or a subagent |
| waiting | a permission request, or the loop guard paused it |
| failed | its turn ended in an error, and nothing came after it; the next message clears it |
| resolved | closed; `:reopen`, or a message from you or the coordinator, brings it back |

- The sessions pane groups sessions by state, each group with its count
  (`waiting · 1`): what waits for you and what failed on top, then what
  runs, then background work, then what is idle. Resolved sessions fold into `▸ N resolved`. A
  row is the state's glyph, the name, and on the right how long the session
  has been in its state (`now`, `4m`, `2h`, `6d`); a waiting session has a second row
  with what it waits for, such as `permission · Bash  psql -c …`. Any other
  session with a todo list has a second row with its progress and the item
  in hand, `3/7 · wire the parser`, or `7/7 done`. `K` on a
  row shows the session's last reply on the command line.
- A session in the background state shows `◌` and how much runs, `2 in
  background`, or `2 subagents` when all of it is subagents, on its row and
  its status line. When the work ends, the agent
  starts a turn by itself to read the result. A message to the session runs at once; it does not wait for the
  work. A server restart ends the work, so an update waits for it.
- A row that changes group moves only when your cursor is not in the
  sessions pane or on the command line, so nothing moves under you; then it
  shows a light background for 1.5 s.
- To delete a session, press `<C-d>` on it in a picker, then `y`. This cannot
  be undone. This works for the coordinator too.
- A session runs at most 20 turns in a row that you did not start. Then it
  waits for you.

### Writing to a session

- `i a o A I` writes in the prompt at the end of a chat. `<CR>` sends,
  `<C-j>` makes a new line, `<Esc>` goes to Normal mode.
- The prompt is a part of the chat buffer. Vim motions, changes, undo and
  Visual mode work in it. The draft is shaded while the cursor is in it,
  with an unshaded row above and below. Wrapped lines and new lines align
  under the first line. Only the first visible row has a `▎` marker: muted
  when idle and Iris while typing.
- An Iris `▎` marks each row of what you sent, so each turn's start is easy
  to find. A muted line closes each turn: `done 4:33 PM · 1m 45s`, when it
  ended and how long it ran from the message that started it.
- Set `neoharness.o.chat_layout = "turns"` in `init.lua` to show the reply
  before its tools. The tool calls sit in one fold below the reply. The fold
  shows the latest tool while the turn runs, then shows the turn time.
  Use `za` to open the fold or `:help` for the usual keys.
  `"chronological"` is the default.
- The subagents a turn starts show as one group in the chat,
  `▾ 3 subagents · 2 running · 1 done`, a row each: its name, what it does
  now or the first line of its report, and how many tools it used. A row
  changes in place, so nothing moves. Their own text and tool calls stay
  out of the chat and out of the turn's count. Once all are done, your next
  message folds the group; `za` opens it. `<CR>` on a row shows the
  subagent's own work. A subagent that never said it ended and that the
  server no longer runs, as after its process or the server stopped, shows
  `ended with its session`.
- A message from the coordinator longer than 3 rows, such as a session's
  brief, folds to one row, `▎ from coordinator · brief ▸`. `za` on it
  opens it.
- When you read above and the session writes on below, the row over the
  prompt says `↓ more below` until the end is in view again. It moves
  nothing.
- Messages sent while a session is busy wait in a queue and show dim at the
  end of the chat. `<CR>` on one sends it now: the running turn stops, and
  the queue goes in the next turn at once.
- When you come back after 2 minutes or more away, a chat shows its recap
  as dim text just above the todo line and the prompt, `※ recap: …`: where
  the session's work stands, in its own words, as in Claude Code. Away is
  the terminal without focus, or no key for that long when the terminal
  sends no focus events. `<Esc>` or `q` closes it, and so does a message to
  the session; it comes back
  only with a newer recap. A running turn hides it. `:recap` shows the
  recap of the chat in the window again, even after you closed it.
- While the session has a todo list, one line above the prompt
  shows it: `▸ 3 of 7 · ` and the item in hand. `za` or `<CR>` on the line,
  or `<leader>T`, unfolds it into every item: done ones checked and struck
  through, the one in hand `●`, the next ones `○`. A done list stays,
  `▸ 7 of 7`, until your next message; `<leader>T` and `:todo` still show it. A done task in a reply or an artifact (`- [x]`) is struck
  through too.
- `u` with an empty prompt is Esc in Claude Code: your last message comes
  back to the prompt to edit, while the agent has not answered it yet. A
  queued one leaves the queue; a running turn stops, and the message
  leaves the chat. If the agent had begun on it, its next turn hears that
  you took it back.
- `<C-c>` in Normal mode stops the running turn of the chat in the window,
  or of the session on the sessions list's row, as Vim's interrupt key does.
  `x` on the chat's transcript and `:stop [name]` do the same. The running
  glyph stops and the chat says `Interrupted.`; the agent keeps the work it
  did, and your next message starts a new turn. A permission request is
  denied. Messages queued behind the turn wait,
  paused, until you write or `<CR>` on one. `<C-c>` in Insert does nothing,
  so a `<C-c>`, or two, typed to leave Insert never stops a turn; `<Esc>`
  never stops one.
- `:image` puts the picture on the clipboard in the prompt, after the
  cursor, as `[image 1]`; `:image <file>` takes a file. A terminal cannot
  paste a picture, so this does it. The picture goes to the agent with the
  message, as in Claude Code; delete the token and it does not go. Up to 5
  per message, png, jpeg, gif or webp; a big one is made smaller first, to
  1568 pixels on its long side. On macOS the clipboard is read with
  `osascript`, on Linux with `wl-paste` or `xclip`. `u` that takes a message
  back brings its pictures back too.
- `/` at the start completes slash commands, each with a line about what it does when the agent gives one. `/model`, `/effort`, `/clear` and `/compact` are always there. `@` completes sessions and files.
- `!<command>` at the start runs a shell command in the session's folder. The
  output goes to Claude with your next message.
- `/clear`, `/compact`, `/model <name>` and `/effort <level>` work per
  session.
- Send `/model` by itself to open the model picker. The title shows the
  current model when known. Type to filter and press `<CR>` to select a
  model for the next turn.
- In an OpenCode chat, `/goal` and `/automation` open OpenCode's own
  terminal UI for the command. OpenCode manages the goal or schedule there.
  Quit OpenCode to return to neoharness. Output from that screen stays in
  OpenCode's transcript.

### Permissions

Turns run in Claude's auto permission mode. When Claude asks for approval, a
card shows above the prompt: a bar in gold, the tool, and the full command,
up to 8 rows. When a subagent asks, the tool row says which one,
`Bash · from run the tests`. Its last row is a muted hint of the keys:

```
<leader>a   :allow           allow once
<leader>A   :always          allow always, for what the card shows after "always:"
<leader>x   :deny [reason]   deny
```

"Always" covers only what the card names, such as `git push`, a folder or
a domain. A request that is risky every time, such as a force push, a
chained command or `rm`, offers no "always".

## What waits for you

Permission requests and failed turns wait for you. The command
line counts them, `◆ 2 waiting`, and the title of the terminal's tab says
`◆ api` in place of `api`, so you see it from another tab. Nothing else calls
you. A session that needs a decision asks it at the end
of its reply and goes idle; that does not count as waiting.

In a Rex tab, neoharness also tells Rex the state of the project
([program status](https://www.superlogical.com/rex/docs/build/program-status),
`app=neoharness`): `blocked` while a permission waits, `error` while only a
failure does, and `working` while a session runs. If a turn finished while
the tab was out of focus, neoharness reports `done` once no session is
running or waiting. The message names the session and can include a short
reply preview. Focus the tab again to clear `done`. Rex controls the indicator
and system notification in **Settings → Notifications → Program Activity**.

- `]q` and `[q`, or `:cn` and `:cp`, go to the next or previous one, oldest
  first, and open its session at its card. `<C-o>` goes back.
- `:waits`, `:copen` or `<leader>pq` shows the list, with how long each has
  waited. `<CR>` goes to one, `<C-d>` dismisses a failure, and typing filters.
  The list follows the server while it is open: one that is done stays, muted,
  until you close it.
- One leaves the list when it is done: answered, dismissed, stopped, or the
  session runs again.
- `:messages` or `<leader>nh` keeps what the command line said and what
  waited.
- When a session's context passes 80%, its status line shows
  `ctx 82% · /compact` in red: every turn sends the whole context again, so
  `/compact` then saves tokens. `neoharness.o.compactwarn` changes the
  percentage. Past 90%, the session compacts by itself before its next
  turn, and its transcript says so; `auto_compact` in the server setup or
  `:setlocal auto_compact=<n>` changes that, and `0` turns it off.

## Artifacts

Artifacts are markdown documents that agents write for you: plans, designs,
reports. They belong to the project, and every session can read them.

- `<leader>pa` picks one. `<CR>` on a `◇` line or on an artifact name in a
  chat opens it too. It opens in the current window, and `<C-o>` goes back.
- The open document reloads when an agent writes a new version.
- `:e`, or `i a I A o O`, shows the markdown source for editing. `:w` saves.
  If the agent wrote since, the server merges by blocks: changes to different
  paragraphs, lists, tables or code blocks both stay, and so do changes to
  different lines of one block. Changes to the same lines are refused:
  `:w!` saves over them, `:e!` takes the agent's version, and `:diffoff`
  closes the diff of the two. `:wq` or `:x` saves and closes the window.
- The agent sees your edit as a diff in its next turn.
- `gx` opens the link under the cursor. In a Rex tab it
  opens on the computer you sit at, also when neoharness runs on a remote host.
- `:page <name>` makes a page, unless it is there already, and links it at
  the cursor as the agents write a link: `` `name` ``.

## Keys

`<leader>` is `<Space>`. Vim motions, operators, search, marks, macros and
`<C-w>` window keys work as in Vim.

| Keys | What |
|---|---|
| `<leader><leader>` `<leader>pb` | pick a buffer (sessions and artifacts included) |
| `<leader>ps` | pick a session; `:reopen <Tab>` offers the resolved ones |
| `<leader>pa` | pick an artifact |
| `<leader>pg` | search every transcript |
| `<leader>pq` | what waits for you |
| `]q` `[q` | next/previous thing that waits for you |
| `<leader>s` | sessions pane |
| `<leader>c` | the coordinator; made the first time |
| `]m` `[m` / `]b` `[b` / `<C-^>` | next/previous message (heading in an artifact) / session / alternate buffer |
| `gO` | outline: messages, or headings in an artifact |
| `za` `<leader>e` | open or close a turn's tool calls, its subagents, or a brief from the coordinator |
| `<CR>` on a tool call | its diff, or what it printed, read-only; `<C-o>` goes back. The fold counts the lines a turn changed, `+12 −3` |
| `<CR>` on a subagent | its own work, read-only: its brief, folded, its tool calls and its text, and its report; it follows the work while open, and its status line says its state; `<C-o>` goes back |
| `:diff turn` | what the turn under the cursor and its subagents changed, by file. A `sed -i` or other command that edits a file does not show here |
| `]c` `[c` `gf` | in a diff: next/previous change; the file in `$VISUAL` or `$EDITOR` at that line |
| `:diff` `<leader>g` | the project's work tree as git sees it: unstaged, staged and new files, a line each, as in fugitive. `=` shows a file's diff inline. Changed words in a changed line are marked. `:diff!` refreshes the current diff and keeps your cursor on its line |
| `s` `u` `-` `X` | in `:diff`: stage, unstage, toggle or discard the file, hunk or Visual lines under the cursor, as in fugitive. `X` keeps a copy in the repository's `.git/neoharness/` and says the `git apply` that brings it back; it does not delete new files |
| `=` `>` `<` | in `:diff`: toggle, show or hide a file's diff inline; on a section's heading, of each file in it |
| `cc` `ca` | in `:diff`: `git commit`, `git commit --amend` with your editor |
| `:diff <rev>` `:diff a..b` `:diff a...b` | one commit, or a range; `...` from the merge base. Read-only: `s u - X cc` say so |
| `:diff @` `:diff <branch>` | a branch against its parent in the stack, from the merge base, as its pull request shows it. The parent is `git config branch.<name>.neoharness-base` when set, else the branch's upstream when it is local; else the header says `base guessed`: the nearest local branch it contains, then `main` or `master` |
| `:diff #123` | pull request 123, with `gh`: its title, base and head, checks and review. It fetches the commits this clone does not have, into `FETCH_HEAD` only. `:diff!` reads it again |
| `]p` `[p` `:stack` | in `:diff`: the next branch up the stack, the one below; a picker over the stack. With `gh`, the stack is your open pull requests, each after the one its base names; without, your local branches and their parents |
| `gx` | in `:diff` of a pull request: the pull request in the browser |
| `<CR>` `gf` | in `:diff`: the file at the line, in your editor; in a range whose head is not checked out, read-only at the head |
| `ga` `:note <text>` | in `:diff`: a review note on the hunk or the Visual lines; `ga` opens `:note` for its text |
| `:send [session]` `:notes` `:notes!` | every note to a session as one message, so it fixes them in one turn: the session you opened `:diff` from, else the coordinator; show the notes; drop them |
| `:Git` `:G` `:Git blame <file>` | [fugitive](https://github.com/tpope/vim-fugitive) in your Neovim, on the project, with the TUI put away; `:q` comes back. It sees what commands changed too. The sessions run on meanwhile |
| `v V y yy` `<leader>y` | select and yank; every yank also goes to the system clipboard |
| `<C-v>` | select a block of columns; `c` types the same text on each line. In the sessions list it opens a split |
| `<C-h/j/k/l>` `<Tab>` | move between windows |
| `<leader>nh` | `:messages` |
| in pickers: `<CR>` `<C-v>` `<C-x>` `<C-d>` | open, split right, split above, delete (after `y`) |
| in Insert, on the `:` line, in pickers: `<C-u>` `<C-w>` | delete to the start of the line, a word back |
| on the `:` line, in pickers: `<C-b>` `<C-e>` `<Left>` `<Right>` | to the start, the end, a character back, forward |

The mouse works too: a click focuses a window and puts the cursor there, a
double click is `<CR>`, and the wheel moves the window under the pointer.
A click on the prompt starts writing. Hold Shift (Option in some terminals)
to select text with the terminal.

## Commands

`:b <name>`, `:ls`, `:split`, `:vsplit`, `:only`, `:sessions`, `:artifacts`,
`:waits`, `:messages`, `:help`, `:q`, `:qa`, `:q!`, `:qa!`. `:do <action>
key=value` runs an action, as `neoharness do` does; `:<Tab>` completes every
command.

`:todo` shows the todo list of the session in the window: what it plans to do,
what it does now and what is done, struck through. It follows the work as
the session changes the list, and `<C-o>` goes back. `:todo <name>` shows another session's. The
list belongs to the conversation, so `/clear` and `/compact` empty it. The
session prompt asks sessions to keep one for work of more than a few steps;
the coordinator keeps none. `todos = false` in `setup()` turns todo lists
off (see [configuration](configuration.md)).

An OpenCode session can show an estimated percent and what remains above the
prompt and on its row in the sessions list. `~40%` is the model's estimate;
`3 of 7` counts the todo items. Automatic estimates start 30 seconds into a
turn and repeat every 30 seconds. The estimate goes away when the turn ends.
It works with todos off. `:progress` asks the current idle session, and
`:progress <name>` asks another. The result appears in the notice line.
Each estimate is a separate model call that stays out of the chat. `:cost`
shows its cost, and `progress = "off"` turns off automatic estimates.

`:cost` shows what the project cost: in all, today, the last 14 days as
bars, by session and by model, and the turns that cost the most. `<CR>` on a
session or a turn opens it. `:cost all` adds up every project. The days,
the models and the turns count from when the server began to log each turn;
the totals count every turn. Cost shows nowhere else, not on the status
line.

`:q` on the last window and `:qa` quit. The server and its turns run on, so a
session that works keeps working, and the next `neoharness` shows where it
is. `:qa!` also drops unsaved artifact changes.

## The server

The server runs the sessions in a background process, as the tmux server does.
The first `neoharness` starts it, and every other one shares it.

```
neoharness ls              every project and its sessions, with their states; starts no server
neoharness do <action> [KEY=VALUE...]   run an action, from this folder's project
neoharness actions         every action, with its arguments
neoharness events [--json]   what happens, a line each, until the server stops
neoharness server start    start the server in the background
neoharness server stop     stop the running turns and the server
neoharness server restart  stop it and start a new one, e.g. after an upgrade or an init.lua change
neoharness server status   pid, uptime, running turns, version
neoharness server serve    run the server in this terminal
neoharness version         the commit this neoharness was built from
```

`neoharness hub ...` and `:hub restart`, the old names, still work.

- After `server stop`, an open TUI says the server stopped and waits. It does not
  start a new one; `server start` brings it back. If the server goes away by
  itself, the TUI starts a new one.
- After an update the server still runs the old build. The TUI
  sees it when it connects and restarts the server on the new
  build: at once when no turn runs, else when the turns end, so an update
  cuts no turn. `:server restart` does it by hand, after a yes when turns run.
  `server status` also says when the server is from another build.
- Each session keeps its Claude session, so a new server continues every
  conversation.
- The sessions run on when the TUI closes. `neoharness ls` shows them all,
  as `tmux ls` does: each project, the last used first, then each session
  with its state, how long ago it changed and what it waits for.
