# The README demo. Render with demo/render.sh (vhs v0.12.1); the theme and
# shared settings come from demo/style/. Set lines go first: vhs ignores a
# Set that comes after any other command. The default size from
# demo/style/common.tape fits this demo.
Require go
Require jq

# Build out of sight. The marker is split with quotes so it only appears in
# the command's output, never in the typed line, or Wait would match the
# moment it was typed. A failed setup never prints it, so the render fails.
Hide
Type `source demo/setup.sh && echo "SETUP""_OK"`
Enter
Wait+Screen@300s /SETUP_OK/
Type "clear"
Enter
Sleep 300ms
Show

# mcp-call sends initialize and one tools/call over stdio, as an MCP client
# does. bob may not write doc-1: the policy defines allow and says false.
Type@20ms `mcp-call evaluate_policy rego=@rbac.rego query=data.rbac.allow \`
Enter
Type@20ms `  input_json='{"user":"bob","action":"write"}' trace=true | tee bob.json | jq -c '{defined, value}'`
Sleep 400ms
Enter
Wait
Sleep 2s

# Why: the trace walks bob to viewer, viewer to read, and fails on
# "write" = "read".
Type `jq -r '.trace[]' bob.json | grep -E 'Unify "|Fail'`
Sleep 400ms
Enter
Wait
Sleep 5s

# alice is an editor, and editors may write.
Type@20ms `mcp-call evaluate_policy rego=@rbac.rego query=data.rbac.allow \`
Enter
Type@20ms `  input_json='{"user":"alice","action":"write"}' | jq -c '{defined, value}'`
Sleep 400ms
Enter
Wait
Sleep 4s

Hide
Type "demo_cleanup"
Enter
