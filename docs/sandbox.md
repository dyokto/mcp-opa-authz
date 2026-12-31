# Sandbox and PDP client

`evaluate_policy` compiles and runs Rego that a model produced, inside this process. Three OPA built-ins are removed from the capability set for that reason:

| Built-in | Why |
| --- | --- |
| `http.send` | Lets a policy send arbitrary HTTP from wherever the server runs, such as a laptop or CI runner inside a private network (SSRF). |
| `net.lookup_ip_addr` | Can exfiltrate `input` through DNS lookups, with no port reachable. |
| `opa.runtime` | Returns the runtime configuration, including the process environment and every credential in it. |

Time, JWT, UUID and random built-ins are kept, because real authorization policies use them. A policy using a removed built-in fails to compile with a message naming it. The message points at `MCP_OPA_ALLOW_NETWORK_BUILTINS`, which turns them back on.

The PDP client is restricted too:

- `pdp_url` must be an absolute `http(s)` URL with a host and no userinfo.
- `AUTHZEN_PDP_TOKEN` is sent only to the origin of `AUTHZEN_PDP_URL`, not to another host named in `pdp_url`.
- Redirects are refused, so the `Authorization` header is never sent to another host.
- Responses are read through a byte cap.
- PDP error bodies are truncated before they reach the model's context.

Reporting a vulnerability: see [SECURITY.md](../SECURITY.md).
