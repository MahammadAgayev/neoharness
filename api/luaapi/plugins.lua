-- Built-in plugins and whether they load by default.
-- Enable a plugin in init.lua with neoharness.use("name").
return {
  { name = "statusline", enabled = true },
  { name = "progress" },
  { name = "todo" },
  { name = "recap" },
  { name = "blocked" },
}
