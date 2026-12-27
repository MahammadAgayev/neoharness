#!/bin/sh
# Emits the agent's stream for a repeatable UI recording.
set -eu
IFS= read -r prompt
case "$prompt" in
    *"Check the add and done commands"*)
        sleep 18
        printf '%s\n' '{"type":"result","subtype":"success","result":"The add and done commands work as expected."}'
        ;;
    *)
        sleep 1
        printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"tool_use","id":"read","name":"Read","input":{"file_path":"todo.py"}}]}}'
        sleep 1
        printf '%s\n' '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"read","content":"The done command calls items.pop(int(args[1]) - 1)."}]}}'
        printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"tool_use","id":"grep","name":"Grep","input":{"pattern":"items.pop","path":"todo.py"}}]}}'
        sleep 3
        printf '%s\n' '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"grep","content":"31:        items.pop(int(args[1]) - 1)"}]}}'
        printf '%s\n' '{"type":"result","subtype":"success","result":"`done 0` removes the last task. Python treats `-1` as the last index.\n\nReject numbers outside `1..len(items)` before removing a task."}'
        ;;
esac
