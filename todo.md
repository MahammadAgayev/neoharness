# To do: see the work, comment on it, script it

For the next session. Nothing here is started.

Four steps, one PR each, in this order. Each step works without the next one.

| Step | You can |
|---|---|
| 1. Diffs and tool output | see what a turn changed and what its commands printed |
| 2. Any markdown file | open, edit and save `docs/plan.md` as you do an artifact |
| 3. Comments | select lines in a reply, a diff or a document, and send a note about them |
| 4. Lua | react to a turn, add commands, read and write to sessions |

Markdown files come before comments, so comments work in files from the start.

## What `claude` gives us

Checked with one real `claude -p` run:

| Tool | What comes back |
|---|---|
| Edit | the file, and the change as hunks with line numbers (`structuredPatch`) |
| Write, new file | the text, and no hunks |
| Bash | its output; stderr came mixed into `stdout` |
| Bash that edits a file (`sed -i`) | no diff, only a hint that a file changed |
| Failed Bash | `Exit code 3` |

So a turn's diff from tools misses what commands change. For that, step 1 opens
fugitive, which shows everything git sees.

Today the adapter drops all of this except the first line of an error
(`server/agent/claude/claude.go`, `case "user"`).

---

## 1. Diffs and tool output

```
  ▸ 4 tool calls · +12 −3          za unfolds
      Edit  server/waits.go  +12 −3   <CR> opens the diff at this change
      Bash  go test ./server  41 rows <CR> opens the output
```

| Command | Shows |
|---|---|
| `:diff` | what the turn under the cursor changed, by file |
| `:Git` | [fugitive](https://github.com/tpope/vim-fugitive) in your Neovim, on the whole project |

**Fugitive, not a git view of our own.** Fugitive is a Vim plugin, so it needs a
real Vim and cannot load into neoharness. But neoharness can step aside, as git
does for a commit message: `:Git` suspends the TUI and runs
`nvim -c 'Git' -c 'only'` in the project folder, and `:q` brings you back.
`:Git blame server/server.go` and other arguments go along. So staging, commits,
blame and side-by-side diffs come for free. The turns run on meanwhile.

`:diff` stays, but small: git does not know what one turn or one session
changed, and several sessions share the folder.

In a diff, `]c` and `[c` go to the next and previous change, and `gf` opens the
file in `$EDITOR` at that line.

**Build**

- `server/agent/agent.go`: a new event `KindToolDone` with `ID`, `Output`, `File`
  and `Hunks`. These fields are neutral; only the adapter reads Claude's names.
- `server/agent/claude/claude.go`: fill it from `tool_use_result`. A new file is
  one hunk of added lines.
- `server/workspace`: save each result in `threads/<name>/tools/<id>.json`. Keep
  at most 256 KB of output, its start and its end. It goes with the session.
- `api/model`: the tool event gets only `Added`, `Removed` and `Rows`, so a
  long transcript loads as fast as now.
- API: `GET /workspaces/{p}/threads/{t}/tools/{id}`, read when you open one.
- `tui`: a new read-only buffer kind for diffs and output. `$EDITOR` runs with
  the TUI suspended, and `:Git` uses the same code. With no Neovim or no
  fugitive, `:Git` says what is missing.

**Not in this step:** staging, undo, side-by-side view and syntax colors.
Fugitive has them.

**Tests**

- The recorded run above gives the right hunks, counts and output.
- Two edits of one file in a turn both show, in order.
- Output over the limit keeps its start and end, and says how much is cut.
- An old transcript with no saved results still opens.
- `:diff` on a turn that changed nothing says so.

**Done when:** in a real session, an Edit and a `sed -i` both show: the first
in `:diff`, both in `:Git`.

**Check first:** what the tool calls of a subagent look like in the stream.

---

## 2. Any markdown file

Yes, this makes things simpler. The editor already works on markdown text, and
it runs on the machine that has the files. A file also has its history in git,
and an agent needs no special tool to change it.

```
:e docs/plan.md     open it; <Tab> completes markdown files
gf  or  <CR>        on a path such as docs/plan.md in a chat opens it
:w                  save
```

`<leader>pa` lists the project's markdown files after the artifacts. Any path
works, also one outside the project. A name that does not exist starts a new
file on the first `:w`.

**Build**

- `tui`: loading and saving go behind a small interface with two versions:
  the server's artifact, or a file. Today three places call the server directly
  (`tui/app.go`, `tui/diff.go`, `tui/editor.go`).
- Move the merge code (`server/blockmerge.go`, `server/diff.go`) to a package in
  `api`, as the TUI cannot import the server.
- The file's version is a hash of its content. When it changed on disk, `:w`
  merges, and shows both sides when the same lines changed, as for artifacts.
- Look at open files again when the terminal gets focus, when a tool call
  ends, and before `:w`. No timer.
- Tell the agent: after `:w`, the last session that changed the file gets your
  edit as a diff with its next message, as for artifacts.

**The risk is damage to a file.** A save must keep what you did not touch.

**Tests**

- Open and `:w` with no change: the file is the same, byte for byte. Cases:
  no newline at the end, CRLF, tabs, front matter, HTML, tables, an empty file.
- The file mode and a symlink stay as they were.
- The file changed on disk in another paragraph: both changes stay. In the same
  line: nothing is lost, and `:w` asks.
- A file that is not text, or over 1 MB, is refused with a reason.

**Done when:** Neovim and neoharness edit different parts of one file, and both
changes are in it.

---

## 3. Comments

Select lines and press `gc`, or type `:comment`. The lines go into the prompt
of the right session as a quote with their place, and you write under it:

```
> server/waits.go:41-43
> +	if len(ws) == 0 {
> +		return nil
> +	}
Return an empty list here, clients expect one.
```

Go back and comment on more lines; they collect in the same prompt. `<CR>`
sends them all as one message. Nothing new is stored: the comments are text in
the prompt, and all Vim keys work on them.

| Where you select | Place in the quote | Goes to |
|---|---|---|
| a diff | `file:first-last`, in the new file | the session that made the change |
| a markdown file | `docs/plan.md:first-last` | the last session that changed it, else the chat you were in last |
| an artifact | `name:first-last` | the session that wrote it |
| a reply | the text alone | that session |

**Build**

- `tui`: `gc` in Visual mode and `:comment` with a range. It uses the source
  lines a buffer row already knows (`Line.Src`), and diff rows get the same.
- A quote over 30 lines keeps its first and last lines and its place.
- `gc` with no selection comments on the current line.

**Tests**

- One test per row of the table: the place, the text and the session.
- Two comments and one `<CR>` send one message.
- A draft that is already in the prompt stays.
- A comment on a deleted line gives the old line number and says so.

**Done when:** you review a real turn with three comments in one message, and
the agent changes the right three places.

---

## 4. Lua

The test: after each turn that changed files, run the tests and open the
failures. This is 9 lines:

```lua
neoharness.on("turn_end", function(e)
  if #e.files == 0 then return end
  neoharness.system({ "go", "test", "./..." }, function(r)
    if r.code ~= 0 then
      neoharness.open("test failures", r.output)
      neoharness.session(e.session):draft("Fix these:\n" .. r.output)
    end
  end)
end)
```

**The API**

| Call | What |
|---|---|
| `on(event, fn)` | `turn_end`, `waiting`, `document`, `opened` |
| `command(name, fn)` | your own `:Name`, with its arguments and the selection |
| `sessions()`, `session(name)` | name, state, last reply; `:send(text)`, `:draft(text)` |
| `waits()` | what waits for you |
| `selection()` | the selected text and its place |
| `open(name, text)` | a read-only buffer in a split; your cursor stays |
| `system(cmd, fn)` | run a program in the project folder, and get its output later |

**First, fix what is wrong today**

- A wrong key or type in `setup()` gives one clear message. Now it is ignored.
- `command = { "my", "claude" }` works. Now it breaks.
- An `x` map does not run in Normal mode.
- `require("x")` reads `~/.neoharness/lua/x.lua`, and never the project folder:
  a project you cloned must not run code in your TUI.
- `print()` goes to `:messages`. Now it writes over the screen.

**Rules**

- Lua runs only in the TUI's own loop, so no locks. `system` runs apart and
  calls back.
- A callback that runs over 1 second is stopped, with a message.
- An error in a callback shows once and does not stop the others.
- The server reads `init.lua` only for `setup()`. A test checks that every other
  call does nothing there and gives no error.
- Lua cannot answer a permission. A script that says yes for you is a decision
  of its own.

**Limits to know:** a hook runs only while the project is open in a TUI, and
two TUIs on one project run it twice.

**Tests**

- The example above, word for word, with a fake session and a failing command.
- One test per call and per fix.
- The API in `docs/configuration.md` and the one in the code are the same list.

**Done when:** the example works in a real session, and one built-in feature
is moved to Lua with the same tests. The `:waits` list is a good candidate.

---

## Decide before step 2

**Should agents write documents as files in the project, and no longer as
artifacts?** One kind of document is simpler: no versions, no separate store,
two fewer tools for agents. But plans and drafts then show up in `git status`.

My suggestion: keep both now. Decide after you used step 2 for a while.

## Checks for every step

- Tests first. `./scripts/check.sh` passes.
- One run on a scratch server, as in `docs/development.md`.
- `:help`, `docs/` and `README.md` change in the same commit.
- Commits stay under 500 lines.
