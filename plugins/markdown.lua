-- The Markdown view: lines in, marks out. It calls no editor, so neoharness
-- and Neovim (neovim/) run this same file. Plain Lua 5.1.
--
-- marks(lines, width) returns a list of marks for each line. A line that did
-- not change gets the same list as the call before, so a host can keep what
-- it made of it. col and stop are 0-based bytes, stop is not included. A mark
-- has some of:
--   hide = true          col..stop is not shown
--   text = spans         shown at col
--   hl = group           colors col..stop; url makes it a link too
--   lead, rest = spans   lead takes the place of col..stop at the row's start;
--                        rest starts the rows it wraps to
--   rows = rows          shown in place of the line, each a list of spans
--   below = spans        a row under the line
--   code = lang          the line is code; the host colors it
--   head = level         the line is a heading, for the outline
-- A span is { text, group }. A "\n" in it starts a new row.
local M = { ft = "markdown" }
local unpack = unpack or table.unpack

-- width is the number of cells of s. A host may set a better one.
function M.width(s)
  local _, more = s:gsub("[\128-\191]", "")
  return #s - more
end

local alerts = {
  NOTE = { "note", "Run" }, TIP = { "tip", "Done" }, IMPORTANT = { "important", "Accent" },
  WARNING = { "warning", "Wait" }, CAUTION = { "caution", "Alert" },
}
local bullets = { "• ", "◦ ", "▪ " }

-- emphasis pairs the runs of * _ and ~ as CommonMark does.
local function emphasis(runs, hide, style)
  for c, close in ipairs(runs) do
    local o = c - 1
    while close.close and close.n > 0 and o > 0 do
      local open = runs[o]
      local fits = open.open and open.n > 0 and open.ch == close.ch
      if fits and close.ch == "~" then
        fits = open.n == close.n and open.n < 3
      elseif fits and (open.close or close.open) then
        fits = (open.all + close.all) % 3 ~= 0 or open.all % 3 == 0 and close.all % 3 == 0
      end
      if fits then
        local n = close.ch == "~" and close.n or open.n > 1 and close.n > 1 and 2 or 1
        local from, to = open.at + open.n - n, close.at
        hide(from, from + n)
        hide(to, to + n)
        style(from + n, to, close.ch == "~" and "Strike" or n == 2 and "Bold" or "Italic")
        open.n, close.n, close.at = open.n - n, close.n - n, close.at + n
        for between = o + 1, c - 1 do runs[between].n = 0 end
      else
        o = o - 1
      end
    end
  end
end

-- link reads [text](url), [text][name] or [name] at i. It returns where the
-- text ends, where the link ends, and its url.
local function link(s, i, stop, refs)
  local depth, j = 0, i
  while j <= stop do
    local c = s:sub(j, j)
    if c == "\\" then j = j + 1
    elseif c == "`" then
      local tick = s:match("^`+", j)
      local _, b = s:find(tick, j + #tick, true)
      j = b or j + #tick - 1
    elseif c == "[" then depth = depth + 1
    elseif c == "]" then
      depth = depth - 1
      if depth == 0 then break end
    end
    j = j + 1
  end
  if j > stop then return end
  local url, last = s:match("^%(%s*<([^>]*)>[^%)]*%)()", j + 1)
  if not url then
    local a, b = s:find("^%b()", j + 1)
    if a then url, last = s:sub(a + 1, b - 1):match("^%s*(%S*)"), b + 1 end
  end
  if not url then
    local name, after = s:match("^%[([^%]]*)%]()", j + 1)
    if name == "" then name = s:sub(i + 1, j - 1) end
    last = after or j + 1
    url = refs[(name or s:sub(i + 1, j - 1)):lower()]
  end
  if url and last - 1 <= stop then return j, last, url end
end

-- inline adds the marks of s from byte from to stop, and returns how many
-- cells they take away.
local function inline(add, s, from, stop, refs)
  local runs, late, less, i = {}, {}, 0, from
  local function hide(a, b)
    add{ col = a - 1, stop = b - 1, hide = true }
    less = less + M.width(s:sub(a, b - 1))
  end
  local function style(a, b, hl, url) late[#late + 1] = { col = a - 1, stop = b - 1, hl = hl, url = url } end
  while true do
    i = s:find("[\\`%[!*_~<hw]", i)
    if not i or i > stop then break end
    local c, nxt = s:sub(i, i), i + 1
    if c == "\\" then
      if s:match("^%p", i + 1) and i < stop then
        hide(i, nxt)
        nxt = i + 2
      end
    elseif c == "`" then
      local tick = s:match("^`+", i)
      local a, b = i + #tick, nil
      repeat
        a, b = s:find("`+", a)
        local same = a and b - a + 1 == #tick
        if a and not same then a = b + 1 end
      until not a or same
      nxt = i + #tick
      if a and b <= stop then
        local x, y = i + #tick, a
        if y - x > 2 and s:sub(x, x) == " " and s:sub(y - 1, y - 1) == " " and s:sub(x, y - 1):find("%S") then x, y = x + 1, y - 1 end
        hide(i, x)
        style(x, y, "Code")
        hide(y, b + 1)
        nxt = b + 1
      end
    elseif c == "[" or c == "!" and s:sub(i + 1, i + 1) == "[" then
      local at = c == "!" and i + 1 or i
      local close, last, url = link(s, at, stop, refs)
      if close then
        hide(i, at + 1)
        if c == "!" then add{ col = i - 1, text = { { "image ", "Fg3" } } }; less = less - 6 end
        style(at + 1, close, "Link", url)
        less = less + inline(add, s, at + 1, close - 1, refs)
        hide(close, last)
        nxt = last
      end
    elseif c == "<" then
      local url, last = s:match("^<(%a[%w+.-]*:[^%s<>]*)>()", i)
      if not url then url, last = s:match("^<([%w.+-]+@[%w.-]+)>()", i) end
      if url and last - 1 <= stop then
        hide(i, i + 1)
        style(i + 1, last - 1, "Link", url)
        hide(last - 1, last)
        nxt = last
      else
        last = s:match("^</?%a[^<>]*>()", i) or s:match("^<!%-%-.-%-%->()", i)
        if last and last - 1 <= stop then
          if s:find("^<[bB][rR]%s*/?>", i) then
            hide(i, last)
            add{ col = i - 1, text = { { "\n", "Fg" } } }
          else
            style(i, last, "Fg2")
          end
          nxt = last
        end
      end
    elseif c == "h" or c == "w" then
      local url = s:match("^https?://[%w][^%s<]*", i) or s:match("^www%.[%w][^%s<]*", i)
      if url and not s:sub(i - 1, i - 1):match("[%w/]") then
        url = url:sub(1, stop - i + 1):gsub("[?!.,:*_~'\"`]+$", "")
        while url:sub(-1) == ")" do
          local _, opened = url:gsub("%(", "")
          local _, closed = url:gsub("%)", "")
          if closed <= opened then break end
          url = url:sub(1, -2)
        end
        style(i, i + #url, "Link", url)
        nxt = i + #url
      end
    elseif c ~= "!" then
      local run = s:match("^%" .. c .. "+", i)
      nxt = i + #run
      local before, after = i > from and s:sub(i - 1, i - 1) or " ", nxt <= stop and s:sub(nxt, nxt) or " "
      local bs, as, bp, ap = before:match("%s"), after:match("%s"), before:match("%p"), after:match("%p")
      local left, right = not as and (not ap or bs or bp), not bs and (not bp or as or ap)
      local r = { ch = c, at = i, n = #run, all = #run, open = left, close = right }
      if c == "_" then r.open, r.close = left and (not right or bp), right and (not left or ap) end
      runs[#runs + 1] = r
    end
    i = nxt
  end
  emphasis(runs, hide, function(a, b, hl) add{ col = a - 1, stop = b - 1, hl = hl } end)
  for _, m in ipairs(late) do add(m) end
  return less
end

-- rule tells whether s is a horizontal rule.
local function rule(s)
  local c = s:match("^ ? ? ?([-*_])")
  if not c or s:find("[^%s%" .. c .. "]") then return false end
  local _, n = s:gsub("%" .. c, "")
  return n > 2
end

-- number is the number of a numbered item, and the space before it.
local function number(s)
  if not s:find("^%s*%d") then return end
  local space, n = s:match("^(%s*)(%d+[.)])%s")
  if not n then space, n = s:match("^(%s*)(%d+[.)])$") end
  if n and #n < 11 then return n, space end
end

-- drawn is the marks of a line outside code and tables, in an alert or not.
-- digits is the widest number of its list.
local function drawn(s, width, refs, alert, digits)
  local out = {}
  local function add(m) out[#out + 1] = m end
  local from, lead, rest = 1, {}, {}
  local quote = s:match("^ ? ? ?>[%s>]*")
  if quote then
    local _, bars = quote:gsub(">", "")
    local spaces = quote:match(">(%s+)$")
    if spaces and #spaces > 1 then quote = quote:sub(1, #quote - #spaces + 1) end
    from = #quote + 1
    for k = 1, bars do lead[k] = { "▎ ", alert and alert[2] or "Fg3" }; rest[k] = lead[k] end
    if alert and alerts[s:match("^%[!(%u+)%]%s*$", from)] then
      add{ col = 0, stop = #s, lead = lead }
      add{ col = #s, text = { { alert[1], alert[2], bold = true } } }
      return out
    end
  end
  local left = math.max(width - 2 * #lead, 1)

  local level, text = s:match("^ ? ? ?(#+)()", from)
  if level and #level < 7 and (text > #s or s:find("^%s", text)) then
    local a = s:match("^%s*()", text)
    local b = #s:match("^(.-)%s*$")
    local closed = s:sub(a, b):match("^(.-)%s+#+$") or s:sub(a, b):match("^#+$") and ""
    if closed then b = a - 1 + #closed end
    add{ col = 0, stop = a - 1, lead = lead, rest = rest, head = #level }
    if b >= a then add{ col = a - 1, stop = b, hl = #level < 3 and "Bold" or "Heading" } end
    if b < #s then add{ col = math.max(b, a - 1), stop = #s, hide = true } end
    inline(add, s, a, b, refs)
    if #level < 3 then
      local under = { unpack(rest) }
      under[#under + 1] = { (#level == 1 and "━" or "─"):rep(left), "Fg3" }
      add{ below = under }
    end
    return out
  end

  if rule(s:sub(from)) then
    lead[#lead + 1] = { ("─"):rep(left), "Fg3" }
    add{ rows = { lead } }
    return out
  end

  if s:match("^ ? ? ?%[[^%]]+%]:%s*%S", from) then
    if quote then add{ col = 0, stop = from - 1, lead = lead, rest = rest } end
    add{ col = from - 1, stop = #s, hl = "Fg3" }
    return out
  end

  local indent, mark, after = s:match("^(%s*)([-*+])()", from)
  if not indent then indent, mark, after = s:match("^(%s*)(%d+[.)])()", from) end
  local done
  if indent and #mark < 11 and (after > #s or s:find("^%s", after)) then
    after = s:match("^%s*()", after)
    local box = s:match("^%[[ xX]%] ", after)
    done = box and box ~= "[ ] "
    local bullet, hl = bullets[math.floor(#indent / 2) % 3 + 1], "Fg2"
    if box then bullet, hl = done and "☑ " or "☐ ", done and "Done" or "Fg3"
    elseif mark:find("%d") then bullet = (" "):rep((digits or 0) - #mark) .. mark .. " " end
    from = after + #(box or "")
    if indent ~= "" then lead[#lead + 1] = { indent, "Fg" }; rest[#rest + 1] = lead[#lead] end
    lead[#lead + 1], rest[#rest + 1] = { bullet, hl }, { (" "):rep(M.width(bullet)), "Fg" }
  else
    indent = s:match("^[ \t]*", from)
    from = from + #indent
    if indent ~= "" then
      lead[#lead + 1] = { (indent:gsub("\t", "    ")), "Fg" }
      rest[#rest + 1] = lead[#lead]
    end
  end
  if #lead > 0 then add{ col = 0, stop = from - 1, lead = lead, rest = rest } end
  inline(add, s, from, #s, refs)
  if done and from <= #s then add{ col = from - 1, stop = #s, hl = "Checked" } end
  return out
end

-- fences finds the code blocks: for each line of one its opening line, its
-- language and which part of the block it is.
local function fences(lines)
  local out, open, block = {}, nil, nil
  for i, s in ipairs(lines) do
    local tick, info
    if s:find("^ *[`~]") then
      tick, info = s:match("^ ? ? ?(```+)([^`]*)$")
      if not tick then tick, info = s:match("^ ? ? ?(~~~+)(.*)$") end
    end
    if not open and tick then
      open, block = tick, info:match("%S+") or ""
      out[i] = { lang = block, part = "open" }
    elseif open then
      local close = tick and tick:sub(1, #open) == open and not info:find("%S")
      out[i] = { lang = block, part = close and "close" or "code" }
      if close then open = nil end
    end
  end
  return out
end

-- links are the urls of the [name]: url lines, and a string that names them.
local function links(lines, code)
  local refs, key = {}, {}
  for i, s in ipairs(lines) do
    local name, url
    if s:find("^ *%[") then name, url = s:match("^ ? ? ?%[([^%]]+)%]:%s*<?([^%s>]+)") end
    if name and not code[i] and not refs[name:lower()] then
      refs[name:lower()] = url
      key[#key + 1] = s
    end
  end
  return refs, table.concat(key, "\n")
end

local before = {}

function M.marks(lines, width)
  local code = fences(lines)
  local refs, names = links(lines, code)
  local now, out = {}, {}
  -- kept gives what make made for the same key in this call or the last.
  local function kept(key, make, ...)
    now[key] = now[key] or before[key] or make(...)
    return now[key]
  end
  local base = width .. "\0" .. names .. "\0"
  local i, alert, digits, list = 1, nil, 0, nil
  while i <= #lines do
    local s, c = lines[i], code[i]
    local mark, indent = number(s)
    if not mark or indent ~= list then digits, list = 0, nil end
    if c then
      alert = nil
      out[i] = kept("code\0" .. c.part .. c.lang .. "\0" .. #s, function()
        if c.part == "code" then return { { col = 0, stop = 0, lead = { { "│ ", "Fg3" } }, code = c.lang } } end
        local all = { { col = 0, stop = #s, hide = true } }
        if c.part == "open" and c.lang ~= "" then all[2] = { col = #s, text = { { c.lang, "Label" } } } end
        return all
      end)
    elseif not s:find("%S") then
      alert, out[i] = nil, {}
    else
      if s:find("^ ? ? ?>") then alert = alerts[s:match("^ ? ? ?>[%s>]*%[!(%u+)%]%s*$") or ""] or alert else alert = nil end
      if mark and digits == 0 then
        list = indent
        for k = i, #lines do
          local m, same = number(lines[k])
          if not m or same ~= indent then break end
          digits = math.max(digits, #m)
        end
      end
      out[i] = kept(base .. (alert and alert[1] or "") .. "\0" .. digits .. "\0" .. s, drawn, s, width, refs, alert, digits)
    end
    i = i + 1
  end
  before = now
  return out
end

return M
