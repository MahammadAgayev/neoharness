local nh = require("neoharness")
local opts = ... or {}

local colors = { running = "Run", waiting = "Wait", failed = "Alert" }

nh.hl("StatuslineTitle", { bold = true })

nh.ui.widget{ place = "statusline", order = 10, render = function(ctx)
  local state = ctx.view.state or "idle"
  local function ink(group) return ctx.focused and group or "Fg3" end
  local left = {
    { text = ctx.session, hl = ctx.focused and "StatuslineTitle" or "Fg2" },
    { text = "  " .. ctx.glyph .. " " .. ctx.state_label, hl = colors[state] or "Fg3" },
  }
  local right = {}
  if opts.full then
    if ctx.elapsed ~= "" then left[#left + 1] = { text = " " .. ctx.elapsed, hl = "Fg3" } end
    if ctx.wake ~= "" then left[#left + 1] = { text = "  " .. ctx.wake, hl = "Fg3" } end
    local function add(text, hl, rank)
      if text ~= "" then right[#right + 1] = { text = " · " .. text, hl = hl, rank = rank } end
    end
    if ctx.view.queued > 0 then add(("+%d queued"):format(ctx.view.queued), "Fg3") end
    add(ctx.view.branch or "", ink("Run"), 1)
    local model = (ctx.view.model or ""):gsub("^claude%-", ""):gsub("%[", " "):gsub("%]$", "")
    add(model, ink("Peer"), 2)
    local window = ctx.view.context_window or 0
    if window > 0 then
      local pct = math.floor(100 * (ctx.view.context or 0) / window)
      local warn = ctx.context_warn > 0 and pct >= ctx.context_warn
      add(("ctx %d%%"):format(pct) .. (warn and " · /compact" or ""), warn and "Alert" or ink("Done"), 4)
    end
  end
  return { left = left, right = right }
end }
