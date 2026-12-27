local nh = require("neoharness")
local opened, dismissed = {}, {}

local function key(ctx) return ctx.project .. "/" .. ctx.session end
local function revision() return nh.state.get{ key = "version" } or nh.state.get{ key = "text" } end

nh.prompt{
  roles = { "session", "coordinator" },
  text = "Call recap(text) last in a turn where work moved. Give one or two sentences on the result and what is next.",
}

nh.tool{
  name = "recap",
  description = "Keep a short recap of the result and what is next.",
  args = { text = "string" },
  roles = { "session", "coordinator" },
  run = function(_, args)
    local text = args.text:gsub("%s+", " "):match("^%s*(.-)%s*$")
    assert(text ~= "", "recap is empty")
    assert(nh.state.set{ key = "text", value = text, life = "session" })
    local version = (tonumber(nh.state.get{ key = "version" }) or 0) + 1
    assert(nh.state.set{ key = "version", value = version, life = "session" })
    assert(nh.journal{ text = "recap", summary = true })
    return "Recap kept."
  end,
}
nh.board(function()
  local text = nh.state.get{ key = "text" }
  return text and "Recap: " .. text
end)

nh.on("ui.back", function(ctx, ev)
  if ev.away < 120 then return end
  if revision() ~= dismissed[key(ctx)] then opened[key(ctx)] = true end
end)
nh.on("session.state", function(ctx, ev)
  if ev.new == "running" then opened[key(ctx)] = nil end
end)
nh.action{ name = "recap", command = "recap", run = function(ctx)
  if nh.state.get{ key = "text" } then opened[key(ctx)] = true
  else nh.ui.notify("no recap yet") end
end }

nh.ui.widget{ place = "above_prompt", order = 10, on_close = function(ctx)
  local id = key(ctx)
  opened[id], dismissed[id] = nil, revision()
end, render = function(ctx)
  local recap = ctx.state.text
  if not opened[key(ctx)] or not recap or recap == "" or ctx.view.state == "running" then return nil end
  return { { { text = "※ recap: " .. recap, hl = "Fg3" } } }
end }
