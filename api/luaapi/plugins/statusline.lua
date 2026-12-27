local nh = require("neoharness")
local opts = ... or {}

local colors = { running = "Run", waiting = "Wait", failed = "Alert" }
local glyphs = { idle = "○", running = "●", waiting = "◆", failed = "×" }

nh.ui.slot{ name = "statusline", order = 10, render = function(ctx)
  local state = ctx.view.state or "idle"
  local left = {
    { text = ctx.session, hl = ctx.focused and "Title" or "Fg2" },
    { text = "  " .. (glyphs[state] or "○") .. " " .. state, hl = colors[state] or "Fg3" },
  }
  local right = {}
  if opts.full then
    for _, text in ipairs({ ctx.view.branch or "", ctx.view.model or "" }) do
      if text ~= "" then
        if #right > 0 then right[#right + 1] = " · " end
        right[#right + 1] = text
      end
    end
    local window = ctx.view.contextWindow or 0
    if window > 0 then
      if #right > 0 then right[#right + 1] = " · " end
      right[#right + 1] = ("ctx %d%%"):format(math.floor(100 * (ctx.view.context or 0) / window))
    end
  end
  return { left = left, right = right }
end }
