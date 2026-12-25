#!/bin/sh
# Records tools-run.ndjson: a run where a subagent writes, edits and runs
# Bash, so the adapter's tool results are tested against Claude's real wire
# format. Runs in an empty folder with no user settings, hooks or MCP servers,
# so the recording holds nothing from this machine. The sed takes out the home
# folder and the random part of the folder name, which partial chunks may split;
# scrub.jq takes out Claude Code's plugins, skills, flags and task paths.
set -eu
here="$(cd "$(dirname "$0")" && pwd)"
out="$here/tools-run.ndjson"
dir=$(mktemp -d /tmp/nhtools.XXXXXX)
cd "$dir"
claude -p --output-format stream-json --verbose --include-partial-messages \
	--model haiku --setting-sources project \
	--strict-mcp-config --mcp-config '{"mcpServers":{}}' \
	--permission-mode bypassPermissions \
	"Do these steps in order, one tool call each, and say only 'done' at the end.
1. Use the Task tool (subagent_type general-purpose). Tell the subagent: use the Write tool to create notes.md with the three lines 'one', 'two', 'three'; then use the Edit tool to change 'two' to 'TWO'. The subagent must not do anything else.
2. Yourself, use the Edit tool on notes.md to change 'three' to 'THREE'.
3. Use Bash: sed -i '' 's/one/ONE/' notes.md && cat notes.md
4. Use Bash: echo failing >&2; exit 3" |
	sed "s#$HOME#/Users/user#g; s#/private/tmp/#/tmp/#g; s#${dir#/tmp/nhtools}##g" |
	jq -c -f "$here/scrub.jq" >"$out"
rm -rf "$dir"
wc -l "$out"
