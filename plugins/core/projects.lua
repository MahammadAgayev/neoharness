-- :sessions all is every project and its sessions, as `neoharness ls`.
local nh = require("neoharness")

local states = { running = "Run", background = "Run", waiting = "Wait", failed = "Alert" }

local function ago(at)
  local s = os.time() - at
  if s < 60 then return "now" end
  if s < 3600 then return math.floor(s / 60) .. "m" end
  if s < 86400 then return math.floor(s / 3600) .. "h" end
  return math.floor(s / 86400) .. "d"
end

local function short(dir)
  local home = os.getenv("HOME") or os.getenv("USERPROFILE") or ""
  if home ~= "" and dir:sub(1, #home) == home and dir:sub(#home + 1):match("^[/\\]?") == dir:sub(#home + 1, #home + 1) then
    return "~" .. dir:sub(#home + 1)
  end
  return dir
end

local function used(p) return p.lastUsed and nh.time(p.lastUsed) or 0 end

local function page(here)
  local rows = {}
  local function add(row) rows[#rows + 1] = row end
  local projects = nh.call("project.list")
  local at = {}
  for i, p in ipairs(projects) do at[p.name] = i end
  table.sort(projects, function(a, b)
    if used(a) ~= used(b) then return used(a) > used(b) end
    return at[a.name] < at[b.name]
  end)
  for i, p in ipairs(projects) do
    if i > 1 then add{} end
    local open = p.name == here
    add{ { text = p.label .. "  ", hl = open and "Fg" or "Fg2", bold = open }, { text = short(p.pin or ""), hl = "Fg3" } }
    local sessions, wide, resolved = nh.session.list{ project = p.name }, 0, 0
    for _, s in ipairs(sessions) do wide = math.max(wide, #s.name) end
    for _, s in ipairs(sessions) do
      if s.state == "resolved" then
        resolved = resolved + 1
      else
        add{
          state = s.state,
          { text = "  %s ", field = "glyph", hl = states[s.state] or "Fg3" },
          { text = s.name .. (" "):rep(wide + 2 - #s.name), hl = "Fg" },
          { text = ago(nh.time(s.updated_at)), hl = "Fg3" },
        }
      end
    end
    if resolved > 0 then add{ { text = ("  %d resolved"):format(resolved), hl = "Fg3" } } end
  end
  return rows
end

nh.action{ name = "sessions.all", command = "sessions all", title = "every project and its sessions", run = function(ctx)
  nh.ui.page{ name = "sessions-all", title = "every session", rows = page(ctx.project) }
end }
