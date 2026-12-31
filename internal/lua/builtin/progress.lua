local nh = require("neoharness")
local opts = ... or {}
local done_seconds = 10

local function label(answer)
  if answer.percent == 100 then return "100%" end
  local percent = ("~%d%%"):format(answer.percent)
  return answer.left and answer.left ~= "" and percent .. " · " .. answer.left or percent
end

local function report_for(ctx)
  local report = nh.state.get{ key = "report" }
  if report and (not ctx.turn or ctx.turn == report.turn) then return report end
  return { turn = ctx.turn, results = {} }
end

local function estimate(ctx, automatic)
  local report = report_for(ctx)
  local history = {}
  for i, result in ipairs(report.results) do
    local percent = ("%d%%"):format(result.percent)
    history[i] = result.left and percent .. ": " .. result.left or percent
  end
  local previous = table.concat(history, "\n")
  if #previous > 30000 then
    for i, result in ipairs(report.results) do history[i] = ("%d%%"):format(result.percent) end
    previous = table.concat(history, ", ")
  end
  local prompt = "Estimate progress toward the current task. Use the same task scope and "
    .. "scale as the earlier estimates unless the scope has changed. Revise the estimate "
    .. "only when the conversation shows new evidence. Leave percent out if there is not "
    .. "enough evidence. Give an integer from 0 to 100 and at most 12 words on what remains. "
    .. "Use 100 only when no work remains; leave left out in that case."
  if #history > 0 then
    prompt = prompt .. "\n\nEarlier estimates, oldest first:\n" .. previous
  end
  if automatic then
    report.live, report.checking = true, true
    local ok, err = nh.state.set{ key = "report", value = report }
    if not ok then return nil, err end
  end
  local answer, err = nh.session.ask{
    prompt = prompt,
    schema = { percent = "integer?", left = "string?" },
  }
  if not answer or not answer.percent or answer.percent < 0 or answer.percent > 100 then
    answer, err = nil, err or "cannot estimate this task yet"
  end
  if not answer and not automatic then return nil, err end

  local view = nh.session.view{}
  if not view or view.turn ~= ctx.turn then return nil, "ended" end
  report = report_for(ctx)
  if automatic then report.checking = nil end
  if answer then
    if answer.percent == 100 then answer.left = nil end
    if answer.left then answer.left = answer.left:gsub("%c", " "):sub(1, 120) end
    report.results[#report.results + 1] = answer
  end
  local ok, state_err = nh.state.set{ key = "report", value = report }
  if not ok then return nil, state_err end
  return answer, err
end

nh.on("turn.start", function(ctx)
  local report = nh.state.get{ key = "report" }
  if report and report.turn ~= ctx.turn then nh.state.set{ key = "report" } end
  if opts.every ~= false then
    nh.every(opts.every or 30, function(timer)
      estimate(timer, true)
    end, { life = "turn" })
  end
end)

nh.on("turn.done", function(ctx, ev)
  local report = nh.state.get{ key = "report" }
  if report and report.turn == ctx.turn and report.live and ev.why == "done" and ev.background == 0 then
    report.done_at = os.time()
    nh.state.set{ key = "report", value = report }
    nh.after(done_seconds, function()
      local last = nh.state.get{ key = "report" }
      if last and last.turn == report.turn then
        last.done_at = nil
        nh.state.set{ key = "report", value = last }
      end
    end)
  end
end)

nh.action{
  name = "progress", command = "progress", title = "Estimate progress now",
  run = function(ctx)
    local answer, err = estimate(ctx, false)
    if not answer then error(err, 0) end
    return label(answer)
  end,
}

local function row(ctx)
  local report = ctx.state.report
  if not report or not report.live then return nil end
  local p
  if ctx.turn and ctx.turn == report.turn then
    p = report.results[#report.results]
  elseif not ctx.turn and ctx.view.state == "idle" and report.done_at
    and os.time() - report.done_at < done_seconds then
    p = { percent = 100 }
  else
    return nil
  end
  local filled, text = 0, report.checking and "estimating…" or "no estimate yet"
  if p then
    filled = p.percent == 100 and 7 or math.min(6, math.floor(p.percent * 7 / 100 + 0.5))
    text = label(p)
  end
  return {
    { text = ("▰"):rep(filled), hl = "Fg2" },
    { text = ("▱"):rep(7 - filled), hl = "Fg3" },
    { text = " " .. text, hl = "Fg2" },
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
