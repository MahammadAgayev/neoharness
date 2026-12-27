-- Draws Markdown in Neovim as neoharness does. The view is the same file,
-- plugins/markdown.lua; this file turns its marks into extmarks.
local root = debug.getinfo(1, "S").source:sub(2):match("^(.*)/neovim%-plugins/lua/") or "."
local view = dofile(root .. "/plugins/markdown.lua")
view.width = vim.fn.strdisplaywidth

local M = {}
local ns = vim.api.nvim_create_namespace("neoharness-markdown")
local group = "NeoharnessMd"
local links = {
  Accent = "Special", Alert = "DiagnosticError", Checked = "Comment", Code = "String", Done = "DiagnosticOk",
  Fg = "Normal", Fg2 = "Normal", Fg3 = "Comment", Heading = "Title", Label = "Comment", Link = "Underlined",
  Run = "DiagnosticInfo", Wait = "DiagnosticWarn",
}
local styles = { Bold = { bold = true }, Italic = { italic = true }, Strike = { strikethrough = true } }

local function spans(from)
  local out = {}
  for k, s in ipairs(from) do out[k] = { (s[1]:gsub("\n", " ")), group .. (s[2] or "Fg") } end
  return out
end

-- draw puts the marks of buf on win. The cursor's line shows its source.
function M.draw(buf, win)
  local info = vim.fn.getwininfo(win)[1]
  local width = math.min(info.width - info.textoff, vim.b[buf].markdown_width or 100)
  local lines = vim.api.nvim_buf_get_lines(buf, 0, -1, false)
  local here = vim.api.nvim_win_get_cursor(win)[1]
  vim.api.nvim_buf_clear_namespace(buf, ns, 0, -1)
  local function mark(row, col, o) vim.api.nvim_buf_set_extmark(buf, ns, row - 1, col, o) end
  local at, hung = 0, {}
  -- hang draws the rows collected since line at, the last that shows.
  local function hang()
    if #hung > 0 then mark(math.max(at, 1), 0, { virt_lines = hung, virt_lines_above = at == 0 }) end
    hung = {}
  end
  for row, marks in ipairs(view.marks(lines, width)) do
    if row == here or not (marks[1] and marks[1].rows) then
      hang()
      at = row
    end
    for _, m in ipairs(marks) do
      if m.below then
        hung[#hung + 1] = spans(m.below)
      elseif row ~= here then
        if m.rows then
          -- Neovim wraps a line by its source, also where that is hidden. So
          -- the whole line goes, and its rows hang on the line above.
          for _, r in ipairs(m.rows) do hung[#hung + 1] = spans(r) end
          mark(row, 0, { conceal_lines = "" })
        else
          local text = m.lead or m.text
          if text and #text > 0 then mark(row, m.col, { virt_text = spans(text), virt_text_pos = "inline" }) end
          if m.hide or m.lead then
            mark(row, m.col, { end_col = m.stop, conceal = "" })
          elseif m.hl then
            mark(row, m.col, { end_col = m.stop, hl_group = group .. m.hl, hl_mode = "combine", url = m.url })
          end
        end
      end
    end
  end
  hang()
end

function M.setup()
  for name, link in pairs(links) do vim.api.nvim_set_hl(0, group .. name, { link = link, default = true }) end
  for name, style in pairs(styles) do
    style.default = true
    vim.api.nvim_set_hl(0, group .. name, style)
  end
  local on = vim.api.nvim_create_augroup("neoharness-markdown", {})
  vim.api.nvim_create_autocmd({ "FileType" }, { group = on, pattern = "markdown", callback = function(a)
    local buf = a.buf
    local function draw()
      local win = vim.fn.bufwinid(buf)
      if win ~= -1 then M.draw(buf, win) end
    end
    vim.api.nvim_create_autocmd({ "BufWinEnter", "TextChanged", "TextChangedI", "CursorMoved", "CursorMovedI", "WinResized" },
      { group = on, buffer = buf, callback = draw })
    vim.wo[0][0].conceallevel, vim.wo[0][0].concealcursor = 2, "nvic"
    vim.wo[0][0].linebreak, vim.wo[0][0].breakindent = true, true
    draw()
  end })
end

return M
