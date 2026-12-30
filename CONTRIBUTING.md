# Contributing

This server is kept small. Changes that make its authorization answers more trustworthy are preferred over new features.

## Setup

You need Go (the version in `go.mod`), `make`, and for `make smoke` also `jq` and `python3`.

```bash
git clone https://github.com/dyokto/mcp-opa-authz.git
cd mcp-opa-authz
make test
make smoke
```

## Checks

```bash
make fmt          # gofmt -s
make vet          # go vet
make lint         # golangci-lint, config in .golangci.yml
make test         # go test -race
make smoke        # build + end-to-end MCP stdio session against a fake PDP
```

Run one test:

```bash
go test -race -run TestEvaluate_MissingDecisionIsAnErrorNotADeny -v ./...
```

CI runs all of the above plus `govulncheck`, `osv-scanner` and `actionlint`. Run `make lint && make test && make smoke` locally before you open a PR.

## Good first contributions

- Another example policy in `examples/`. Each one carries a header comment with its query and a sample input.
- A PDP this has not been tried against. If you try `authzen_evaluate` against a PDP not listed in [docs/running.md](docs/running.md), open an issue whether it works or not.
- A gap against the [AuthZEN 1.0 final text](https://openid.net/specs/authorization-api-1_0.html). Member names and request shapes are normative; a mismatch is a real bug even when both sides still parse.

## Things worth knowing before you change the code

The tests protect these rules.

- A failure is never reported as a deny. `evaluationResponse.Decision` is a `*bool` because AuthZEN makes the member required, so a response without it means the PDP did not answer. A plain `bool` would decode it as `false`. Every path that produces a decision has to keep the two apart, including HTTP status handling: `401` means *this server* failed to authenticate.
- Tool handlers return `error == nil`. Every user-facing failure goes back as `mcp.NewToolResultError` with a nil Go error. A non-nil error surfaces as a transport fault and the model never sees the message. The tests assert `res.IsError`, never a non-nil error.
- Batch decisions carry an explicit index. `deny_on_first_deny` and `permit_on_first_permit` can return fewer decisions than there were entries, and the result reports `truncated`. Do not match the two arrays by position, which could attach a decision to the wrong resource.
- `evaluate_policy` compiles source that came from a model and runs it in this process. `opa_capabilities.go` removes `http.send`, `net.lookup_ip_addr` and `opa.runtime`. Widening that set, bypassing `cfg.capabilities()`, or dropping the evaluation deadline is a security change, and the PR has to justify it as one.
- Everything echoed to the model is bounded: PDP response bodies, error snippets, traces. A new path that quotes untrusted text needs a cap.
- Entities go to the PDP byte for byte. Subject, action, resource and context stay as `json.RawMessage`. A decode/re-encode round trip reorders members and turns integers into floats, which can change the answer of a policy that depends on either.

## Structure

The code is a flat `package main`, with no `cmd/`, `internal/` or `pkg/`. Tools live in `tool_*.go` files and are registered from `main.go`. To add a tool, add a new `tool_*.go` file and one more `register…` call.

## Pull requests

- One logical change per PR. Keep refactors separate from behaviour changes.
- Add a test that fails without your fix. For anything touching a decision path, add the case where the PDP or the policy misbehaves, not only the happy path.
- Commit messages in English, conventional-commits style: `feat(authzen): …`, `fix: …`, `docs: …`, `chore(deps): …`.
- Update `CHANGELOG.md` under `## Unreleased` if the change is user-visible.

A `Claude review` job comments on pull requests from this repository. It does not block a merge. A red run means the review did not happen; it says nothing about the code.

## Reporting security issues

Do not open a public issue. See [SECURITY.md](./SECURITY.md).
