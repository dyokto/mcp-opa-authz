# Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `AUTHZEN_PDP_URL` | _(unset)_ | Default Access Evaluation endpoint. |
| `AUTHZEN_PDP_TOKEN` | _(unset)_ | `Authorization` header value. A value with no scheme is sent as `Bearer <token>`. Sent only to the origin of `AUTHZEN_PDP_URL`. |
| `AUTHZEN_PDP_TIMEOUT` | `10s` | Per-request timeout. |
| `AUTHZEN_PDP_MAX_RESPONSE_BYTES` | `1048576` | Response read limit. A longer response fails with an error that names this setting. |
| `MCP_OPA_EVAL_TIMEOUT` | `5s` | Wall-clock limit on one Rego evaluation, and on evaluating one COAZ mapping. |
| `MCP_MAX_ARG_BYTES` | `1048576` | Per-argument size limit. |
| `MCP_OPA_ALLOW_NETWORK_BUILTINS` | `false` | Re-enable the network built-ins. See [Sandbox and PDP client](sandbox.md). |

A malformed value stops the server at startup; it is not replaced by the default.
