// Package plugins holds the built-in Lua plugins. A file of the same name in
// ~/.neoharness/plugins takes the place of one here.
package plugins

import "embed"

//go:embed *.lua
var Files embed.FS
