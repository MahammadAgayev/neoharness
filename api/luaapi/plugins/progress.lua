local nh = require("neoharness")
local opts = ... or {}

local function estimate()
  local answer, err = nh.session.ask{
    prompt = "Estimate progress toward the current task. The turn may still be "
      .. "running. Leave percent out if there is not enough evidence. "
      .. "Otherwise give an integer from 0 to 99, and at most 12 words on what remains.",
    schema = { percent = "integer?", left = "string?" },
  }
  if answer and answer.percent and answer.percent >= 0 and answer.percent <= 99 then
    return answer
  end
  return nil, err or "cannot estimate this task yet"
end

if opts.every ~= false then
  nh.on("turn.start", function()
    nh.every(opts.every or 30, function()
      local answer = estimate()
      if answer then
        nh.state.set{ key = "estimate", value = answer, life = "turn" }
      end
    end, { life = "turn", side = "server" })
  end)
end

nh.action{
  name = "progress", command = "progress", title = "Estimate progress now",
  run = function()
    local answer, err = estimate()
    if not answer then error(err, 0) end
    return ("~%d%% · %s"):format(answer.percent, answer.left or "")
  end,
}

local function row(ctx)
  local p = ctx.state.estimate
  if not p then return nil end
  local filled = math.min(6, math.floor(p.percent * 7 / 100 + 0.5))
  return {
    { text = ("▰"):rep(filled), hl = "Fg2" },
    { text = ("▱"):rep(7 - filled), hl = "Fg3" },
    { text = (" ~%d%% · %s"):format(p.percent, p.left or ""), hl = "Fg2" },
  }
end

if opts.place == "statusline" then
  nh.ui.widget{ place = "statusline", render = function(ctx)
    local progress = row(ctx)
    if progress then
      progress[1].text = " · " .. progress[1].text
      return { right = progress }
    end
  end }
else
  nh.ui.widget{ place = "above_prompt", order = 30, render = function(ctx)
    local progress = row(ctx)
    return progress and { progress }
  end }
  nh.ui.widget{ place = "session_row", render = row }
end
