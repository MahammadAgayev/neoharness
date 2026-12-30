-- :cost is what this project cost, and :cost all what every project did.
local nh = require("neoharness")

-- This Lua writes "mon" for %a, whatever the day.
local weekdays = { "Su", "Mo", "Tu", "We", "Th", "Fr", "Sa" }

local function money(n)
  if n > 0 and n < 0.01 then return "<$0.01" end
  return ("$%.2f"):format(n)
end

local function model(name) return (name:gsub("^claude%-", ""):gsub("%[", " "):gsub("%]$", "")) end

local function pad(text, cells) return text .. (" "):rep(cells - nh.ui.width(text)) end

-- date is "Jan 2", as %d would write "Jan 02".
local function date(at) return os.date("%b ", at) .. tonumber(os.date("%d", at)) end

local function noon(day)
  local y, m, d = day:match("(%d+)-(%d+)-(%d+)")
  return os.time{ year = tonumber(y), month = tonumber(m), day = tonumber(d), hour = 12 }
end

local function open(session, all)
  if all then return nil end
  return { cmd = "b " .. session }
end

local function lines(all)
  local cost = assert(nh.call("project.cost", { all = all }))
  local names = {}
  for _, p in ipairs(nh.call("project.list")) do names[p.name] = p.label end

  local rows = {}
  local function add(row) rows[#rows + 1] = row end
  local function head(text) add{}; add{ { text = text, hl = "Fg3" } } end
  local function who(project, session)
    return all and names[project] .. " · " .. session or session
  end
  if cost.total == 0 then return { { { text = "nothing spent yet", hl = "Fg3" } } } end

  local fortnight, top = 0, 0
  for _, d in ipairs(cost.days) do fortnight, top = fortnight + d.cost, math.max(top, d.cost) end
  local function sum(n) return { text = money(n), hl = "Fg", bold = true } end
  add{ sum(cost.total), " in all    ", sum(cost.today), " today    ", sum(fortnight), " last 14 days" }
  local plugins = {}
  for name in pairs(cost.pluginCosts or {}) do plugins[#plugins + 1] = name end
  table.sort(plugins)
  for _, name in ipairs(plugins) do add{ { text = money(cost.pluginCosts[name]) .. " for " .. name, hl = "Fg3" } } end

  -- The days as one row of bars, eighths of a cell high, today last.
  head("last 14 days")
  local levels = { "▁", "▂", "▃", "▄", "▅", "▆", "▇", "█" }
  local bars, days = {}, {}
  for i, d in ipairs(cost.days) do
    local level = d.cost > 0 and levels[math.max(1, math.floor(d.cost / top * 8 + 0.5))] or " "
    bars[i] = { text = level:rep(2) .. " ", hl = i == #cost.days and "Accent" or "Fg2" }
    days[i] = { text = weekdays[os.date("*t", noon(d.name)).wday] .. " ", hl = "Fg3" }
  end
  add(bars)
  add(days)

  -- chart is a bar for each part; enter gives what <CR> on it does.
  local function chart(parts, label, enter)
    local wide, most = 0, 0
    for _, p in ipairs(parts) do wide, most = math.max(wide, nh.ui.width(label(p))), math.max(most, p.cost) end
    for _, p in ipairs(parts) do
      local cells = most > 0 and math.max(1, math.floor(p.cost / most * 24 + 0.5)) or 1
      add{
        { text = pad(label(p), wide + 2), hl = "Fg" },
        { text = pad(("━"):rep(cells), 26), hl = "Accent" },
        { text = money(p.cost), hl = "Fg2" },
        enter = enter and enter(p),
      }
    end
  end
  local function session(p) return who(p.workspace, p.name) end
  local function open_part(p) return open(p.name, all) end
  if all then
    head("by project")
    chart(cost.workspaces, function(p) return names[p.name] end)
    head("sessions that cost the most")
    chart({ unpack(cost.sessions, 1, 10) }, session)
  else
    head("by session")
    chart(cost.sessions, session, open_part)
  end
  if #cost.models > 0 then
    head("by model")
    chart(cost.models, function(p) return model(p.name) end)
  end
  if #cost.top > 0 then
    head("turns that cost the most")
    local wide = 0
    for _, t in ipairs(cost.top) do wide = math.max(wide, nh.ui.width(who(t.workspace, t.session))) end
    for _, t in ipairs(cost.top) do
      local at = nh.time(t.at)
      add{
        { text = pad(who(t.workspace, t.session), wide + 2), hl = "Fg" },
        { text = pad(date(at) .. os.date(" %H:%M", at), 14), hl = "Fg3" },
        { text = pad(model(t.model or ""), 12), hl = "Fg3" },
        { text = money(t.cost), hl = "Fg2" },
        enter = open(t.session, all),
      }
    end
    add{}
    add{ { text = "days, models and turns since " .. date(nh.time(cost.since)) .. ", when the log began", hl = "Fg3" } }
  end
  return rows
end

nh.action{ name = "cost", command = "cost", title = "what this project cost", run = function()
  nh.ui.buffer{ name = "cost", title = "cost", lines = lines(false) }
end }
nh.action{ name = "cost.all", command = "cost all", title = "what every project cost", run = function()
  nh.ui.buffer{ name = "cost", title = "cost of every project", lines = lines(true) }
end }
