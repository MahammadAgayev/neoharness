# Experimental plugins

`artifact.lua` gives agents a project folder for Markdown documents, adds
`:artifacts` and `<leader>pa`, and sends later file edits to the agent as a
diff. It uses Git for document history.

This plugin is not built into neoharness. To try it, copy `artifact.lua` to
`~/.neoharness/plugins/`, add `neoharness.use("artifact")` to `init.lua`,
and run `:reload`.
