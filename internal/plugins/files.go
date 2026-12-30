package plugins

import (
	"embed"
	"io/fs"
)

//go:embed lua/*.lua
var embedded embed.FS

// builtinFile is the source of a built-in plugin.
func builtinFile(name string) ([]byte, error) { return fs.ReadFile(embedded, "lua/"+name) }
