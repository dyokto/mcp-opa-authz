# Examples

Reference Rego policies for `evaluate_policy`. Each carries a header comment with its query and a sample input, so you can hand a file and its header to the tool and get an answer without reading the rest.

| File | Pattern | Query |
| --- | --- | --- |
| [`rbac.rego`](./rbac.rego) | Role-based: roles → permissions | `data.rbac.allow` |
| [`abac.rego`](./abac.rego) | Attribute-based: clearance level comparison | `data.abac.allow` |
| [`k8s_admission.rego`](./k8s_admission.rego) | Admission control: required labels | `data.k8s.admission.violation` |

All three are Rego v1: rule bodies use `if`, multi-value rules use `contains`. Pass `rego_version: "v0"` if you are debugging a pre-OPA-1.0 policy of your own.

## In a session

```bash
claude mcp add opa-authz -- mcp-opa-authz
```

Then ask a question:

> Evaluate examples/rbac.rego for alice trying to delete doc-1. Why does it answer that?

The model reads the file, picks `data.rbac.allow`, sends `{"user":"alice","action":"delete","resource":"doc-1"}`, and reads back the decision. Adding "why" gets it to pass `trace: true`, which returns the evaluation trace. That is usually enough to see which rule body failed.

`"defined": true, "value": false` is a deny. `"defined": false` means nothing matched and there was no default.

## Over stdio, by hand

MCP is JSON-RPC over stdin/stdout, so the tools are reachable without a client. The `initialize` handshake is required before any `tools/call`.

Keep stdin open until the reply arrives: when stdin closes, the server cancels calls that are still running, and a bare `printf | mcp-opa-authz` gets `eval_cancel_error: context canceled` back. The `sleep` does that.

```bash
{ printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"cli","version":"0"}}}' \
  '{"jsonrpc":"2.0","method":"notifications/initialized"}' \
  "$(jq -nc --arg r "$(cat examples/rbac.rego)" \
      '{jsonrpc:"2.0",id:2,method:"tools/call",params:{name:"evaluate_policy",arguments:{
         rego:$r,
         query:"data.rbac.allow",
         input_json:"{\"user\":\"alice\",\"action\":\"read\"}"
       }}}')"; sleep 2; } \
  | mcp-opa-authz | jq -r 'select(.id==2) | .result.content[0].text'
```

```json
{
  "defined": true,
  "value": true,
  "result_set": [ … ]
}
```

## Against a real PDP

To ask a running PDP the same question, set `AUTHZEN_PDP_URL` and use `authzen_evaluate`. [`opa-authzen-plugin`](https://github.com/dyokto/opa-authzen-plugin) serves these same policies over the AuthZEN API if you want to compare the two answers.
