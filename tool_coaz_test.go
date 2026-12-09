package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
)

// The token and request of the COAZ-MCP draft's running example
// (§Expressions and Literals).
const (
	coazToken = `{"sub":"alice@example.com","client_id":"http://agentprovider.com/agent-app-id",` +
		`"iss":"https://auth.example.com","aud":"https://mcp.example.com","exp":1750000000}`
	coazGetCustomerParams = `{"name":"get_customer","arguments":{"id":"cust-12345","case":"case-67890"}}`
	coazGetCustomerSchema = `{"type":"object","properties":{"id":{"type":"string"},"case":{"type":"string"}},` +
		`"required":["id"],"x-authzen-mapping":{"evaluation":{` +
		`"subject":{"type":"identity","id":"$token.sub"},` +
		`"action":{"name":"get_customer"},` +
		`"resource":{"type":"customer","id":"$params.arguments.id"},` +
		`"context":{"agent":"$token.?client_id","case":"$params.arguments.case"}}}}`
	coazCopyObjectMapping = `{"evaluations":{"subject":{"type":"identity","id":"$token.sub"},` +
		`"context":{"agent":"$token.?client_id"},"evaluations":[` +
		`{"action":{"name":"read"},"resource":{"type":"storage_object","id":"$params.arguments.source"}},` +
		`{"action":{"name":"write"},"resource":{"type":"storage_object","id":"$params.arguments.destination"}}]}}`
	coazCopyObjectParams = `{"name":"copy_object","arguments":{"source":"/bucket/reports/q1.pdf",` +
		`"destination":"/bucket/archive/q1.pdf"}}`
)

func callCOAZ(t *testing.T, client *pdpClient, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := coazMap(context.Background(), newRequest("coaz_map", args), client)
	if err != nil {
		t.Fatalf("coazMap returned a non-nil error: %v", err)
	}
	return res
}

func coazClient() *pdpClient { return newPDPClient(testConfig()) }

// requireJSONEqual compares two JSON documents by value.
func requireJSONEqual(t *testing.T, got json.RawMessage, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got is not JSON: %v: %s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want is not JSON: %v", err)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	if !bytes.Equal(gb, wb) {
		t.Fatalf("request mismatch\n got: %s\nwant: %s", gb, wb)
	}
}

// --- the draft's own examples -------------------------------------------------

func TestCOAZ_SingleEvaluationExample(t *testing.T) {
	out := structured[coazOutput](t, callCOAZ(t, coazClient(), map[string]any{
		"params": coazGetCustomerParams, "token": coazToken, "input_schema": coazGetCustomerSchema,
	}))
	if out.MappingSource != "declared" || out.API != "access_evaluation" {
		t.Fatalf("source %q api %q, want declared access_evaluation", out.MappingSource, out.API)
	}
	// §Single-evaluation Example, figure "Resulting Access Evaluation request".
	requireJSONEqual(t, out.Request, `{
	  "subject": { "type": "identity", "id": "alice@example.com" },
	  "action": { "name": "get_customer" },
	  "resource": { "type": "customer", "id": "cust-12345" },
	  "context": { "agent": "http://agentprovider.com/agent-app-id", "case": "case-67890" }
	}`)
	if out.Decision != nil {
		t.Fatal("a decision was reported without evaluate")
	}
}

func TestCOAZ_MultiEvaluationExample(t *testing.T) {
	out := structured[coazOutput](t, callCOAZ(t, coazClient(), map[string]any{
		"params": coazCopyObjectParams, "token": coazToken, "mapping": coazCopyObjectMapping,
	}))
	if out.API != "access_evaluations" {
		t.Fatalf("api = %q, want access_evaluations", out.API)
	}
	// §Multi-evaluation Example.
	requireJSONEqual(t, out.Request, `{
	  "subject": { "type": "identity", "id": "alice@example.com" },
	  "context": { "agent": "http://agentprovider.com/agent-app-id" },
	  "evaluations": [
	    { "action": { "name": "read" },
	      "resource": { "type": "storage_object", "id": "/bucket/reports/q1.pdf" } },
	    { "action": { "name": "write" },
	      "resource": { "type": "storage_object", "id": "/bucket/archive/q1.pdf" } }
	  ]
	}`)
}

func TestCOAZ_ConditionalExpressionExample(t *testing.T) {
	mapping := `{"evaluation":{
	  "subject":{"type":"$token.roles.exists(r, r == 'treasury') ? 'treasury_user' : 'standard_user'","id":"$token.sub"},
	  "action":{"name":"$params.arguments.currency == 'USD' ? 'domestic_transfer' : 'international_transfer'"},
	  "resource":{"type":"account","id":"$params.arguments.from_account",
	    "properties":{"sensitivity":"$params.arguments.amount > 10000 ? 'high' : 'standard'"}},
	  "context":{"agent":"$token.?client_id","target_account":"$params.arguments.to_account"}}}`
	params := `{"name":"transfer_funds","arguments":{"from_account":"A","to_account":"B","amount":25000,"currency":"EUR"}}`
	token := `{"sub":"alice","roles":["treasury"]}`

	out := structured[coazOutput](t, callCOAZ(t, coazClient(), map[string]any{
		"params": params, "token": token, "mapping": mapping,
	}))
	// No client_id claim: the optional selection omits context.agent.
	requireJSONEqual(t, out.Request, `{
	  "subject":{"type":"treasury_user","id":"alice"},
	  "action":{"name":"international_transfer"},
	  "resource":{"type":"account","id":"A","properties":{"sensitivity":"high"}},
	  "context":{"target_account":"B"}}`)
}

// --- default mappings ---------------------------------------------------------

func TestCOAZ_ToolWithoutMappingGetsTheDefault(t *testing.T) {
	out := structured[coazOutput](t, callCOAZ(t, coazClient(), map[string]any{
		"params":       `{"name":"get_local_weather","arguments":{"zip":"94110"}}`,
		"token":        coazToken,
		"input_schema": `{"type":"object","properties":{"zip":{"type":"string"}}}`,
	}))
	if out.MappingSource != "default" {
		t.Fatalf("source = %q, want default", out.MappingSource)
	}
	requireJSONEqual(t, out.Request, `{
	  "subject":{"type":"identity","id":"alice@example.com"},
	  "context":{"agent":"http://agentprovider.com/agent-app-id"},
	  "action":{"name":"tools/call"},
	  "resource":{"type":"tool","id":"get_local_weather"}}`)
}

func TestCOAZ_ServerScopedDefaultUsesAud(t *testing.T) {
	out := structured[coazOutput](t, callCOAZ(t, coazClient(), map[string]any{
		"method": "tools/list", "token": coazToken,
	}))
	requireJSONEqual(t, out.Request, `{
	  "subject":{"type":"identity","id":"alice@example.com"},
	  "context":{"agent":"http://agentprovider.com/agent-app-id"},
	  "action":{"name":"tools/list"},
	  "resource":{"type":"mcp_server","id":"https://mcp.example.com"}}`)
}

func TestCOAZ_AudArrayNeedsResourceID(t *testing.T) {
	token := `{"sub":"alice","aud":["https://mcp.example.com","https://other.example.com"]}`
	requireToolError(t, callCOAZ(t, coazClient(), map[string]any{
		"method": "prompts/list", "token": token,
	}), "resource_id")

	out := structured[coazOutput](t, callCOAZ(t, coazClient(), map[string]any{
		"method": "prompts/list", "token": token, "resource_id": "https://mcp.example.com",
	}))
	if !strings.Contains(string(out.Request), `"id":"https://mcp.example.com"`) {
		t.Fatalf("resource_id was not used: %s", out.Request)
	}
}

func TestCOAZ_CompletionDefault(t *testing.T) {
	out := structured[coazOutput](t, callCOAZ(t, coazClient(), map[string]any{
		"method": "completion/complete",
		"params": `{"ref":{"type":"ref/resource","uri":"file:///a.txt"},"argument":{"name":"x","value":"y"}}`,
		"token":  `{"sub":"alice"}`,
	}))
	requireJSONEqual(t, out.Request, `{
	  "subject":{"type":"identity","id":"alice"},
	  "context":{},
	  "action":{"name":"completion/complete"},
	  "resource":{"type":"resource","id":"file:///a.txt"}}`)
}

func TestCOAZ_PassThrough(t *testing.T) {
	for _, m := range []string{"ping", "notifications/initialized"} {
		out := structured[coazOutput](t, callCOAZ(t, coazClient(), map[string]any{
			"method": m, "token": `{"sub":"alice"}`,
		}))
		if !out.PassThrough || out.Request != nil || out.Decision != nil {
			t.Fatalf("%s: %+v, want pass-through with no request", m, out)
		}
	}
}

// §Unknown Methods: fail closed, without a PDP call.
func TestCOAZ_UnknownMethodIsDenied(t *testing.T) {
	for _, m := range []string{"vendor/doSomething", "sampling/createMessage"} {
		out := structured[coazOutput](t, callCOAZ(t, coazClient(), map[string]any{
			"method": m, "token": `{"sub":"alice"}`, "evaluate": true,
		}))
		if out.Decision == nil || *out.Decision {
			t.Fatalf("%s: decision %v, want false", m, out.Decision)
		}
		if out.Reason == "" || out.Request != nil || out.PDPURL != "" || out.DecidedBy != "binding" {
			t.Fatalf("%s: %+v, want a reason, no request and no PDP call", m, out)
		}
	}
}

// --- subject identity ---------------------------------------------------------

func TestCOAZ_OmittedSubjectIsSuppliedFromToken(t *testing.T) {
	out := structured[coazOutput](t, callCOAZ(t, coazClient(), map[string]any{
		"params":  coazGetCustomerParams,
		"token":   coazToken,
		"mapping": `{"evaluation":{"action":{"name":"read"},"resource":{"type":"customer","id":"$params.arguments.id"}}}`,
	}))
	if !strings.Contains(string(out.Request), `"subject":{"id":"alice@example.com","type":"identity"}`) {
		t.Fatalf("subject not supplied from the token: %s", out.Request)
	}
}

func TestCOAZ_OnBehalfOfClaim(t *testing.T) {
	out := structured[coazOutput](t, callCOAZ(t, coazClient(), map[string]any{
		"params":        coazGetCustomerParams,
		"token":         `{"sub":"agent-7","obo":"alice","client_id":"agent-7"}`,
		"input_schema":  coazGetCustomerSchema,
		"subject_claim": "obo",
	}))
	if !strings.Contains(string(out.Request), `"id":"alice"`) || strings.Contains(string(out.Request), `"id":"agent-7"`) {
		t.Fatalf("$token.sub was not read as the on-behalf-of claim: %s", out.Request)
	}
}

func TestCOAZ_UnanchoredSubjectWarns(t *testing.T) {
	out := structured[coazOutput](t, callCOAZ(t, coazClient(), map[string]any{
		"params":  `{"name":"t","arguments":{"user":"bob"}}`,
		"token":   `{"sub":"alice"}`,
		"mapping": `{"evaluation":{"subject":{"id":"$params.arguments.user"},"action":{"name":"a"},"resource":{"type":"r","id":"1"}}}`,
	}))
	if len(out.Warnings) == 0 {
		t.Fatal("a subject.id taken from the caller's arguments raised no warning")
	}
}

func TestCOAZ_SubjectClaimMustBeAString(t *testing.T) {
	requireToolError(t, callCOAZ(t, coazClient(), map[string]any{
		"params": coazGetCustomerParams, "token": `{"sub":42}`, "input_schema": coazGetCustomerSchema,
	}), "COAZ mapping error")
}

func TestCOAZ_PerEntrySubjectIsRejected(t *testing.T) {
	mapping := `{"evaluations":{"evaluations":[{"subject":{"type":"identity","id":"mallory"},` +
		`"action":{"name":"read"},"resource":{"type":"r","id":"1"}}]}}`
	requireToolError(t, callCOAZ(t, coazClient(), map[string]any{
		"params": coazCopyObjectParams, "token": coazToken, "mapping": mapping,
	}), "only the top-level subject")
}

// --- mapping errors -----------------------------------------------------------

func TestCOAZ_MappingErrors(t *testing.T) {
	cases := map[string]struct{ mapping, want string }{
		"two envelopes": {
			`{"evaluation":{},"evaluations":{}}`, "exactly one member"},
		"unknown envelope": {
			`{"decide":{}}`, "unknown envelope"},
		"missing key": {
			`{"evaluation":{"action":{"name":"a"},"resource":{"type":"r","id":"$params.arguments.region"}}}`,
			"no such key"},
		"bad CEL": {
			`{"evaluation":{"action":{"name":"a"},"resource":{"type":"r","id":"$params.("}}}`,
			"does not compile"},
		"required member absent": {
			`{"evaluation":{"action":{"name":"a"},"resource":"$params.?nothing"}}`,
			"resource is required"},
		"non-string id": {
			`{"evaluation":{"action":{"name":"a"},"resource":{"type":"r","id":"$1 + 1"}}}`,
			"must be a string"},
		"empty evaluations": {
			`{"evaluations":{"evaluations":[]}}`, "non-empty"},
		"for_each": {
			`{"evaluations":{"evaluations":[{"for_each":"$[params.arguments.id]","action":{"name":"a"},"resource":{"type":"r","id":"1"}}]}}`,
			"does not permit"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			msg := requireToolError(t, callCOAZ(t, coazClient(), map[string]any{
				"params": coazGetCustomerParams, "token": coazToken, "mapping": tc.mapping,
			}), tc.want)
			if !strings.Contains(msg, "COAZ mapping error") {
				t.Fatalf("not reported as a mapping error: %s", msg)
			}
		})
	}
}

func TestCOAZ_DollarEscape(t *testing.T) {
	out := structured[coazOutput](t, callCOAZ(t, coazClient(), map[string]any{
		"params":  coazGetCustomerParams,
		"token":   coazToken,
		"mapping": `{"evaluation":{"action":{"name":"$$50"},"resource":{"type":"r","id":"1"}}}`,
	}))
	if !strings.Contains(string(out.Request), `"name":"$50"`) {
		t.Fatalf("$$ was not read as a literal $: %s", out.Request)
	}
}

func TestCOAZ_DeclaredMappingOnlyForToolsCall(t *testing.T) {
	requireToolError(t, callCOAZ(t, coazClient(), map[string]any{
		"method": "resources/read", "params": `{"uri":"file:///x"}`, "token": coazToken,
		"mapping": `{"evaluation":{"action":{"name":"a"},"resource":{"type":"r","id":"1"}}}`,
	}), "only to tools/call")
}

func TestCOAZ_ExpressionCostIsBounded(t *testing.T) {
	list := make([]int, 600)
	params, _ := json.Marshal(map[string]any{"name": "t", "arguments": map[string]any{"l": list}})
	requireToolError(t, callCOAZ(t, coazClient(), map[string]any{
		"params": string(params), "token": `{"sub":"alice"}`,
		"mapping": `{"evaluation":{"action":{"name":"a"},"resource":{"type":"r",` +
			`"id":"$string(params.arguments.l.map(x, params.arguments.l.map(y, x + y)).size())"}}}`,
	}), "cost limit")
}

func TestCOAZ_BadArguments(t *testing.T) {
	requireToolError(t, callCOAZ(t, coazClient(), map[string]any{}), `"token"`)
	requireToolError(t, callCOAZ(t, coazClient(), map[string]any{
		"token": coazToken, "mapping": "{}", "input_schema": "{}",
	}), "not both")
	requireToolError(t, callCOAZ(t, coazClient(), map[string]any{
		"token": coazToken, "subject_claim": "a.b",
	}), "subject_claim")
}

// --- evaluate -------------------------------------------------------------------

func TestCOAZ_EvaluateSendsTheMappedRequest(t *testing.T) {
	pdp, got := decisionPDP(t, true)
	_, client := clientFor(pdp.URL, pathEvaluation)

	out := structured[coazOutput](t, callCOAZ(t, client, map[string]any{
		"params": coazGetCustomerParams, "token": coazToken, "input_schema": coazGetCustomerSchema,
		"evaluate": true,
	}))
	if out.Decision == nil || !*out.Decision {
		t.Fatalf("decision = %v, want true", out.Decision)
	}
	if got.Path != pathEvaluation {
		t.Fatalf("PDP path = %s, want %s", got.Path, pathEvaluation)
	}
	requireJSONEqual(t, got.Body, string(out.Request))
}

func TestCOAZ_EvaluateDeny(t *testing.T) {
	pdp, _ := decisionPDP(t, false)
	_, client := clientFor(pdp.URL, pathEvaluation)

	out := structured[coazOutput](t, callCOAZ(t, client, map[string]any{
		"params": coazGetCustomerParams, "token": coazToken, "input_schema": coazGetCustomerSchema,
		"evaluate": true,
	}))
	if out.Decision == nil || *out.Decision {
		t.Fatalf("decision = %v, want false", out.Decision)
	}
}

// §Mapping Envelopes: allowed only if every decision is a permit.
func TestCOAZ_EvaluateManyNeedsEveryPermit(t *testing.T) {
	for name, tc := range map[string]struct {
		decisions []bool
		want      bool
	}{
		"all permit": {[]bool{true, true}, true},
		"one deny":   {[]bool{true, false}, false},
	} {
		t.Run(name, func(t *testing.T) {
			evals := []map[string]any{}
			for _, d := range tc.decisions {
				evals = append(evals, map[string]any{"decision": d})
			}
			pdp, got := jsonPDP(t, map[string]any{"evaluations": evals})
			_, client := clientFor(pdp.URL, pathEvaluation)
			out := structured[coazOutput](t, callCOAZ(t, client, map[string]any{
				"params": coazCopyObjectParams, "token": coazToken, "mapping": coazCopyObjectMapping,
				"evaluate": true, "pdp_url": pdp.URL + pathEvaluations,
			}))
			if out.Decision == nil || *out.Decision != tc.want {
				t.Fatalf("decision = %v, want %v", out.Decision, tc.want)
			}
			if got.Path != pathEvaluations {
				t.Fatalf("PDP path = %s, want %s", got.Path, pathEvaluations)
			}
		})
	}
}

func TestCOAZ_EvaluateManyShortResponseIsAnError(t *testing.T) {
	pdp, _ := jsonPDP(t, map[string]any{"evaluations": []map[string]any{{"decision": true}}})
	_, client := clientFor(pdp.URL, pathEvaluation)
	requireToolError(t, callCOAZ(t, client, map[string]any{
		"params": coazCopyObjectParams, "token": coazToken, "mapping": coazCopyObjectMapping,
		"evaluate": true, "pdp_url": pdp.URL + pathEvaluations,
	}), "needs every one")
}

// Expressions can make the request larger than any one argument.
func TestCOAZ_MappedRequestIsBounded(t *testing.T) {
	cfg := testConfig()
	cfg.MaxArgBytes = 400
	id := strings.Repeat("x", 100)
	mapping := `{"evaluation":{"subject":{"type":"identity","id":"$token.sub"},"action":{"name":"get"},` +
		`"resource":{"type":"doc","id":"$params.arguments.id + params.arguments.id + params.arguments.id + params.arguments.id + params.arguments.id"}}}`
	requireToolError(t, callCOAZ(t, newPDPClient(cfg), map[string]any{
		"params": `{"name":"get","arguments":{"id":"` + id + `"}}`, "token": coazToken, "mapping": mapping,
	}), "more than MCP_MAX_ARG_BYTES")
}

func TestCOAZ_MappingErrorIsBounded(t *testing.T) {
	expr := "$" + strings.Repeat("a.", 5000) + "("
	mapping := `{"evaluation":{"subject":{"type":"identity","id":"$token.sub"},"action":{"name":"get"},` +
		`"resource":{"type":"doc","id":"` + expr + `"}}}`
	res := callCOAZ(t, coazClient(), map[string]any{
		"params": `{"name":"get","arguments":{}}`, "token": coazToken, "mapping": mapping,
	})
	requireToolError(t, res, "COAZ mapping error")
	if n := len(res.Content[0].(mcp.TextContent).Text); n > 2*maxCOAZErrorLen {
		t.Fatalf("error text is %d bytes", n)
	}
}

func TestCOAZ_InexactIntegerIsRejected(t *testing.T) {
	requireToolError(t, callCOAZ(t, coazClient(), map[string]any{
		"params": `{"name":"get_customer","arguments":{"id":9007199254740993}}`, "token": coazToken,
		"input_schema": coazGetCustomerSchema,
	}), "beyond 2^53")
	requireToolError(t, callCOAZ(t, coazClient(), map[string]any{
		"params": coazGetCustomerParams, "token": `{"sub":"alice","n":-9007199254740993}`,
		"input_schema": coazGetCustomerSchema,
	}), "beyond 2^53")
}

func TestCOAZ_LongMethodIsRejected(t *testing.T) {
	for _, arg := range []string{"method", "subject_claim"} {
		requireToolError(t, callCOAZ(t, coazClient(), map[string]any{
			arg: strings.Repeat("m", maxCOAZNameLen+1), "token": coazToken,
		}), "over the 256 byte limit")
	}
}

func TestCOAZ_MappingEvaluationHasADeadline(t *testing.T) {
	cfg := testConfig()
	cfg.RegoTimeout = time.Nanosecond
	requireToolError(t, callCOAZ(t, newPDPClient(cfg), map[string]any{
		"params": coazGetCustomerParams, "token": coazToken, "input_schema": coazGetCustomerSchema,
	}), "")
}

// A mapping with deny_on_first_deny gets a short list ending in a deny.
func TestCOAZ_EvaluateManyShortResponseEndingInDenyIsADeny(t *testing.T) {
	mapping := strings.Replace(coazCopyObjectMapping, `"evaluations":[`,
		`"options":{"evaluations_semantic":"deny_on_first_deny"},"evaluations":[`, 1)
	pdp, _ := jsonPDP(t, map[string]any{"evaluations": []map[string]any{{"decision": false}}})
	_, client := clientFor(pdp.URL, pathEvaluation)
	out := structured[coazOutput](t, callCOAZ(t, client, map[string]any{
		"params": coazCopyObjectParams, "token": coazToken, "mapping": mapping,
		"evaluate": true, "pdp_url": pdp.URL + pathEvaluations,
	}))
	if out.Decision == nil || *out.Decision || out.DecidedBy != "pdp" {
		t.Fatalf("decision = %v by %q, want false by pdp", out.Decision, out.DecidedBy)
	}
	if len(out.Decisions) != 1 || out.Decisions[0].Index != 0 || !out.Truncated {
		t.Fatalf("decisions = %+v truncated = %v, want one at index 0, truncated", out.Decisions, out.Truncated)
	}
}

// Without an early-exit semantic, a short list is a failure, even one ending in a deny.
func TestCOAZ_EvaluateManyShortResponseWithoutEarlyExitIsAnError(t *testing.T) {
	pdp, _ := jsonPDP(t, map[string]any{"evaluations": []map[string]any{{"decision": false}}})
	_, client := clientFor(pdp.URL, pathEvaluation)
	requireToolError(t, callCOAZ(t, client, map[string]any{
		"params": coazCopyObjectParams, "token": coazToken, "mapping": coazCopyObjectMapping,
		"evaluate": true, "pdp_url": pdp.URL + pathEvaluations,
	}), "needs every one")
}

// List literals share references, so a cheap expression can stand for a large document.
func TestCOAZ_ExpressionOutputIsBounded(t *testing.T) {
	cfg := testConfig()
	cfg.MaxArgBytes = 4096
	list := "$[" + strings.TrimSuffix(strings.Repeat("params, ", 200), ", ") + "]"
	mapping := `{"evaluation":{"subject":{"type":"identity","id":"$token.sub"},"action":{"name":"get"},` +
		`"resource":{"type":"doc","id":"x","properties":{"copies":"` + list + `"}}}}`
	requireToolError(t, callCOAZ(t, newPDPClient(cfg), map[string]any{
		"params": `{"name":"get","arguments":{"id":"` + strings.Repeat("x", 1000) + `"}}`, "token": coazToken, "mapping": mapping,
	}), "more than MCP_MAX_ARG_BYTES")
}

func TestCOAZ_EvaluateManyMissingEvaluationsIsAnError(t *testing.T) {
	pdp, _ := jsonPDP(t, map[string]any{})
	_, client := clientFor(pdp.URL, pathEvaluation)
	requireToolError(t, callCOAZ(t, client, map[string]any{
		"params": coazCopyObjectParams, "token": coazToken, "mapping": coazCopyObjectMapping,
		"evaluate": true, "pdp_url": pdp.URL + pathEvaluations,
	}), "no `evaluations` member")
}

func TestCOAZ_EvaluateManyLongResponseIsAnError(t *testing.T) {
	evals := []map[string]any{{"decision": true}, {"decision": true}, {"decision": true}}
	pdp, _ := jsonPDP(t, map[string]any{"evaluations": evals})
	_, client := clientFor(pdp.URL, pathEvaluation)
	requireToolError(t, callCOAZ(t, client, map[string]any{
		"params": coazCopyObjectParams, "token": coazToken, "mapping": coazCopyObjectMapping,
		"evaluate": true, "pdp_url": pdp.URL + pathEvaluations,
	}), "3 decisions for 2")
}

func TestCOAZ_EvaluatePDPFailureIsAnErrorNotADeny(t *testing.T) {
	pdp, _ := rawPDP(t, http.StatusInternalServerError, `{}`)
	_, client := clientFor(pdp.URL, pathEvaluation)
	requireToolError(t, callCOAZ(t, client, map[string]any{
		"params": coazGetCustomerParams, "token": coazToken, "input_schema": coazGetCustomerSchema,
		"evaluate": true,
	}), "")
}
