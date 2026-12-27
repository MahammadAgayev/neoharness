module github.com/MahammadAgayev/neoharness/cmd/neoharness

go 1.26.2

require (
	github.com/MahammadAgayev/neoharness/api v0.0.0
	github.com/MahammadAgayev/neoharness/server v0.0.0
	github.com/MahammadAgayev/neoharness/tui v0.0.0
)

require (
	github.com/MahammadAgayev/neoharness/plugins v0.0.0 // indirect
	github.com/alecthomas/chroma/v2 v2.27.0 // indirect
	github.com/dlclark/regexp2/v2 v2.2.1 // indirect
	github.com/gdamore/encoding v1.0.1 // indirect
	github.com/gdamore/tcell/v2 v2.13.10 // indirect
	github.com/google/jsonschema-go v0.4.3 // indirect
	github.com/lucasb-eyer/go-colorful v1.3.0 // indirect
	github.com/modelcontextprotocol/go-sdk v1.8.0 // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	github.com/segmentio/asm v1.1.3 // indirect
	github.com/segmentio/encoding v0.5.4 // indirect
	github.com/yosida95/uritemplate/v3 v3.0.2 // indirect
	github.com/yuin/goldmark v1.8.7 // indirect
	github.com/yuin/gopher-lua v1.1.2 // indirect
	golang.org/x/oauth2 v0.35.0 // indirect
	golang.org/x/sync v0.20.0 // indirect
	golang.org/x/sys v0.41.0 // indirect
	golang.org/x/term v0.37.0 // indirect
	golang.org/x/text v0.31.0 // indirect
	golang.org/x/time v0.15.0 // indirect
)

replace (
	github.com/MahammadAgayev/neoharness/api => ../../api
	github.com/MahammadAgayev/neoharness/plugins => ../../plugins
	github.com/MahammadAgayev/neoharness/server => ../../server
	github.com/MahammadAgayev/neoharness/tui => ../../tui
)
