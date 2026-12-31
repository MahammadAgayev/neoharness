-- Experimental: this plugin is not built into neoharness.
local nh = require("neoharness")

nh.prompt{ text = [[
Documents for the person are plain Markdown files in {{data_dir}}/artifacts/,
which the person reads beside your chat. Write one only when the person asks
for a document, or when your task is to make one (a plan, a design, a
report). Otherwise answer in the chat, even when the answer is long. Give it
a short name in lower case, as retry-plan.md, and start it with a # title.
To change one, edit only the lines that change with your file tools; do not
write the whole file again. Then say in one line what you changed; do not
repeat it in the chat. The person and other sessions edit these files too:
their changes come as a diff in front of your next message. Keep them.]] }

local limit = 32 * 1024
local ready = {} -- the folders that are a git repository
local open = {}  -- the documents of a tool call that still runs, by its id

-- folder makes the project's folder of documents, once.
local function folder(ctx)
  local dir = ctx.data_dir .. "/artifacts"
  if not ready[dir] then ready[dir] = nh.exec({ "git", "init", "-q", dir }).ok end
  return dir
end

local function git(ctx, ...)
  local dir = folder(ctx)
  return nh.exec({ "git", "-C", dir, "-c", "user.name=neoharness", "-c", "user.email=neoharness@localhost",
    "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", ... }, { timeout = 5 })
end

-- keep stores name as it is now in the repository and returns its id, nil
-- when the file is gone.
local function keep(ctx, name)
  local r = git(ctx, "hash-object", "-w", "--no-filters", "--", name)
  return r.ok and r.stdout:gsub("%s+$", "") or nil
end

nh.on("tool.start", function(ctx, ev)
  local names = {}
  for name in (ev.detail or ""):gmatch("artifacts/([%w._-]+%.md)") do names[#names + 1] = name end
  if #names > 0 then open[ev.id] = names end
end)

-- After a tool read or wrote a document, the session knows this text of it.
nh.on("tool.done", function(ctx, ev)
  local names = open[ev.id]
  if not names then return end
  open[ev.id] = nil
  local ids = {}
  for _, name in ipairs(names) do ids[name] = keep(ctx, name) end
  local seen = nh.state.get{ key = "seen" } or {}
  for name, id in pairs(ids) do seen[name] = id end
  nh.state.set{ key = "seen", value = seen, life = "session" }
end)

nh.turn.context(function(ctx)
  folder(ctx)
  local seen, notes, changed = nh.state.get{ key = "seen" } or {}, {}, false
  local names = {}
  for name in pairs(seen) do names[#names + 1] = name end
  table.sort(names)
  for _, name in ipairs(names) do
    local now = keep(ctx, name)
    if now ~= seen[name] then
      changed = true
      if not now then
        notes[#notes + 1] = name .. " is gone since you last saw it."
      else
        local diff = git(ctx, "diff", "--no-color", "--no-ext-diff", seen[name], now)
        local text = diff.stdout:match("\n(@@.*)$")
        if text and #text < limit then
          notes[#notes + 1] = name .. " changed since you last saw it:\n```diff\n" .. text:gsub("%s+$", "") .. "\n```"
        else
          notes[#notes + 1] = name .. " changed a lot since you last saw it. Read it again before you edit it."
        end
      end
      seen[name] = now
    end
  end
  if changed then nh.state.set{ key = "seen", value = seen, life = "session" } end
  if #notes > 0 then return table.concat(notes, "\n\n") end
end)

nh.action{ name = "artifacts", command = "artifacts", title = "Open a document", run = function(ctx)
  local dir = folder(ctx)
  local list = nh.exec({ "sh", "-c", "ls -t -- *.md && grep -m1 '^# ' /dev/null *.md" }, { cwd = dir })
  local items, at = {}, {}
  for line in list.stdout:gmatch("[^\n]+") do
    local name, title = line:match("^([^:]+%.md):# (.*)$")
    if name and at[name] then at[name].detail = title
    elseif not name then
      items[#items + 1] = { id = line, title = line }
      at[line] = items[#items]
    end
  end
  if #items == 0 then return nh.ui.notify("no documents yet") end
  local name = nh.ui.pick{ title = "artifacts", items = items }
  if name then nh.ui.open{ path = dir .. "/" .. name } end
end }

nh.bind("<leader>pa", ":artifacts<CR>")

-- Turns can end together, and git lets only one process write. So one handler
-- saves a folder, and once more for a turn that ended meanwhile.
local saving = {}
nh.on("turn.done", function(ctx)
  local dir = ctx.data_dir
  if saving[dir] then saving[dir] = "again" return end
  repeat
    saving[dir] = "now"
    local added = git(ctx, "add", "-A", "--", "*.md")
    if added and added.ok then git(ctx, "commit", "-qm", ctx.session) end
  until saving[dir] == "now"
  saving[dir] = nil
end)
