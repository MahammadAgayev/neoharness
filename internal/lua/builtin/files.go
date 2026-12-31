// Package builtin holds the built-in plugins, which are Lua files only. The
// engine that runs them is internal/lua. Those in optional and wip are not
// built in.
package builtin

import "embed"

//go:embed *.lua
var files embed.FS

// File is the source of a built-in plugin.
func File(name string) ([]byte, error) { return files.ReadFile(name) }
