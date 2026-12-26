-- neoharness defaults.
--
-- neoharness runs this file first, then ~/.neoharness/init.lua, which can
-- change any of it: copy a line there and edit it. Vim's own keys (motions,
-- operators, :commands, <C-w> windows) are built in and not listed here.
--
-- Binds here take the leader that init.lua sets, so a new neoharness.o.leader
-- moves all of them. A bind runs an action ("ui.sessions"; neoharness actions
-- lists them), keys, an ex command (":ls<CR>") or a Lua function. Binds are
-- for Normal mode unless { mode = ... }, and noremap unless { remap = true }.

neoharness.o.leader = " "
neoharness.o.equalalways = true -- after a split or a close, windows get the same size
neoharness.o.compactwarn = 80   -- past this context %, the status line says /compact; 0 never
neoharness.o.chat_layout = "chronological" -- "turns" puts one tool fold below the reply

-- The server. Its settings take effect when it starts.
require("neoharness").setup({
  reopen_compact = "ask",        -- the coordinator reopens a session past compactwarn: "compact" first, "ask" you, or "off"
  auto_compact = 90,             -- past this context %, a session compacts before its next turn; 0 never
  textwidth = 0,                 -- the widest column of chats and artifacts; 0: the full width. :setlocal textwidth=<n> in a workspace
  todos = true,                  -- sessions keep a task list, shown above the prompt and in the sessions list; false: none
  progress = "turn",             -- estimate OpenCode progress every 30s during long turns; "off" asks only on demand
  coordinator = "claude",        -- the agent below that coordinators run
  sessions = "claude",           -- the sessions' agent; left out: the coordinator's
})

-- Agents, by a name you choose. kind is the adapter that runs one; leave it
-- out when the name is the kind. The kinds are claude and opencode. Leave
-- effort out for the agent's own. In a workspace, :setlocal coordinator=<name>
-- and sessions=<name> choose others; /model and /effort change one session.
require("neoharness.agents").setup({
  claude = {
    command = "claude",          -- a wrapper works too
    model = "claude-opus-5-5[1m]",
    context_window = 400000,     -- ctx % counts up to this, though the model takes more
  },
  opencode = { command = "opencode", permissions = "allow" },  -- opencode's own default model; "allow" runs shell commands and edits without asking, "ask" asks
  -- oc = { kind = "opencode", model = "openai/gpt-6.2-sol" },  -- any model opencode reaches
})

local bind = neoharness.bind
local hl = neoharness.hl

-- Pickers.
bind("<leader><leader>", ":ls<CR>")                -- buffers
bind("<leader>pb", ":ls<CR>")
bind("<leader>ps", "ui.pick_session")
bind("<leader>pa", ":artifacts<CR>")
bind("<leader>pq", "ui.waits")      -- what waits for you
bind("<leader>pg", "ui.grep")      -- search every transcript

-- Windows that are not pickers.
bind("<leader>s", "ui.sessions")                  -- sessions pane
bind("<leader>c", "ui.coordinator")

-- Permissions: the card of the session in this window.
bind("<leader>a", ":allow<CR>")
bind("<leader>A", ":always<CR>")
bind("<leader>x", ":deny<CR>")

-- Messages.
bind("<leader>nh", ":messages<CR>")

-- The system clipboard (OSC 52): the line, or the selection.
bind("<leader>y", "ui.yank", { mode = { "n", "x" } })
bind("<leader>Y", "ui.yank", { mode = { "n", "x" } })

-- Write to the session; open or close a turn's tool calls.
bind("<leader>r", "i")
bind("<leader>e", "za")
bind("<leader>T", "ui.todo") -- the todo list above the prompt

-- :diff, the work tree, a line per file; = shows its diff inline. The keys are fugitive's,
-- and ft = "diff" keeps them to that buffer. s u - X take a file, a hunk
-- or the lines of a Visual selection.
bind("<leader>g", "ui.diff")
bind("s", "ui.stage", { ft = "diff", mode = { "n", "x" } })
bind("u", "ui.unstage", { ft = "diff", mode = { "n", "x" } })
bind("-", "ui.toggle_stage", { ft = "diff", mode = { "n", "x" } })
bind("X", "ui.discard", { ft = "diff", mode = { "n", "x" } })
bind("=", "ui.toggle_diff", { ft = "diff" })
bind(">", "ui.open_diff", { ft = "diff" })
bind("<", "ui.close_diff", { ft = "diff" })
bind("ga", "ui.note", { ft = "diff", mode = { "n", "x" } }) -- a review note; :send gives them to a session
bind("]p", "ui.stack_next", { ft = "diff" }) -- the next branch or pull request up the stack
bind("[p", "ui.stack_prev", { ft = "diff" })
bind("cc", "ui.commit", { ft = "diff" })
bind("ca", "ui.commit", { ft = "diff", args = { amend = true } })

-- Windows.
bind("<Tab>", "<C-w>w")
bind("<S-Tab>", "<C-w>W")
bind("<C-h>", "<C-w>h")
bind("<C-j>", "<C-w>j")
bind("<C-k>", "<C-w>k")
bind("<C-l>", "<C-w>l")

-- Colors: Rose Pine Moon (https://rosepinetheme.com/palette), by role, with
-- the brighter Text, Subtle, Muted and Pine the app uses, so each reads at its
-- contrast. ctermfg and ctermbg are for 256-color terminals. The background
-- stays the terminal's, except the cursor line, selection and search.
hl("Fg", { fg = "#ebe9f8", ctermfg = 255 })                -- what you read
hl("Fg2", { fg = "#afacc2", ctermfg = 145 })               -- what you scan
hl("Fg3", { fg = "#9491a9", ctermfg = 246 })               -- meta
hl("Accent", { fg = "#c4a7e7", ctermfg = 183 })            -- where you type
hl("Wait", { fg = "#f6c177", ctermfg = 179 })              -- waits for you
hl("Alert", { fg = "#eb6f92", ctermfg = 204 })             -- errors only
hl("Run", { fg = "#9ccfd8", ctermfg = 116 })
hl("Done", { fg = "#559cb9", ctermfg = 74 })
hl("Peer", { fg = "#ea9a97", ctermfg = 181 })              -- another session's words
hl("Code", { fg = "#ea9a97", ctermfg = 181 })
hl("Separator", { fg = "#393552", ctermfg = 237 })
hl("CursorLine", { bg = "#2a283e", ctermbg = 236 })
hl("StatusLine", { bg = "#393552", ctermbg = 237 })       -- the focused pane's status line
hl("StatusLineNC", { bg = "#2a283e", ctermbg = 236 })     -- the other panes'

hl("Selection", { bg = "#44415a", ctermbg = 238 })
hl("DiffAdd", { fg = "#9ccfd8", ctermfg = 116 })           -- added lines
hl("DiffDelete", { fg = "#9491a9", ctermfg = 246 })        -- removed lines
hl("DiffText", { fg = "#9ccfd8", ctermfg = 116, underline = true }) -- the words that changed
hl("Search", { bg = "#4d4143", ctermbg = 94 })             -- matches while you type / or ?
hl("CurSearch", { fg = "#232136", bg = "#f6c177", ctermfg = 235, ctermbg = 179 }) -- the one the cursor goes to
