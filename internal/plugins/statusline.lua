local nh = require("neoharness")
local opts = ... or {}

local colors = { running = "Run", waiting = "Wait", failed = "Alert" }

nh.hl("StatuslineTitle", { bold = true })

nh.ui.widget{ place = "statusline", order = 10, render = function(ctx)
  local view = ctx.view
  local ink = colors[view.state] or "Fg3"
  local left = {
    { text = ctx.session, hl = "StatuslineTitle", hl_nc = "Fg2" },
    { text = "  %s ", field = "glyph", hl = ink },
    { field = "state", hl = ink },
  }
  if not opts.full then return { left = left } end

  left[#left + 1] = { text = " %s", field = "elapsed", hl = "Fg3" }
  left[#left + 1] = { text = "  %s", field = "wake", hl = "Fg3" }
  local right = {}
  local function add(text, hl, rank, hl_nc)
    if text ~= "" then right[#right + 1] = { text = " · " .. text, hl = hl, hl_nc = hl_nc or "Fg3", rank = rank } end
  end
  if view.queued > 0 then add(("+%d queued"):format(view.queued), "Fg3") end
  add(view.branch or "", "Run", 1)
  add((view.model or ""):gsub("^claude%-", ""):gsub("%[", " "):gsub("%]$", "") .. "", "Peer", 2)
  local window = view.context_window or 0
  if window > 0 then
    local pct = math.floor(100 * (view.context or 0) / window)
    local limit = nh.o.compactwarn or 0
    local budget = view.context_budget or 0
    local model_window = view.model_context_window or 0
    local model_limit = model_window > 0 and model_window < budget
    if limit > 0 and pct >= limit then add(("ctx %d%% · /compact"):format(pct), "Alert", 4, "Alert")
    elseif model_limit then add(("ctx %d%%"):format(pct), "Wait", 4, "Wait")
    else add(("ctx %d%%"):format(pct), "Done", 4) end
    if model_limit then add(("model limit %d < %d"):format(model_window, budget), "Wait", 3, "Wait") end
  end
  return { left = left, right = right }
end }
