# Keeps only what the adapter reads from records that carry details of the
# machine and of Claude Code's build: plugins, skills, flags, paths.
if .type == "system" and .subtype == "init" then
  {type, subtype, cwd, session_id, model, slash_commands: [], terminal_slash_commands}
elif .type == "user" and (.tool_use_result | type) == "object" and .tool_use_result.isAsync then
  .message.content |= map(if .type == "tool_result" then .content = "Async agent launched." else . end)
  | .tool_use_result = {isAsync: true, status: "async_launched"}
elif .type == "system" and .subtype == "task_notification" then
  del(.output_file)
else . end
