<!-- site:skip -->
<img src="https://raw.githubusercontent.com/dyokto/.github/main/assets/projects/mcp-opa-authz.png" alt="mcp-opa-authz" width="150" align="right">
<!-- /site:skip -->

# mcp-opa-authz

[![ci](https://github.com/dyokto/mcp-opa-authz/actions/workflows/ci.yml/badge.svg)](https://github.com/dyokto/mcp-opa-authz/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/dyokto/mcp-opa-authz.svg)](https://pkg.go.dev/github.com/dyokto/mcp-opa-authz)
[![License: Apache-2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](./LICENSE)

mcp-opa-authz is an [MCP](https://modelcontextprotocol.io) server that lets an agent check authorization against policy instead of guessing. It evaluates Rego you give it, or asks an [OpenID AuthZEN 1.0](https://openid.net/specs/authorization-api-1_0.html) policy decision point (PDP).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="demo/demo-dark.gif">
  <img alt="An MCP tools/call to evaluate_policy over stdio with examples/rbac.rego: bob writing is defined and false, the trace shows bob resolving to viewer, viewer granting only read, and line 25 failing on write equals read; alice, an editor, gets true" src="demo/demo-light.gif" width="800">
</picture>

> [!IMPORTANT]
> mcp-opa-authz is before 1.0: tool arguments, tool results and environment variables may change between minor releases.

## Install

```bash
brew install kanywst/tap/mcp-opa-authz
# or, without Homebrew:
go install github.com/dyokto/mcp-opa-authz@latest

claude mcp add opa-authz -- mcp-opa-authz
```

That is enough for `evaluate_policy`. Point it at a PDP to get the rest:

```bash
claude mcp add opa-authz \
  --env AUTHZEN_PDP_URL=http://localhost:8181/access/v1/evaluation \
  -- mcp-opa-authz
```

The [quick start](docs/quickstart.md) installs it, connects an MCP client, and asks `evaluate_policy` for one denied and one allowed answer without a model. Docs site: <https://dyokto.github.io/mcp-opa-authz/>. Also listed on [Glama](https://glama.ai/mcp/servers/dyokto/mcp-opa-authz).

## Tools

| Tool | Answers | Needs |
| --- | --- | --- |
| `evaluate_policy` | "What does this Rego say?" Evaluated in-process by [OPA](https://www.openpolicyagent.org/). | Nothing external |
| `authzen_evaluate` | "What does the PDP that governs this system say?" | A reachable PDP |
| `authzen_evaluate_batch` | The same, over a list: which of these may the subject touch? | A reachable PDP |
| `authzen_search` | "Who may…", "which resources may…", "what may…": the PDP lists what is permitted. | A PDP with the Search APIs |
| `authzen_discover` | "Which endpoints does this PDP offer?" | A reachable PDP |
| `coaz_map` | "What request does a COAZ-MCP enforcement point send for this MCP call?" | Nothing external; a PDP with `evaluate` |

Use `evaluate_policy` to write or debug a policy you have the source of, and `authzen_evaluate` when the decision has to come from the PDP your system uses. [docs/tools.md](docs/tools.md) has every parameter and result.

## What the answers mean

- `evaluate_policy` returns `defined` alongside `value`. A query that matches no rule is `defined: false`: the policy has no answer, which is not a deny.
- A PDP response without `decision` is an error, not a deny. So is a 401, which means this server failed to authenticate to the PDP.
- A batch with `permit_on_first_permit` or `deny_on_first_deny` can return fewer decisions than you sent, so each decision carries the index of its request.
- `results: []` from a search means nothing is permitted. A response with no `results`, or with a result of the wrong entity type, is an error.

## Documentation

- [docs/quickstart.md](docs/quickstart.md): install, connect a client, then one denied and one allowed decision over stdio
- [docs/tools.md](docs/tools.md): every tool's parameters and results
- [docs/configuration.md](docs/configuration.md): environment variables and their defaults
- [docs/running.md](docs/running.md): from source, in a container, and in Cursor and other MCP clients; PDPs it works with
- [docs/standards.md](docs/standards.md): which parts of AuthZEN 1.0 and COAZ-MCP are implemented
- [docs/sandbox.md](docs/sandbox.md): the Rego sandbox and the limits on the PDP client
- [CHANGELOG.md](CHANGELOG.md), [CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md)

## Security

`evaluate_policy` runs Rego that a model may have written from untrusted text, so `http.send`, `net.lookup_ip_addr` and `opa.runtime` are removed. The PDP client refuses redirects and caps what it reads. [docs/sandbox.md](docs/sandbox.md) has the details.

Reporting a vulnerability: see [SECURITY.md](./SECURITY.md).

## Examples

[`examples/`](./examples/) has reference Rego policies for `evaluate_policy`:

- [`rbac.rego`](./examples/rbac.rego): role to permission mapping
- [`abac.rego`](./examples/abac.rego): clearance level comparison
- [`k8s_admission.rego`](./examples/k8s_admission.rego): admission control, required labels

## Verifying a release

Each release has a checksum file signed with cosign and a CycloneDX SBOM per archive. The container image is not signed.

```bash
TAG=v0.8.1
gh release download "$TAG" -R dyokto/mcp-opa-authz -p '*-checksums.txt*'

# The workflow that signed the release: dyokto/mcp-opa-authz for releases after
# v0.7.0, kanywst/mcp-opa-authz (the repository's earlier name) up to v0.7.0.
SIGNER=dyokto/mcp-opa-authz

cosign verify-blob \
  --bundle "mcp-opa-authz-${TAG#v}-checksums.txt.sigstore.json" \
  --certificate-identity "https://github.com/${SIGNER}/.github/workflows/release.yml@refs/tags/${TAG}" \
  --certificate-oidc-issuer 'https://token.actions.githubusercontent.com' \
  "mcp-opa-authz-${TAG#v}-checksums.txt"
```

Then check the archive you downloaded against that file:

```bash
sha256sum -c "mcp-opa-authz-${TAG#v}-checksums.txt" --ignore-missing
```

## Contributing

See [CONTRIBUTING.md](./CONTRIBUTING.md). Another example policy, a PDP this has not been tried against, or a gap against the AuthZEN text is a good first contribution.

## License

Apache-2.0. See [LICENSE](./LICENSE) and [NOTICE](./NOTICE). Releases up to v0.7.0 were published under MIT.
