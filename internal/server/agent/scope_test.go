package agent

import "testing"

// A read-only command runs without a card only when nothing else can ride
// along with it.
func TestReadOnly(t *testing.T) {
	for cmd, want := range map[string]bool{
		"git status":           true,
		"git diff --stat":      true,
		"git log -5":           true,
		"ls -la src":           true,
		"rg foo server":        true,
		"cat README.md":        true,
		"go vet ./...":         true,
		"git status; rm -rf ~": false,
		"cat $(echo x)":        false,
		"ls > out":             false,
		"git branch -D main":   false,
		"git branch new":       false,
		"rg --pre=./x foo":     false,
		"rg --pre ./x foo":     false,
		"git diff --output=f":  false,
		"git log --output f":   false,
		"git diff --ext-diff":  false,
		"go vet -vettool=./x":  false,
		// The shell takes the quotes away before the command sees the flag.
		`git diff '--output=/home/me/.zshrc'`: false,
		`rg "--pre=./x" foo`:                  false,
		`git log "--output" f`:                false,
		`rg 'a b' src`:                        true,
		`git diff $X`:                         false,
		`cat \--pre`:                          false,
		`rg "it's`:                            false,
		// go vet takes the build flags, and -toolexec runs a program.
		"go vet -toolexec=rm ./...":         false,
		"go vet -C /tmp ./...":              false,
		"git log --pretty=oneline":          true,
		"git diff --output-indicator-new=+": true,
		"file -C -m x":                      false,
		"git push":                          false,
		"find . -delete":                    false,
		"FOO=1 ls":                          false,
		"go test ./...":                     false,
		"tail -f log &":                     false,
		"":                                  false,
	} {
		if got := ReadOnly(cmd); got != want {
			t.Errorf("ReadOnly(%q) = %v, want %v", cmd, got, want)
		}
	}
}

// An "always" remembers the command as the shell runs it, so quotes do not
// hide a flag from the check.
func TestCommandScope(t *testing.T) {
	for cmd, want := range map[string]string{
		"git push origin main":   "git push",
		`git push "--force"`:     "",
		`git push '-f' origin`:   "",
		`git commit -m "a fix"`:  "git commit",
		`git commit -m "$(id)"`:  "",
		`git commit -m "a \" b"`: "",
		"git -c x=y log":         "",
		"rm -rf build":           "",
		`"rm" -rf build`:         "",
		"ls":                     "ls",
	} {
		if got := CommandScope(cmd); got != want {
			t.Errorf("CommandScope(%q) = %q, want %q", cmd, got, want)
		}
	}
}

func TestFolderScope(t *testing.T) {
	for _, c := range []struct{ p, dir, want string }{
		{"/src/app/x.go", "/src/app", "/src/app/"},
		{"/src/app-old/x.go", "/src/app", ""},
		{"/home/me/.zshrc", "/src/app", ""},
		{"/src/app/x.go", "", ""},
	} {
		if got := FolderScope(c.p, c.dir); got != c.want {
			t.Errorf("FolderScope(%q, %q) = %q, want %q", c.p, c.dir, got, c.want)
		}
	}
}
