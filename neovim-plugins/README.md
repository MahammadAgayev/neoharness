# neoharness documents in Neovim

Draws Markdown in Neovim, including headings, tables and checkboxes.
It needs Neovim 0.11. The renderer is not loaded by neoharness.

With lazy.nvim:

```lua
{ "MahammadAgayev/neoharness", ft = "markdown",
  config = function(plugin)
    vim.opt.rtp:append(plugin.dir .. "/neovim-plugins")
    require("neoharness-markdown").setup()
  end }
```

Or, from a checkout:

```lua
vim.opt.rtp:append("~/src/neoharness/neovim-plugins")
require("neoharness-markdown").setup()
```

The line with the cursor shows its source. Text is at most 100 columns wide;
`vim.b.markdown_width = 80` changes that for a buffer. The colors are the groups
`NeoharnessMdLink`, `NeoharnessMdCode` and so on, linked to your theme's.

Turn off other plugins that draw Markdown, such as `render-markdown.nvim`: both
would draw the same lines. That plugin does not run in neoharness itself,
since it needs Neovim's own API.
