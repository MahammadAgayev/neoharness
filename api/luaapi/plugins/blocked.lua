local nh = require("neoharness")
local opts = ... or {}

nh.on("turn.start", function()
  nh.every(opts.every or 120, function()
    local result = nh.session.ask{
      prompt = "Is the running turn blocked, for example by repeating the same failure? Briefly say why.",
      schema = { blocked = "boolean", reason = "string?" },
    }
    if result then
      nh.state.set{ key = "reason", life = "turn",
        value = result.blocked and (result.reason or "blocked") or nil }
    end
  end, { life = "turn", side = "server" })
end)

nh.ui.widget{ place = "above_prompt", order = 40, render = function(ctx)
  local reason = ctx.state.reason
  return reason and { { { text = "blocked: " .. reason, hl = "Wait" } } }
end }
