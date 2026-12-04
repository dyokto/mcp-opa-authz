# Sourced, hidden, at the start of demo/demo.tape: builds mcp-opa-authz and
# puts it and demo/mcp-call (a stdio MCP client in a few lines of jq) first on
# PATH, then works in a throwaway directory holding examples/rbac.rego. Only
# evaluate_policy is called, so no PDP and nothing leaves the machine.
demo_root=$PWD
demo_dir=$(mktemp -d "${TMPDIR:-/tmp}/mcp-opa-authz-demo.XXXXXX")
go build -o "$demo_dir/bin/mcp-opa-authz" . || return 1
cp demo/mcp-call "$demo_dir/bin/" || return 1
cp examples/rbac.rego "$demo_dir/" || return 1
export PATH="$demo_dir/bin:$PATH"
cd "$demo_dir" || return 1
export PS1='\[\e[38;2;255;91;20m\]$\[\e[0m\] '
demo_cleanup() { cd "$demo_root" && rm -rf "$demo_dir"; }
