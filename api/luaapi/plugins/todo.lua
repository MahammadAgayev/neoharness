local nh = require("neoharness")
local opened, past = {}, {}

local function key(ctx) return ctx.project .. "/" .. ctx.session end
local function toggle(ctx)
  opened[key(ctx)] = not opened[key(ctx)]
end

nh.prompt{ text = "Before work of three or more steps, write a task list with "
  .. "your task tools. Mark each item as you start it and finish it." }

nh.on("todo.changed", function(ctx, ev)
  local todos = nh.state.get{ key = "list" } or {}
  local changed_this_turn = nh.state.get{ key = "turn" } == ctx.turn
  local at, all_done = nil, #todos > 0
  for i, todo in ipairs(todos) do
    if todo.id == ev.id then at = i end
    if todo.state ~= "done" then all_done = false end
  end
  if all_done and not at and ev.text and ev.text ~= "" and not changed_this_turn then
    todos = {}
  end
  if ev.state == "removed" then
    if at then table.remove(todos, at) end
  elseif at then
    if ev.state == "done" and todos[at].state ~= "done" then
      nh.journal{ text = "done: " .. todos[at].text }
    end
    if ev.text and ev.text ~= "" then todos[at].text = ev.text end
    if ev.state and ev.state ~= "" then todos[at].state = ev.state end
  elseif ev.text and ev.text ~= "" then
    table.insert(todos, { id = ev.id, text = ev.text, state = ev.state ~= "" and ev.state or "pending" })
  end
  nh.state.set{ key = "list", value = todos }
  nh.state.set{ key = "turn", value = ctx.turn }
end)

nh.board(function()
  local list = nh.state.get{ key = "list" }
  if not list or #list == 0 then return nil end
  local done, active = 0, nil
  for _, item in ipairs(list) do
    if item.state == "done" then done = done + 1
    elseif item.state == "active" then active = item.text end
  end
  return ("Tasks: %d/%d done"):format(done, #list) .. (active and ", now: " .. active or "")
end)

local function summary(ctx)
  local todos = ctx.state.list
  if not todos or #todos == 0 then return nil end
  local done, current = 0, nil
  for _, todo in ipairs(todos) do
    if todo.state == "done" then done = done + 1
    elseif not current or todo.state == "active" then current = todo.text end
  end
  return {
    { text = ("%d of %d"):format(done, #todos), hl = "Fg3" },
    { text = current and " · " .. current or "", hl = "Fg" },
  }
end

local function items(ctx)
  local todos = ctx.state.list or {}
  local rows = {}
  for _, item in ipairs(todos) do
    local mark = ({ done = "✓ ", active = "● ", pending = "○ " })[item.state] or "○ "
    local group = ({ done = "TodoDone", active = "Run" })[item.state] or "Fg"
    rows[#rows + 1] = { { text = mark .. item.text, hl = group } }
  end
  if #rows == 0 then return { { "no todo list yet" } } end
  return rows
end

nh.hl("TodoDone", { strike = true })
nh.on("message.sent", function(ctx)
  if not ctx.state then return end
  local todos = ctx.state.list
  if not todos or #todos == 0 then return end
  for _, todo in ipairs(todos) do
    if todo.state ~= "done" then return end
  end
  past[key(ctx)] = nh.json.encode(todos)
end)
nh.ui.widget{ place = "above_prompt", order = 20, on_open = toggle, render = function(ctx)
  local todo = summary(ctx)
  if not todo then return nil end
  local expanded = opened[key(ctx)]
  if not expanded and past[key(ctx)] == nh.json.encode(ctx.state.list) then return nil end
  table.insert(todo, 1, { text = expanded and "▾ " or "▸ ", hl = "Fg3" })
  local rows = expanded and items(ctx) or {}
  table.insert(rows, 1, todo)
  return rows
end }
nh.ui.widget{ place = "session_row", render = summary }
nh.bind("<leader>T", toggle, { ft = "chat" })
nh.action{ name = "todo", command = "todo", title = "The whole todo list", where = "tui",
  run = function(ctx) nh.ui.open{ title = "todo", render = items } end }
