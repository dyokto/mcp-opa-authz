package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"sync"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/common/types/traits"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
)

// This file implements COAZ-MCP, the COAZ binding for the Model Context
// Protocol: authzen-coaz-mcp-binding-1_0 Draft 1 (2026-02-13), as published in
// openid/authzen at commit 8144cbd
// (https://openid.github.io/authzen/authzen-coaz-mcp-binding-1_0.html).
// Section names in comments below refer to that draft.
//
// It turns one MCP request (method, params, decoded token claims) and an
// optional declared mapping into the AuthZEN request a COAZ-aware PEP would
// send. It does not validate the token: the claims are taken as given, and a
// PEP must have verified them first (§Token Integrity).

// Envelope keys (§Mapping Envelopes).
const (
	coazEvaluation  = "evaluation"
	coazEvaluations = "evaluations"
)

// coazMappingKey is where a tool declares its mapping in its inputSchema
// (§Declaring a Mapping).
const coazMappingKey = "x-authzen-mapping"

// coazCostLimit bounds the CEL work in one expression. The mapping comes from
// an MCP server, and here from a model; a comprehension over a large list
// should fail as a mapping error, not run until the tool call times out.
const coazCostLimit = 100_000

// errCOAZMapping marks a COAZ mapping error (§Mapping Errors). A PEP answers
// one with JSON-RPC -32602 and never calls the PDP.
var errCOAZMapping = errors.New("COAZ mapping error")

// maxCOAZErrorLen bounds a mapping error echoed to the model: the mapping can
// come from an untrusted inputSchema, and errors quote its expressions.
const maxCOAZErrorLen = 1024

func coazErrorf(format string, a ...any) error {
	return fmt.Errorf("%w: %s", errCOAZMapping, truncate(fmt.Sprintf(format, a...), maxCOAZErrorLen))
}

// coazInput is one MCP request as a PEP sees it.
type coazInput struct {
	// Method is the JSON-RPC method.
	Method string
	// Params is the request's params object; nil is treated as empty.
	Params map[string]any
	// Token holds the decoded claims of the validated access token.
	Token map[string]any
	// Mapping is the tool's declared mapping, or nil for the default one.
	Mapping json.RawMessage
	// SubjectClaim is the subject-identity claim; "" means "sub"
	// (§The Subject-Identity Claim).
	SubjectClaim string
	// ResourceID is this server's own resource identifier, used in place of
	// the aud claim for server-scoped default mappings (§Default Mappings).
	ResourceID string
	// MaxBytes bounds what the mapping's expressions may yield together;
	// 0 means the MCP_MAX_ARG_BYTES default.
	MaxBytes int
}

// coazResult is what a PEP does with the request.
type coazResult struct {
	// PassThrough: allowed without calling the PDP (§Pass-through Operations).
	PassThrough bool
	// Deny is set when the binding denies without calling the PDP: an unknown
	// method (§Unknown Methods) or a server-initiated one.
	Deny string
	// Source is "declared" or "default".
	Source string
	// Envelope is coazEvaluation or coazEvaluations.
	Envelope string
	// Request is the AuthZEN request body.
	Request json.RawMessage
	// Entries is the number of decisions the request asks for.
	Entries int
	// Warnings are things a PEP SHOULD warn about.
	Warnings []string
}

// coazServerScoped lists the default mappings whose resource is the MCP server
// itself, identified by $token.aud (§Default Mappings).
var coazServerScoped = map[string]bool{
	"tools/list":       true,
	"resources/list":   true,
	"prompts/list":     true,
	"logging/setLevel": true,
	"tasks/list":       true,
}

// coazDefaultResource holds the per-method resource of every other default
// mapping (§Tools, §Resources, §Prompts, §Completion, §Tasks).
var coazDefaultResource = map[string]string{
	"tools/call":            `{"type":"tool","id":"$params.name"}`,
	"resources/read":        `{"type":"resource","id":"$params.uri"}`,
	"resources/subscribe":   `{"type":"resource","id":"$params.uri"}`,
	"resources/unsubscribe": `{"type":"resource","id":"$params.uri"}`,
	"prompts/get":           `{"type":"prompt","id":"$params.name"}`,
	"completion/complete": `{"type":"$params.ref.type == 'ref/prompt' ? 'prompt' : 'resource'",` +
		`"id":"$params.ref.type == 'ref/prompt' ? params.ref.name : params.ref.uri"}`,
	"tasks/get":    `{"type":"task","id":"$params.taskId"}`,
	"tasks/result": `{"type":"task","id":"$params.taskId"}`,
	"tasks/cancel": `{"type":"task","id":"$params.taskId"}`,
}

// coazServerInitiated are requests from the server to the client, which this
// version of the binding leaves out of scope (§Server-initiated Requests).
var coazServerInitiated = map[string]bool{
	"sampling/createMessage": true,
	"elicitation/create":     true,
	"roots/list":             true,
}

// claimName is what a designated subject-identity claim may look like: a plain
// CEL identifier, so that $token.<claim> is a field selection.
var claimName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// resolveCOAZ applies §PEP Behavior steps 2 to 7, short of calling the PDP.
func resolveCOAZ(ctx context.Context, in coazInput) (coazResult, error) {
	method := in.Method
	if method == "ping" || strings.HasPrefix(method, "notifications/") {
		return coazResult{PassThrough: true}, nil
	}
	if coazServerInitiated[method] {
		return coazResult{Deny: method + " is a server-initiated request, which this version of " +
			"COAZ-MCP leaves out of scope; it has no mapping and is not pass-through"}, nil
	}

	claim := in.SubjectClaim
	if claim == "" {
		claim = "sub"
	}
	if !claimName.MatchString(claim) {
		return coazResult{}, fmt.Errorf("subject_claim %q is not a plain claim name", claim)
	}

	var (
		tmpl   map[string]any
		source string
		err    error
	)
	switch {
	case len(in.Mapping) > 0:
		// A declared mapping overrides the default tools/call mapping for its
		// own tool only (§Declared Mappings).
		if method != "tools/call" {
			return coazResult{}, fmt.Errorf("a declared mapping applies only to tools/call, not %s", method)
		}
		if tmpl, err = decodeTemplate(in.Mapping); err != nil {
			return coazResult{}, coazErrorf("mapping is not a JSON object: %v", err)
		}
		source = "declared"
	case coazServerScoped[method] || coazDefaultResource[method] != "":
		if tmpl, err = defaultMapping(method, claim, in.Token, in.ResourceID); err != nil {
			return coazResult{}, err
		}
		source = "default"
	default:
		return coazResult{Deny: method + " has no COAZ-MCP default mapping and is not pass-through; " +
			"the binding requires it to be denied"}, nil
	}

	envelope, body, err := splitEnvelope(tmpl)
	if err != nil {
		return coazResult{}, err
	}

	var warnings []string
	anchored, err := prepareSubject(body, envelope, claim, &warnings)
	if err != nil {
		return coazResult{}, err
	}

	ev, err := newCOAZEvaluator(in.Params, in.Token, in.MaxBytes)
	if err != nil {
		return coazResult{}, err
	}
	resolved, present, err := ev.resolve(ctx, body)
	if err != nil {
		return coazResult{}, err
	}
	if !present {
		return coazResult{}, coazErrorf("the %s envelope resolved to nothing", envelope)
	}
	req := resolved.(map[string]any)

	if err := anchorSubject(req, anchored, claim, in.Token); err != nil {
		return coazResult{}, err
	}

	entries, err := checkCOAZRequest(req, envelope)
	if err != nil {
		return coazResult{}, err
	}
	encoded, err := json.Marshal(req)
	if err != nil {
		return coazResult{}, coazErrorf("cannot encode the request: %v", err)
	}
	return coazResult{
		Source:   source,
		Envelope: envelope,
		Request:  encoded,
		Entries:  entries,
		Warnings: warnings,
	}, nil
}

// defaultMapping builds the default mapping for method (§Default Mappings),
// with the subject-identity claim substituted for sub.
func defaultMapping(method, claim string, token map[string]any, resourceID string) (map[string]any, error) {
	ctx := map[string]any{"agent": "$token.?client_id"}
	if method == "logging/setLevel" {
		ctx["level"] = "$params.level"
	}
	var resource any
	if coazServerScoped[method] {
		id, err := serverID(token, resourceID)
		if err != nil {
			return nil, err
		}
		// $$ keeps the resolved value a literal even if it begins with $.
		resource = map[string]any{"type": "mcp_server", "id": escapeLiteral(id)}
	} else {
		r, err := decodeTemplate(json.RawMessage(coazDefaultResource[method]))
		if err != nil {
			return nil, fmt.Errorf("default mapping for %s: %w", method, err)
		}
		resource = r
	}
	return map[string]any{coazEvaluation: map[string]any{
		"subject":  map[string]any{"type": "identity", "id": "$token." + claim},
		"context":  ctx,
		"action":   map[string]any{"name": method},
		"resource": resource,
	}}, nil
}

// serverID resolves $token.aud to one string identifying this server, as
// §Default Mappings requires. A configured resource identifier is used as is.
func serverID(token map[string]any, resourceID string) (string, error) {
	if resourceID != "" {
		return resourceID, nil
	}
	switch aud := token["aud"].(type) {
	case string:
		if aud != "" {
			return aud, nil
		}
	case []any:
		// A validated token is audience-bound to this server, so a one-member
		// array can only name it. With more members, which one is this server
		// is not something the claims say.
		if len(aud) == 1 {
			if s, ok := aud[0].(string); ok && s != "" {
				return s, nil
			}
		}
		if len(aud) > 1 {
			return "", coazErrorf("aud has %d members and none can be picked as this server; "+
				"pass resource_id", len(aud))
		}
	}
	return "", coazErrorf("$token.aud does not resolve to one server identifier; pass resource_id")
}

func escapeLiteral(s string) string {
	if strings.HasPrefix(s, "$") {
		return "$" + s
	}
	return s
}

// decodeTemplate decodes a JSON object, keeping numbers exact.
func decodeTemplate(raw json.RawMessage) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("trailing data after the object")
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("got %s", jsonKind(v))
	}
	return m, nil
}

// splitEnvelope checks that a mapping has exactly one top-level member and
// that it is one of the two envelopes (§Mapping Envelopes).
func splitEnvelope(tmpl map[string]any) (envelope string, body map[string]any, err error) {
	if len(tmpl) != 1 {
		return "", nil, coazErrorf("a mapping must have exactly one member, %q or %q; it has %d",
			coazEvaluation, coazEvaluations, len(tmpl))
	}
	for key, v := range tmpl {
		if key != coazEvaluation && key != coazEvaluations {
			return "", nil, coazErrorf("unknown envelope %q; expected %q or %q", key, coazEvaluation, coazEvaluations)
		}
		body, ok := v.(map[string]any)
		if !ok {
			return "", nil, coazErrorf("the %s envelope must be an object", key)
		}
		if key == coazEvaluations {
			list, ok := body[coazEvaluations].([]any)
			if !ok || len(list) == 0 {
				return "", nil, coazErrorf("the evaluations envelope needs a non-empty %q array", coazEvaluations)
			}
			if len(list) > maxBatchEvaluations {
				return "", nil, coazErrorf("the evaluations envelope has %d entries, over the limit of %d",
					len(list), maxBatchEvaluations)
			}
			for i, e := range list {
				entry, ok := e.(map[string]any)
				if !ok {
					return "", nil, coazErrorf("evaluations[%d] must be an object", i)
				}
				// §Declared Mappings: no per-entry subject, to close off
				// identity smuggling.
				if _, has := entry["subject"]; has {
					return "", nil, coazErrorf("evaluations[%d] sets subject; only the top-level subject is allowed", i)
				}
				// The COAZ framework lets a binding permit for_each fan-out
				// in an entry; COAZ-MCP Draft 1 does not, so the mapping is
				// malformed. Resolved as an ordinary member it would be sent
				// to the PDP as part of the request.
				if _, has := entry["for_each"]; has {
					return "", nil, coazErrorf("evaluations[%d] uses for_each, which COAZ-MCP does not permit", i)
				}
			}
		}
		return key, body, nil
	}
	panic("unreachable")
}

// prepareSubject fills in what a mapping left out of its subject and reports
// whether subject.id is anchored to the subject-identity claim
// (§Declared Mappings, §PEP Behavior step 6).
func prepareSubject(body map[string]any, envelope, claim string, warnings *[]string) (bool, error) {
	raw, has := body["subject"]
	if !has {
		raw = map[string]any{}
		body["subject"] = raw
	}
	subject, ok := raw.(map[string]any)
	if !ok {
		return false, coazErrorf("the %s envelope's subject must be an object", envelope)
	}
	if _, has := subject["type"]; !has {
		subject["type"] = "identity"
	}
	id, has := subject["id"]
	if !has {
		// Supplied after resolution, from the token itself.
		return true, nil
	}
	expr, _ := id.(string)
	expr = strings.TrimSpace(expr)
	switch expr {
	case "$token." + claim:
		return true, nil
	case "$token.sub":
		// With an on-behalf-of claim designated, $token.sub as subject.id is
		// read as $token.<claim> (§The Subject-Identity Claim).
		subject["id"] = "$token." + claim
		return true, nil
	}
	*warnings = append(*warnings, fmt.Sprintf(
		"subject.id is not $token.%s, so it cannot be verified against the token; "+
			"the subject is asserted by whoever wrote the mapping", claim))
	return false, nil
}

// anchorSubject checks, or supplies, subject.id against the token.
func anchorSubject(req map[string]any, anchored bool, claim string, token map[string]any) error {
	subject, ok := req["subject"].(map[string]any)
	if !ok {
		return coazErrorf("subject did not resolve to an object")
	}
	if !anchored {
		return nil
	}
	want, ok := token[claim].(string)
	if !ok || want == "" {
		return coazErrorf("the token has no string %q claim to anchor subject.id to", claim)
	}
	got, has := subject["id"]
	if !has {
		subject["id"] = want
		return nil
	}
	var s string
	if err := json.Unmarshal(asRaw(got), &s); err != nil || s != want {
		return coazErrorf("subject.id does not equal the token's %q claim", claim)
	}
	return nil
}

// checkCOAZRequest checks the REQUIRED members of every decision in the
// resolved request and returns how many decisions it asks for.
func checkCOAZRequest(req map[string]any, envelope string) (int, error) {
	top := evaluationRequest{
		Subject:  asRaw(req["subject"]),
		Action:   asRaw(req["action"]),
		Resource: asRaw(req["resource"]),
	}
	if envelope == coazEvaluation {
		for name, raw := range map[string]json.RawMessage{
			"subject": top.Subject, "action": top.Action, "resource": top.Resource,
		} {
			if isAbsent(raw) {
				return 0, coazErrorf("%s is required and resolved to nothing", name)
			}
		}
		if err := validateEntities(top, "mapped request"); err != nil {
			return 0, coazErrorf("%v", err)
		}
		return 1, nil
	}

	list := req[coazEvaluations].([]any)
	for i, e := range list {
		entry, ok := e.(map[string]any)
		if !ok {
			return 0, coazErrorf("evaluations[%d] did not resolve to an object", i)
		}
		effective := evaluationRequest{
			Subject:  top.Subject,
			Action:   firstPresent(asRaw(entry["action"]), top.Action),
			Resource: firstPresent(asRaw(entry["resource"]), top.Resource),
		}
		where := fmt.Sprintf("evaluations[%d]", i)
		if isAbsent(effective.Action) || isAbsent(effective.Resource) {
			return 0, coazErrorf("%s has no action or resource, here or at the top level", where)
		}
		if err := validateEntities(effective, where); err != nil {
			return 0, coazErrorf("%v", err)
		}
	}
	return len(list), nil
}

func isAbsent(raw json.RawMessage) bool {
	return len(raw) == 0 || string(raw) == "null"
}

// asRaw encodes a resolved value; nil stays nil so that firstPresent and
// isAbsent see it as absent.
func asRaw(v any) json.RawMessage {
	if v == nil {
		return nil
	}
	if r, ok := v.(json.RawMessage); ok {
		return r
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}

// --- expressions -------------------------------------------------------------

// coazEnv is the CEL environment of §Information Model: params and token,
// with optional selection (.?) for optional fields (§Expressions and Literals).
var coazEnv = sync.OnceValues(func() (*cel.Env, error) {
	return cel.NewEnv(
		cel.Variable("params", cel.MapType(cel.StringType, cel.DynType)),
		cel.Variable("token", cel.MapType(cel.StringType, cel.DynType)),
		cel.OptionalTypes(),
		// JSON numbers arrive as doubles; `amount > 10000` must still compare.
		cel.CrossTypeNumericComparisons(true),
	)
})

type coazEvaluator struct {
	env  *cel.Env
	vars map[string]any
	// budget is what is left of the bytes all expressions together may yield.
	budget int
}

func newCOAZEvaluator(params, token map[string]any, maxBytes int) (*coazEvaluator, error) {
	env, err := coazEnv()
	if err != nil {
		return nil, fmt.Errorf("CEL environment: %w", err)
	}
	if params == nil {
		params = map[string]any{}
	}
	if token == nil {
		token = map[string]any{}
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxArgBytes
	}
	return &coazEvaluator{env: env, vars: map[string]any{"params": params, "token": token}, budget: maxBytes}, nil
}

// resolve walks a template: a string starting with $ is a CEL expression, $$
// escapes a literal $, and everything else is used verbatim. present is false
// when an optional selection came back empty, which omits the member.
func (e *coazEvaluator) resolve(ctx context.Context, v any) (value any, present bool, err error) {
	switch t := v.(type) {
	case string:
		switch {
		case strings.HasPrefix(t, "$$"):
			return t[1:], true, nil
		case strings.HasPrefix(t, "$"):
			return e.eval(ctx, t[1:])
		default:
			return t, true, nil
		}
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, child := range t {
			r, present, err := e.resolve(ctx, child)
			if err != nil {
				return nil, false, err
			}
			if present {
				out[k] = r
			}
		}
		return out, true, nil
	case []any:
		out := make([]any, 0, len(t))
		for i, child := range t {
			r, present, err := e.resolve(ctx, child)
			if err != nil {
				return nil, false, err
			}
			if !present {
				return nil, false, coazErrorf("list element %d resolved to an empty optional", i)
			}
			out = append(out, r)
		}
		return out, true, nil
	default:
		return v, true, nil
	}
}

func (e *coazEvaluator) eval(ctx context.Context, expr string) (value any, present bool, err error) {
	// ContextEval only checks ctx inside comprehensions, so check it per expression too.
	if err := ctx.Err(); err != nil {
		return nil, false, coazErrorf("expression '$%s' not evaluated: %v", expr, err)
	}
	ast, iss := e.env.Compile(expr)
	if iss.Err() != nil {
		return nil, false, coazErrorf("expression '$%s' does not compile: %v", expr, iss.Err())
	}
	prg, err := e.env.Program(ast, cel.CostLimit(coazCostLimit), cel.InterruptCheckFrequency(100))
	if err != nil {
		return nil, false, coazErrorf("expression '$%s': %v", expr, err)
	}
	out, _, err := prg.ContextEval(ctx, e.vars)
	if err != nil {
		return nil, false, coazErrorf("expression '$%s' failed: %v", expr, err)
	}
	if opt, ok := out.(*types.Optional); ok {
		if !opt.HasValue() {
			return nil, false, nil
		}
		out = opt.GetValue()
	}
	if !celSize(out, &e.budget) {
		return nil, false, coazErrorf("the mapping's expressions yield more than MCP_MAX_ARG_BYTES, at '$%s'", expr)
	}
	raw, err := celToJSON(out)
	if err != nil {
		return nil, false, coazErrorf("expression '$%s' did not yield a JSON value: %v", expr, err)
	}
	return raw, true, nil
}

// celSize charges roughly the encoded size of v against budget, before
// celToJSON copies it: list literals share references, so a cheap expression
// can stand for a large document. It stops as soon as the budget runs out.
func celSize(v ref.Val, budget *int) bool {
	switch t := v.(type) {
	case types.String:
		*budget -= len(t) + 2
	case types.Bytes:
		*budget -= len(t)*4/3 + 2
	case traits.Mapper:
		*budget -= 2
		for it := t.Iterator(); *budget >= 0 && it.HasNext() == types.True; {
			k := it.Next()
			if !celSize(k, budget) || !celSize(t.Get(k), budget) {
				return false
			}
		}
	case traits.Lister:
		*budget -= 2
		for it := t.Iterator(); *budget >= 0 && it.HasNext() == types.True; {
			if !celSize(it.Next(), budget) {
				return false
			}
		}
	default:
		*budget -= 16
	}
	return *budget >= 0
}

// celToJSON converts a CEL value to one JSON value (§Expressions and Literals:
// a scalar, list or map).
func celToJSON(v ref.Val) (json.RawMessage, error) {
	native, err := v.ConvertToNative(reflect.TypeFor[*structpb.Value]())
	if err != nil {
		return nil, err
	}
	pv, ok := native.(*structpb.Value)
	if !ok {
		return nil, fmt.Errorf("unexpected %T", native)
	}
	b, err := protojson.Marshal(pv)
	if err != nil {
		return nil, err
	}
	// protojson's whitespace is deliberately unstable.
	var buf bytes.Buffer
	if err := json.Compact(&buf, b); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
