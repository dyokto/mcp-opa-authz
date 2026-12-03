# Standards conformance

Implements [Authorization API 1.0](https://openid.net/specs/authorization-api-1_0.html), approved as an OpenID **Final Specification** in January 2026:

| Section | Status |
| --- | --- |
| Access Evaluation (`POST /access/v1/evaluation`) | `authzen_evaluate` |
| Access Evaluations, batch (`POST /access/v1/evaluations`) | `authzen_evaluate_batch` |
| PDP Metadata (`GET /.well-known/authzen-configuration`) | `authzen_discover` |
| Subject / Action / Resource information model | Required members validated before the request is sent |
| `X-Request-ID` correlation (§Request Identification) | Sent on every call and returned in the result; a response echoing a different identifier is rejected |
| Search APIs (subject / resource / action, with pagination) | `authzen_search` |
| [COAZ-MCP](https://openid.github.io/authzen/authzen-coaz-mcp-binding-1_0.html) Draft 1: declared and default mappings | `coaz_map` (builds and optionally evaluates the request; does not enforce) |
