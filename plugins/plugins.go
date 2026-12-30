// Package plugins holds the built-in Lua plugins. A file of the same name in
// ~/.neoharness/plugins takes the place of one here. Those in core always
// load: no config turns them off or takes their place.
package plugins

import "embed"

//go:embed *.lua core/*.lua
var Files embed.FS
