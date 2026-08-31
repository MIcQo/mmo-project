# Shared payload parsing for this project's hooks. Source, do not execute.
#
# A hook has to handle two shapes of tool call. Edit and Write name their target
# in .tool_input.file_path. Bash carries a shell command in .tool_input.command
# instead -- and files here are routinely written with heredocs and `sed -i`
# rather than the dedicated edit tools, so a hook that reads only file_path
# silently misses most of the writes it was built to catch.

# Anything that can modify a file, as a redirect or as a command argument.
HOOK_WRITE_INDICATOR='>|\bsed +-[a-zA-Z]*i|\btee\b|\bcp\b|\bmv\b|\btruncate\b|\bdd\b'

hook_payload=$(cat)
hook_file_path=$(jq -r '.tool_input.file_path // empty' <<<"$hook_payload")
hook_command=$(jq -r '.tool_input.command // empty' <<<"$hook_payload")

# hook_writes_path <extended-regex>
#
# True when this tool call writes to a path matching the regex. A *read* of the
# same path must not match -- blocking `grep`, `cat` or `go build` on a generated
# file would make it unusable rather than merely uneditable. A command that both
# mentions the path and redirects somewhere else (`grep x packets_gen.go > out`)
# is a false positive we accept: a spurious message costs one retry, a missed
# write costs the edit.
hook_writes_path() {
  local pattern="$1"

  if [ -n "$hook_file_path" ] && grep -Eq "$pattern" <<<"$hook_file_path"; then
    return 0
  fi

  if [ -n "$hook_command" ] \
    && grep -Eq "$pattern" <<<"$hook_command" \
    && grep -Eq "$HOOK_WRITE_INDICATOR" <<<"$hook_command"; then
    return 0
  fi

  return 1
}
