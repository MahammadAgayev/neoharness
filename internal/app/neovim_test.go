package app

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MahammadAgayev/neoharness/internal/buffers"
	"github.com/MahammadAgayev/neoharness/internal/editor"
)

// asNeovim are keys that must do in a file what they do in Neovim: the same
// text after them, and the cursor in the same place.
var asNeovim = strings.Fields(`
	w 3w 9w 99w W 4W b wb 3wb 5Wb 5WB jB e 3e 9e 99e E 4E $e
	} 2} 3} 9} { }{ 5j{ 5j2{ G{
	0 ^ 3j^ $ 2$ 3$ l 3l 99l h $h $3h fo 2fo to $Fo $To fo; fo;, to; 2j% jfg% 4jw 4jb 3jw 2jb 4je
	dw d3w 3dw 2d3w d9w d99w wdw $dw 4wdw d5w jdw 2jdw 3jdw 4jdw 6jdw 7jdw
	dW dE d2W jd2W 2wdB dB db 2wdb 2wd2b 3wd5b jdb 3jdb 4jdb jwdb
	de d2e d9e $de 2jde
	d} d2} jd} jwd} 2jd} 3jd} 6jd} 7jd} d{ 2jd{ 4jd{ 4jwd{ 7jd{ 4j2wd{
	dh ldh 3ld2h dl d3l $d3l X 4lX 4l2X x 3x $x 99x D wD wd$ wd2$ d3$ d0 wd0 3jd^ 3jwd^
	dfo d2fo wd2to $dFo $d2To fod; fo;d, dfz
	dj d2j d99j 7jdj dk jdk 5jd3k dd 2dd d2d 2d2d 99dd 8jdd 8j2dd
	dG jdG d3G 5jd3G 5jd2gg jdgg d2gg 7jdG
	jd% jfgd% diw daw wdiw wdaw jfgdi( jfgda( dip dap 3jdap 7jdap
	cwone<Esc> c2wone<Esc> 2cwone<Esc> wcwone<Esc> $cwone<Esc> 2jcwone<Esc> c9wone<Esc> cWone<Esc> jcWone<Esc> 3jcwone<Esc>
	ceone<Esc> 2wcbone<Esc> c}one<Esc> jwc}one<Esc> ccone<Esc> 2ccone<Esc> cjone<Esc> c$one<Esc> Cone<Esc> sone<Esc> Sone<Esc>
	ywP y3wP ywwP yyp yyP y2jp yj8jP y}P yy3p ye$p jyb2jP
	dwu dwuu dw<C-r> dwu<C-r> d3wu dw. cwone<Esc>w. dd. dfo. x. 3x.
	J 3J jJ rx 3rx 99rx ixy<Esc> axy<Esc> Axy<Esc> Ixy<Esc> 3jIxy<Esc> oxy<Esc> Oxy<Esc>
	vwd vexd vjd v}d Vd Vjd wvbd vecone<Esc> veyP v3wd vlly$p v8jd vfod
	4j3wdw 4j2wd2w 4j3wywP 4j3wcwone<Esc> 4j3wD
	3G 5gg 99G 3Gd2G yj2p yj2P yw3P yw3p wdw$3P lxhXu vX wvjX
	dwP ddp ddP jddp xp wxP
`)

func TestKeysDoWhatTheyDoInNeovim(t *testing.T) {
	nvim, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("needs nvim")
	}
	const text = "one two three four five\nalpha beta(gamma, delta) end\n\n  indented line here\nfive six seven eight  \nnine ten\n\nlast para one\nlast para two\n"
	type result struct {
		Text      string
		Line, Off int
	}
	in, err := json.Marshal(map[string]any{"text": text, "keys": asNeovim})
	if err != nil {
		t.Fatal(err)
	}
	// One Neovim runs all the keys, each in a new buffer.
	const script = `
local input = vim.json.decode(io.read("*a"))
-- dd goes to the first non-blank here, as in Vim; Neovim turned that off.
vim.o.startofline = true
local lines, out = vim.split(vim.trim(input.text), "\n"), {}
for i, keys in ipairs(input.keys) do
  vim.cmd("enew!")
  vim.fn.setreg('"', "")
  local levels = vim.bo.undolevels
  vim.bo.undolevels = -1
  vim.api.nvim_buf_set_lines(0, 0, -1, true, lines)
  vim.bo.undolevels = levels
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  vim.cmd.normal({ bang = true, args = { vim.api.nvim_replace_termcodes(keys, true, false, true) } })
  local at = vim.api.nvim_win_get_cursor(0)
  out[i] = {
    Text = table.concat(vim.api.nvim_buf_get_lines(0, 0, -1, true), "\n") .. "\n",
    Line = at[1] - 1, Off = at[2],
  }
end
io.write(vim.json.encode(out))`
	dir := t.TempDir()
	writeText(t, filepath.Join(dir, "keys.lua"), script)
	cmd := exec.Command(nvim, "--clean", "--headless", "-n", "-l", filepath.Join(dir, "keys.lua"))
	cmd.Stdin = bytes.NewReader(in)
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("nvim: %v", err)
	}
	var want []result
	if err := json.Unmarshal(raw, &want); err != nil || len(want) != len(asNeovim) {
		t.Fatalf("nvim gave %d results for %d keys: %v", len(want), len(asNeovim), err)
	}
	path := filepath.Join(dir, "text.txt")
	writeText(t, path, text)
	h := start(t)
	h.openDemo()
	for i, keys := range asNeovim {
		h.a.ed.Reg = buffers.Register{}
		h.a.openFile(path, 0)
		ed := h.a.ed.Cur.Buf.Edit()
		h.press("gg", "0")
		h.press(editor.ParseKeys(keys, "")...)
		h.a.ed.FromWindow(h.a.ed.Cur)
		got := result{ed.Text(), ed.Line, ed.Off}
		// Neovim has one empty line where no text is left.
		if got.Text == "" {
			got.Text = "\n"
		}
		if got != want[i] {
			t.Errorf("%s: got %d:%d %q\nNeovim: %d:%d %q", keys, got.Line, got.Off, got.Text, want[i].Line, want[i].Off, want[i].Text)
		}
		h.press("<Esc>", ":e!", "<CR>")
	}
}
