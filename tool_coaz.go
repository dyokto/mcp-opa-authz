package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// coazOutput is the structured result of coaz_map.
type coazOutput struct {
	// Method is the MCP method the request was mapped for.
	Method string `json:"method"`
	// PassThrough means the binding allows the method without a PDP call.
	PassThrough bool `json:"pass_through"`
	// MappingSource is "declared" or "default".
	MappingSource string `json:"mapping_source,omitempty"`
	// API is the AuthZEN API the request is for: "access_evaluation" or
	// "access_evaluations".
	API string `json:"api,omitempty"`
	// Request is the AuthZEN request body a PEP would send.
	Request json.RawMessage `json:"request,omitempty"`
	// Warnings are what a PEP SHOULD warn about.
	Warnings []string `json:"warnings,omitempty"`
	// Decision is present when a decision was reached: by the binding itself
	// (an unknown method is denied) or, with evaluate, by the PDP. True only
	// when every decision in the request is a permit.
	Decision *bool `json:"decision,omitempty"`
	// DecidedBy is "binding" when the binding denied without the PDP, and
	// "pdp" when the decision came from the PDP.
	DecidedBy string `json:"decided_by,omitempty"`
	// Reason explains a decision the binding reached without the PDP.
	Reason string `json:"reason,omitempty"`
	// Decisions are the PDP's per-entry answers for an evaluations request.
	Decisions []batchDecision `json:"decisions,omitempty"`
	// Truncated is true when the PDP stopped early: Decisions is a prefix of
	// the request's entries, ending in the deny that decided it.
	Truncated bool   `json:"truncated,omitempty"`
	PDPURL    string `json:"pdp_url,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

func registerCOAZTool(s *server.MCPServer, client *pdpClient) {
	s.AddTool(
		mcp.NewTool("coaz_map",
			mcp.WithDescription(
				"Build the AuthZEN request that a COAZ-MCP enforcement point (OpenID "+
					"AuthZEN COAZ binding for MCP, Draft 1) would send for one MCP request: "+
					"the tool's declared x-authzen-mapping if it has one, the binding's "+
					"default mapping otherwise. Use it to check what a mapping produces "+
					"before deploying it, or, with evaluate, to get the PDP's answer for it. "+
					"Token claims are used as given; this tool does not verify a token."),
			mcp.WithTitleAnnotation("Map an MCP request to AuthZEN (COAZ-MCP)"),
			mcp.WithReadOnlyHintAnnotation(true),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithIdempotentHintAnnotation(true),
			mcp.WithOpenWorldHintAnnotation(true),
			withOutputSchema[coazOutput](),
			mcp.WithString("method",
				mcp.Description("JSON-RPC method of the MCP request. Defaults to tools/call."),
			),
			mcp.WithString("params",
				mcp.Description(`JSON object: the request's params. For tools/call, `+
					`{"name":"get_customer","arguments":{"id":"cust-12345"}}`),
			),
			mcp.WithString("token",
				mcp.Required(),
				mcp.Description(`JSON object of the access token's decoded claims. Example: `+
					`{"sub":"alice@example.com","client_id":"agent-app","aud":"https://mcp.example.com"}`),
			),
			mcp.WithString("input_schema",
				mcp.Description("JSON object: the tool's inputSchema from tools/list. Its "+
					coazMappingKey+", if any, is the declared mapping. Do not pass with mapping."),
			),
			mcp.WithString("mapping",
				mcp.Description("JSON object: a declared mapping on its own, the value of "+
					coazMappingKey+". Do not pass with input_schema."),
			),
			mcp.WithString("subject_claim",
				mcp.Description("Claim that carries the subject identity, when it is not sub "+
					"(an on-behalf-of claim). Defaults to sub."),
			),
			mcp.WithString("resource_id",
				mcp.Description("This MCP server's resource identifier. Used for server-scoped "+
					"methods in place of the aud claim; needed when aud lists several audiences."),
			),
			mcp.WithBoolean("evaluate",
				mcp.Description("Send the request to the PDP and return its decision. "+
					"Default false: only build the request."),
			),
			mcp.WithString("pdp_url",
				mcp.Description("With evaluate, override the endpoint, as for authzen_evaluate "+
					"(or authzen_evaluate_batch when the mapping uses the evaluations envelope)."),
			),
		),
		func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return coazMap(ctx, req, client)
		},
	)
}

func coazMap(ctx context.Context, req mcp.CallToolRequest, client *pdpClient) (*mcp.CallToolResult, error) {
	in, err := readCOAZArgs(req, client.cfg)
	if err != nil {
		return toolErrorf("%v", err), nil
	}

	evalCtx, cancel := context.WithTimeout(ctx, client.cfg.RegoTimeout)
	res, err := resolveCOAZ(evalCtx, in)
	cancel()
	if err != nil {
		return toolErrorf("%v", err), nil
	}

	out := coazOutput{Method: in.Method, PassThrough: res.PassThrough, Warnings: res.Warnings}
	if res.Deny != "" {
		deny := false
		out.Decision, out.Reason, out.DecidedBy = &deny, res.Deny, "binding"
		return structuredResult(out)
	}
	if res.PassThrough {
		return structuredResult(out)
	}
	if len(res.Request) > client.cfg.MaxArgBytes {
		return toolErrorf("COAZ mapping error: the mapped request is %d bytes, over the %d byte limit",
			len(res.Request), client.cfg.MaxArgBytes), nil
	}
	out.MappingSource = res.Source
	out.Request = res.Request
	if res.Envelope == coazEvaluation {
		out.API = "access_evaluation"
	} else {
		out.API = "access_evaluations"
	}

	if !req.GetBool("evaluate", false) {
		return structuredResult(out)
	}
	if res.Envelope == coazEvaluation {
		err = coazEvaluateOne(ctx, req, client, res, &out)
	} else {
		err = coazEvaluateMany(ctx, req, client, res, &out)
	}
	if err != nil {
		return toolErrorf("%v", err), nil
	}
	out.DecidedBy = "pdp"
	return structuredResult(out)
}

func coazEvaluateOne(ctx context.Context, req mcp.CallToolRequest, client *pdpClient, res coazResult, out *coazOutput) error {
	endpoint, err := client.resolveEndpoint(req.GetString("pdp_url", ""))
	if err != nil {
		return err
	}
	var decoded evaluationResponse
	requestID, err := client.postJSON(ctx, endpoint, res.Request, &decoded)
	out.PDPURL, out.RequestID = endpoint, requestID
	if err != nil {
		return err
	}
	if decoded.Decision == nil {
		return fmt.Errorf("PDP response has no `decision` member, which AuthZEN 1.0 requires; "+
			"endpoint %s, request id %s", endpoint, requestID)
	}
	out.Decision = decoded.Decision
	return nil
}

// earlyDeny reports whether a short list is what deny_on_first_deny returns:
// the request asked for that semantic, and the list is permits ending in the
// first deny (AuthZEN 1.0 §Evaluations Semantics).
func earlyDeny(request json.RawMessage, decisions []batchDecision) bool {
	var body struct {
		Options struct {
			Semantic string `json:"evaluations_semantic"`
		} `json:"options"`
	}
	if json.Unmarshal(request, &body) != nil || body.Options.Semantic != "deny_on_first_deny" || len(decisions) == 0 {
		return false
	}
	last := len(decisions) - 1
	for i, d := range decisions {
		if d.Decision != (i != last) {
			return false
		}
	}
	return true
}

// coazEvaluateMany sends an evaluations request. §Mapping Envelopes: the
// message is allowed only if every decision is a permit. A short list is only
// accepted as what deny_on_first_deny returns, and is then a deny; any other
// short list is an error, not a decision.
func coazEvaluateMany(ctx context.Context, req mcp.CallToolRequest, client *pdpClient, res coazResult, out *coazOutput) error {
	endpoint := req.GetString("pdp_url", "")
	if endpoint == "" {
		var err error
		endpoint, _, err = client.advertisedOrDefault(ctx, "access_evaluations_endpoint", pathEvaluations,
			func(m *pdpMetadata) string { return m.AccessEvaluationsEndpoint }, nil)
		if err != nil {
			return err
		}
	}
	if err := validatePDPURL(endpoint); err != nil {
		return err
	}
	var decoded evaluationsResponse
	requestID, err := client.postJSON(ctx, endpoint, res.Request, &decoded)
	out.PDPURL, out.RequestID = endpoint, requestID
	if err != nil {
		return err
	}
	if decoded.Evaluations == nil {
		return fmt.Errorf("PDP response has no `evaluations` member, which AuthZEN 1.0 requires for a "+
			"batch request. Endpoint %s, request id %s", endpoint, requestID)
	}
	if len(decoded.Evaluations) > res.Entries {
		return fmt.Errorf("PDP returned %d decisions for %d evaluations. Endpoint %s, request id %s",
			len(decoded.Evaluations), res.Entries, endpoint, requestID)
	}
	all := true
	for i, e := range decoded.Evaluations {
		if e.Decision == nil {
			return fmt.Errorf("evaluation %d in the PDP response has no `decision` member, which "+
				"AuthZEN 1.0 requires. Endpoint %s, request id %s", i, endpoint, requestID)
		}
		all = all && *e.Decision
		out.Decisions = append(out.Decisions, batchDecision{Index: i, Decision: *e.Decision, Context: e.Context})
	}
	if n := len(decoded.Evaluations); n < res.Entries && !earlyDeny(res.Request, out.Decisions) {
		out.Decisions = nil
		return fmt.Errorf("PDP returned %d decisions for %d evaluations, and the list is not a "+
			"deny_on_first_deny prefix ending in its first deny; COAZ-MCP needs every one. "+
			"Endpoint %s, request id %s", n, res.Entries, endpoint, requestID)
	}
	out.Truncated = len(decoded.Evaluations) < res.Entries
	out.Decision = &all
	return nil
}

// exactIntegers rejects an integer that a float64 cannot hold exactly.
// Expressions read params and token as decoded JSON, and the mapped request
// goes out through structpb, so such an id would reach the PDP as another id.
func exactIntegers(name, s string) error {
	if s == "" {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("argument %q is not valid JSON: %w", name, err)
		}
		n, ok := tok.(json.Number)
		if !ok || strings.ContainsAny(string(n), ".eE") {
			continue
		}
		i, err := n.Int64()
		if err != nil || i > 1<<53 || i < -(1<<53) {
			return fmt.Errorf("argument %q: integer %s is beyond 2^53 and cannot be carried exactly; pass it as a string",
				name, truncate(string(n), 64))
		}
	}
}

// maxCOAZNameLen bounds the method and subject_claim arguments.
const maxCOAZNameLen = 256

// readCOAZArgs reads the tool's arguments into a coazInput.
func readCOAZArgs(req mcp.CallToolRequest, cfg *config) (coazInput, error) {
	in := coazInput{
		Method:       req.GetString("method", "tools/call"),
		SubjectClaim: req.GetString("subject_claim", ""),
		ResourceID:   req.GetString("resource_id", ""),
		MaxBytes:     cfg.MaxArgBytes,
	}
	if in.Method == "" {
		in.Method = "tools/call"
	}
	// Both are echoed back, in the output and in errors.
	for name, v := range map[string]string{"method": in.Method, "subject_claim": in.SubjectClaim} {
		if len(v) > maxCOAZNameLen {
			return in, fmt.Errorf("argument %q is %d bytes, over the %d byte limit", name, len(v), maxCOAZNameLen)
		}
	}

	var token map[string]any
	ok, err := optionalJSON(req, "token", cfg.MaxArgBytes, &token)
	if err != nil {
		return in, err
	}
	if !ok {
		return in, fmt.Errorf("missing required argument %q", "token")
	}
	if token == nil {
		return in, fmt.Errorf("argument %q must be a JSON object of claims", "token")
	}
	in.Token = token

	if _, err := optionalJSON(req, "params", cfg.MaxArgBytes, &in.Params); err != nil {
		return in, err
	}
	for _, name := range []string{"token", "params"} {
		if err := exactIntegers(name, req.GetString(name, "")); err != nil {
			return in, err
		}
	}

	mapping, err := jsonObjectArg(req, "mapping", cfg.MaxArgBytes, false)
	if err != nil {
		return in, err
	}
	schema, err := jsonObjectArg(req, "input_schema", cfg.MaxArgBytes, false)
	if err != nil {
		return in, err
	}
	switch {
	case mapping != nil && schema != nil:
		return in, fmt.Errorf("pass either mapping or input_schema, not both")
	case mapping != nil:
		in.Mapping = mapping
	case schema != nil:
		var s map[string]json.RawMessage
		if err := json.Unmarshal(schema, &s); err != nil {
			return in, fmt.Errorf("argument %q: %w", "input_schema", err)
		}
		// No x-authzen-mapping means the default mapping applies
		// (§Declaring a Mapping).
		if m, has := s[coazMappingKey]; has {
			if _, err := asJSONObject(m); err != nil {
				return in, coazErrorf("%s: %v", coazMappingKey, err)
			}
			in.Mapping = m
		}
	}
	return in, nil
}
