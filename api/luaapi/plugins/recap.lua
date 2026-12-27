local nh = require("neoharness")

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
    return "Recap kept."
  end,
}

nh.ui.slot{ name = "above_prompt", order = 10, render = function(ctx)
  local recap = ctx.state.text or ctx.view.recap
  if not recap or recap == "" or ctx.view.state == "running" then return nil end
  return { { { text = "※ recap: " .. recap, hl = "Fg3" } } }
end }
