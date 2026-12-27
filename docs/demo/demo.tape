# Record from the repository root with: sh scripts/demo/setup.sh
Output demo.gif

Set Shell zsh
Set FontSize 20
Set Width 1100
Set Height 540
Set Padding 18
Set Theme "rose-pine"
Set TypingSpeed 38ms

Hide
Type `cd "$NEOHARNESS_HOME/../todo" && export PATH="$NEOHARNESS_HOME/..:$PATH" && clear` Enter
Sleep 500ms
Show

Type "neoharness" Enter
Wait+Screen@10s /write to/
Sleep 800ms

Type ":open tests Check the add and done commands" Enter
Wait+Screen@10s /write to tests/
Sleep 500ms
Type ":open review" Enter
Wait+Screen@10s /write to review/
Type "What happens if I run done 0?" Enter
Wait+Screen@10s /2 tool calls/
Wait+Screen@10s /removes the last task/
Sleep 2s

Escape
Type "G"
Type "?2 tool calls" Enter
Type "za"
Wait+Screen@5s /Grep .*1 row/
Sleep 2s
Type " s"
Wait+Screen@5s /running · 1/
Sleep 3s
