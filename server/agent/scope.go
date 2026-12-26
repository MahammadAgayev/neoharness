package agent

import (
	"path"
	"strings"
)

// CommandScope is what an "allow always" of a shell command remembers: the
// command and its subcommand, such as `git push`. A command that does more
// than one thing, through `;`, `&`, `|`, “ ` “, `<`, `>`, a newline or
// `$(`, has none: an allowed `go test` must not let `go test; rm -rf ~`
// through. Neither has one that runs what it is given, deletes, or takes a
// destructive flag.
func CommandScope(cmd string) string {
	f, ok := simple(cmd)
	if !ok || neverAlways[path.Base(f[0])] {
		return ""
	}
	for _, w := range f[1:] {
		if destructive[w] {
			return ""
		}
	}
	if !subcommands[f[0]] || len(f) == 1 {
		return f[0]
	}
	// `git -c core.pager=… log` sets options before the subcommand.
	if strings.HasPrefix(f[1], "-") {
		return ""
	}
	return f[0] + " " + f[1]
}

// FolderScope is what an "allow always" of a file change remembers: the
// thread's folder dir, when the file p is inside it. Empty otherwise.
func FolderScope(p, dir string) string {
	p = path.Clean(p)
	d := strings.TrimSuffix(path.Clean(dir), "/") + "/"
	if dir == "" || !strings.HasPrefix(p, d) {
		return ""
	}
	return d
}

// ReadOnly reports whether a shell command only reads, so it can run without
// asking: one simple command from a short list, with no flag that runs a
// program, writes a file or destroys.
func ReadOnly(cmd string) bool {
	f, ok := simple(cmd)
	if !ok {
		return false
	}
	for _, w := range f[1:] {
		if destructive[w] {
			return false
		}
		for _, p := range writesOrRuns {
			if strings.HasPrefix(w, p) {
				return false
			}
		}
	}
	if readOnly[f[0]] {
		return true
	}
	return len(f) > 1 && readOnlySub[f[0]+" "+f[1]]
}

// simple splits a command that does one thing into words. ok is false for a
// chain, a redirect, a substitution or an assignment.
func simple(cmd string) (words []string, ok bool) {
	if strings.ContainsAny(cmd, ";&|`<>\n") || strings.Contains(cmd, "$(") {
		return nil, false
	}
	f := strings.Fields(cmd)
	if len(f) == 0 || strings.Contains(f[0], "=") {
		return nil, false
	}
	return f, true
}

// readOnly are commands that only read, but for the flags in writesOrRuns.
// find is not one: -exec and -delete change things; nor is file, whose -C
// writes a file.
var readOnly = map[string]bool{
	"ls": true, "cat": true, "head": true, "tail": true, "wc": true, "rg": true,
	"grep": true, "pwd": true, "which": true, "stat": true,
}

// readOnlySub are subcommands that only read. git branch is not one: given
// a name, it makes a branch.
var readOnlySub = map[string]bool{
	"git status": true, "git diff": true, "git log": true, "git show": true,
	"go vet": true,
}

// writesOrRuns are flags that make a read-only command run a program or
// write a file: rg --pre, git diff --output and --ext-diff, go vet
// -vettool.
var writesOrRuns = []string{"--pre", "--output", "--ext-diff", "-vettool", "--vettool"}

// subcommands are tools whose second word says what they do: `git status`
// and `git push` are different requests.
var subcommands = map[string]bool{
	"git": true, "go": true, "npm": true, "pnpm": true, "yarn": true, "bun": true,
	"cargo": true, "docker": true, "kubectl": true, "gh": true, "brew": true,
	"pip": true, "pip3": true, "uv": true, "bazel": true, "terraform": true,
	"helm": true, "swift": true, "dotnet": true, "mvn": true, "gradle": true,
}

// neverAlways are commands that run whatever they are given or delete
// things; one approval of them says nothing about the next call.
var neverAlways = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "fish": true, "dash": true,
	"env": true, "xargs": true, "sudo": true, "doas": true, "su": true,
	"exec": true, "eval": true, "command": true, "nohup": true, "time": true,
	"timeout": true, "watch": true, "nice": true, "find": true,
	"python": true, "python3": true, "node": true, "deno": true, "ruby": true,
	"perl": true, "php": true, "osascript": true, "npx": true, "bunx": true,
	"rm": true, "dd": true, "ssh": true, "scp": true, "curl": true, "wget": true,
}

// destructive flags undo work or skip checks wherever they appear.
var destructive = map[string]bool{
	"--force": true, "-f": true, "--force-with-lease": true, "--hard": true,
	"-rf": true, "-fr": true, "-fd": true, "-fdx": true, "-D": true,
	"--delete": true, "--no-verify": true, "--mirror": true, "--prune": true,
}
