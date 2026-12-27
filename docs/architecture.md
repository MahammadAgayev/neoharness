# Architecture

```
 neoharness (TUI) ──unix socket, HTTP + SSE──▶ server (background process)
                                               ├─ state of all workspaces and sessions (only writer)
                                               ├─ one turn at a time per session → a kept claude -p process
                                               └─ MCP server http://127.0.0.1:<free port>/mcp (token = which session)
```

In the code, a project is a `workspace` and a session is a `session`; the id
an agent resumes is its `Conversation`. Data an older neoharness wrote with
`thread` names is moved to `session` names when the server starts
(`server/workspace/migrate.go`).

Lua plugins run only in the server, in one Lua state. The built-in ones are
in [`plugins/`](../plugins); a file of the same name in
`~/.neoharness/plugins` takes the place of one.

```text
init.lua + plugins/*.lua -> server -> rows, keys, commands, colors -> every TUI
TUI key or command       -> an action in the server               -> new rows
```

A plugin's widgets render when its session or its state changes
(`server/script/widgets.go`). The rows go to every TUI in the session's view,
and Go wraps, clips and draws them (`tui/widget.go`). Folds belong to a
window, so the TUI keeps them. The prompt dock holds its widgets still while
typing.

When a plugin asks the person (`ui.pick`, `ui.input`), the prompt is the
reply to the TUI that called the action. The answer is a new call, with the
prompt's token, and its reply is what the plugin does next
(`server/script/ui.go`).

`:reload` loads a new Lua state in the server. If that fails, the old one
stays. If not, an update tells every TUI to take the new plugins and to run
`init.lua` again for its own options, keys and colors.

## The server

- The server is the only part that runs Claude and writes state. The TUI keeps
  no state of its own.
- The server is a process of its own, as the tmux server is. When no server
  answers on the socket, neoharness starts `neoharness server serve` in a new
  session and waits for it. Every TUI shares that server, and turns run on after
  they close.
- `neoharness server stop` asks the server over the socket to stop. It stops the
  running turns, sends a last `stopped` update and exits; SIGHUP and SIGTERM
  do the same. A TUI that gets `stopped` waits for a server and does not start
  one. A TUI that loses the server without it starts a new one.
- Reopening loses nothing. Each session keeps its agent's conversation id
  on disk (a UUID for Claude, `ses_…` for opencode), and the next turn
  continues it. A message from the
  person or the coordinator reopens a resolved session; another session's is
  refused. When the coordinator reopens one past `compactwarn`,
  `reopen_compact` compacts first, holds the message until the person
  writes (a note in the chat says why), or does nothing. Past `auto_compact`, the next turn of any session is a
  `/compact` first; the server decides it in `kick`, so it runs only between
  turns.
- A chat reads its recent transcript in the background when it opens.
  The server reads from the end of the log. It gives each entry a file
  position, so the client can join that history with live updates without
  showing an entry twice.

## Turns

The engine starts and ends prompted turns and agent-started follow-up turns
through the same lifecycle (`server/turn_lifecycle.go`). Waiting on background
work does not start the turn clock. Adapters can report when a prompt starts
with its real conversation ID. Progress registers a listener and uses the
prompt's context, which the adapter cancels when the prompt ends.

A conversation runs in one `claude -p` process with `--input-format
stream-json`, `--output-format stream-json`, `--include-partial-messages`,
`--session-id` on the first start and `--resume` after, `--mcp-config`,
`--permission-prompt-tool
mcp__neoharness__permission_prompt`, `--permission-mode auto` and
`--append-system-prompt`. Each turn is one line on its stdin, and ends with
the `result` record. Claude keeps the conversation, and the server keeps the
UUID.

- The process stays for the next turn, so a turn does not pay for starting
  claude, its hooks and MCP servers. It ends after 5 minutes without a turn,
  when the model, effort, folder or system prompt changes, and when
  neoharness stops. The next turn starts a new one with `--resume`.
- The server gives every turn the system prompt as it is now. Claude keeps a
  conversation's first prompt on resume, so the adapter adds
  `--system-prompt-snapshot off`: a workspace that lives for months gets the
  current prompt after a restart, with its conversation. A claude too old to
  know the flag runs without it.
- Stopping a turn asks claude to interrupt it, and the process stays. A
  turn that does not end in 3 seconds is killed.
- The coordinator runs with `--tools ""` and `--strict-mcp-config`: only the
  neoharness tools. It manages and cannot do a session's work, and its context
  stays small.

- The reply streams as the model writes it. The adapter sends the text so
  far of the message it writes now; the server sends the newest of it at most
  every 50 ms as a `delta` update, with `text`. A delta is never in the
  transcript: the `text` event that follows replaces it, and a turn that
  ends without one sends an empty delta, which drops it. An agent that
  cannot stream sends none, and the reply comes whole.
- Messages that arrive while a session is busy wait in a queue. All of them
  go into the next turn as one prompt.
- A session that needs a decision from the person says so in its reply.
  The adapter turns off Claude's own question tool, which no one can answer
  under `-p`. Old journals and transcripts still hold questions from the
  `ask` tool, which is gone: a journal's open question waits for nobody, and
  a transcript shows its questions as history.
- The person's message can hold images: png, jpeg, gif or webp, at most 5
  per message and 3.75 MB each (5 MB as base64). The server reads the type from
  the bytes and keeps each image in the session's `images/` folder. The text
  names them `[image 1]`, `[image 2]`; when one turn reads several messages,
  the server numbers them again for the whole turn. The Claude adapter sends
  them as image content blocks before the text, on the session's stdin.
- Every coordinator turn starts with the board: each open session, its state,
  the permission it waits for, the error of a failed last turn, and any
  plugin board lines. The workspace journal keeps plugin news, artifacts
  written, and the start of a reply after a turn ran tools without a
  plugin summary. The board
  shows what came after the workspace's `boardSeq` once, as a `New:` line
  under the session, then moves `boardSeq` to the end; a restart keeps it.
  Nothing wakes the coordinator for news: only the person's messages do.
- The coordinator's chat is the person's. Sessions cannot message the
  coordinator; it learns of them from the board.
- Send now stops the running turn, so the queue goes in the next turn at
  once. Stop leaves the queue waiting: the session is paused until the
  person writes or sends now.
- To an agent, a stop cancels the turn's context: the agent asks its CLI
  to interrupt the turn, keeps the conversation, and returns once the turn
  stopped. Claude gets an `interrupt` control request on its stdin.
- A turn can leave work running in the background: Claude's background
  shells and subagents. The adapter counts it from claude's
  `background_tasks_changed` records and gives the count with the turn's
  result. The session is then `background`, not idle, and the server keeps
  reading the session: when the work ends, claude starts a turn by itself
  to read its result. That turn shows and ends as any other, and the
  process is not ended for idleness while work runs. A message goes in at
  once, as claude takes one while its work runs.
- A subagent's messages carry `parent_tool_use_id`, the call that started
  it. The adapter gives their events that `Parent`, so the subagent's text,
  tool calls and context are not the session's. Its `task_*` records become
  `subagent` events: name, brief, what it does now, tool count, state and
  report. They go into the transcript, and the latest one per subagent
  stands. The session view lists the subagents that run now; one the
  transcript says runs but the view does not list ended with its process.
  While the server reads a session for its background work, only
  the agent's own records start a turn.
- From each turn the adapter reads the slash commands, the model, the
  context size and the cost. The status line shows the model and the
  context; the cost shows only in the cost view.
- Under `-p`, `/clear`, `/compact`, `/model`, `/effort` and `!` do not work
  as in the interactive CLI, so the server does them itself.

### opencode

An opencode conversation runs in one `opencode acp` process: the Agent
Client Protocol, JSON-RPC over stdio (`server/agent/opencode`).

- `session/new` makes the conversation and names it `ses_…`. The agent
  returns that id in `Result.Conversation`, and the server keeps it in place
  of its own UUID. A later process continues it with `session/resume`. An id
  that is not `ses_…` is `Lost`, and the server starts a new conversation.
- The session runs as an inline agent, `neoharness`, set in
  `OPENCODE_CONFIG_CONTENT`. The system prompt goes in a file that the
  agent names in `instructions`, which opencode adds to its own prompt.
  Shell commands and edits ask; the rest goes ahead.
- opencode asks with `session/request_permission`. The agent answers a
  read-only command (`agent.ReadOnly`) itself, and asks the person the rest
  through `Request.Permit`, which is the server's `Permission`: the same
  card, rules and scopes as Claude's. It never sends opencode's own
  "always", so the rules stay in one place.
- `/model` and `/effort` become `session/set_config_option`. A stop is
  `session/cancel`; the process stays.
- opencode calls MCP tools from code in its `execute` tool. A call whose
  code runs `tools.<server>.<tool>(…)` shows as that MCP tool.
- `usage_update` gives the context and the session's cost so far; the
  agent reports the change since the last turn.
- `session.ask` uses OpenCode's `session.generate` endpoint to ask about
  the existing conversation. The answer stays out of the transcript.
  The progress plugin checks every 30 seconds by default when enabled.
  When the turn ends, the server cancels the question and clears the
  plugin's turn state. Side questions that return a charge count separately.

## MCP tools

The server is named `neoharness`. The bearer token tells which session calls,
so no session can act for another session or another workspace.

| Who | Tools |
|---|---|
| all sessions | `whoami`, `workspace_status`, `send_message` (to sessions only), `wake_me`, `write_artifact`, `read_artifact` |
| sessions only | `read_session` |
| coordinator only | `open_session`, `resolve_session` |
| internal | `permission_prompt` |

The coordinator has no `read_session`: it decides from the board, and asks a
session with `send_message` when the board is not enough. So it cannot read a
transcript and retell it; the person opens the session for its details.

A turn ends when Claude's reply ends, and only a message starts the next
one. `wake_me(minutes, note)` asks the server for that message later, for work
that outlives the turn, such as a long benchmark. A session has at most one
wake-up; it is saved with the session, so it survives a restart, and one
whose time passed while the server was down comes at once. Go timers stop while
the computer sleeps, so the server also checks the wall clock each minute: a
wake-up comes at most a minute after the computer wakes. The sessions list
shows `wakes at 16:52` on an idle session that has one, and never a time that
has passed.

When enabled, the recap plugin registers `recap(text)` for both roles.
It stores the note in session state. The TUI shows the note above the
prompt when the session is not running.

## Journal

The transcript is what a session said and did; the journal is what
happened to it that matters outside its chat (`server/journal.go`). Each
workspace has one, `journal.jsonl`, append-only. An entry is `{seq, at,
session, kind, id, text, tools}`, and `seq` rises across the server.
The kinds: `opened`, `started` (a turn), `turn` (it ended well: the reply's
first line and how many tools it ran), `failed`, `plugin`, `artifact`,
`asked`, `permission`, `decided`, `paused`
(the queue waits for the person: after too many agent turns, a stop, or a
full context), `resumed` (it goes on, or is empty), `wrote` (the person
wrote to the session), `dismissed` (a skip, or a failure taken off
the waits list), `resolved`, `reopened`.

The journal is the only record of what waits on a session and why its queue
holds. The server keeps a cache of it per
session, built from the journal at start and changed by each new entry
through the same function, so the session's state, its view, the board and
the waits list cannot disagree with it. `session.json` keeps none of it.

The coordinator's board reads what came after `boardSeq` (in
`workspace.json`). An entry goes once it is 7 days old and, where the
project has a coordinator, its board has read it; a journal keeps at most
2000 entries. An entry that something open rests on, such as a failure not
dismissed yet, stays however old. At start the server moves what came before the
journal into it once: the old `news.jsonl`, and the news, pause and failure a
`session.json` kept.

## What waits for the person

The waits list is each pending permission and failed last turn, in every workspace, oldest first (`server/waits.go`). It comes from the
journal: an entry opens a wait, and a later one closes it.

- A permission closes when it is `decided`, answered or not.
- A failure closes when a turn starts, or when the person dismisses it:
  `DELETE /workspaces/{w}/sessions/{s}/waits/{id}`. A permission is answered
  instead.
- `resolved` closes everything.

`GET /waits` returns the list, and a `waits` update carries the whole list
each time it changes (no `waits` field is an empty list). A client shows its
own project's part. Failures survive a restart, as the journal
does. A permission does not, as its turn ends with the server: at start the server
writes it as `decided`.

## Permissions

When Claude asks for approval, it calls `permission_prompt`. The server holds
the call open, sets the session to waiting, and the TUI shows a card. The
turn's 4-hour limit stops while a permission waits.

- Your own Claude settings and allow-lists still apply.
- The server's own tools are always allowed.
- "Allow always" stores a rule per session for the request's scope, which
  the card shows. The adapter chooses the scope: for Bash the command and,
  for tools such as git, go and npm, its subcommand (`git push`); for a
  file edit the session's folder; for a fetch the domain; else the whole
  tool.
- Some requests have no scope, so they always ask and the card offers no
  "always": a Bash command with `;`, `&`, `|`, `` ` ``, `<`, `>`, a newline
  or `$(`; a destructive flag such as `--force`, `--hard` or `-rf`; a
  command that runs other commands or deletes, such as `sh`, `env`,
  `python`, `rm` or `curl`; a file edit outside the session's folder.
- A pending request is denied when its turn ends.

## Data on disk

```
~/.neoharness/server.sock                                          local API socket (0600)
~/.neoharness/server.log                                           server log
~/.neoharness/server.lock                                          held while a server runs, so a home has one server
~/.neoharness/workspaces/<workspace>/workspace.json                name, folder, deleted, the board's place in the journal
~/.neoharness/workspaces/<workspace>/sessions/<name>/session.json  state, queue, conversation (0600: it holds the MCP token)
~/.neoharness/workspaces/<workspace>/sessions/<name>/events.jsonl  transcript, append-only
~/.neoharness/workspaces/<workspace>/sessions/<name>/images/       images the person sent, named by content
~/.neoharness/workspaces/<workspace>/sessions/<name>/tools/<hash>.json  a tool call's output and file change, named by a hash of the call's id; the output's start and end, 256 KB at most
~/.neoharness/workspaces/<workspace>/artifacts/<name>.md / .json   artifact text / metadata
~/.neoharness/workspaces/<workspace>/costs.jsonl                   one line per paid turn: when, session, model, cost
~/.neoharness/workspaces/<workspace>/journal.jsonl                 the journal: what happened to its sessions
```

The server was called the hub before. A server still takes `hub.lock` as
well, so it never runs beside a server of an older neoharness, and clients
look for `hub.sock` when `server.sock` does not answer.

`GET /cost?workspace=<name>` adds up what a workspace cost; with no name,
every workspace. The totals per session count every turn. The days, the
models and the turns that cost the most come from the cost log, which
began later, so they start at its first line (`since`).

An artifact belongs to the session that wrote it last. The person's edit
reaches that session as a diff before its next message. A save from version
0 to a new name starts a document the person writes: the coordinator holds
it and reads it in full on its next turn.

A save from an older version merges by blocks. A block is a run of lines
between blank lines, with fenced code and lists kept whole. Changes to
different blocks both stay, and a block neither side touched comes out byte
for byte. Where both changed one block, its lines merge as a merge tool
does; changes to the same lines are refused. `POST
/workspaces/{w}/artifacts/{a}/merge {text, base, baseText}` gives the merge
a save would get, and writes nothing: `merged` keeps the edit's side where
it conflicts, and each conflict gives its line ranges, `[first, end)` from
0, in the base, the edit (`ours`), the newest version (`theirs`) and
`merged`. A client maps the ranges to its own blocks.

A session's state is not stored. The server calculates it from the stored
fields each time, so it cannot drift. `failed` comes after resolved,
waiting and running: the last turn failed and nothing came after it. It
stays until the session runs again or the person dismisses the failure.

A session's view also says what can be done to it now, in `can`: `stop`,
`takeback`, `answer` and `always`. The server fills it from the same rules
`Stop`, `TakeBack` and `Answer` act on, so a client offers only what works:
a paused session waits, but has no `stop`.
