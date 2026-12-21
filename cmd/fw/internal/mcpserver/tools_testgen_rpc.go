package mcpserver

import (
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"strings"
)

// mockPlan is the outcome of planning one recorded rpc_response step: either
// a registration line or the reason the step cannot be replayed.
type mockPlan struct {
	line   string
	proc   string
	call   string
	reason string
}

// planRPCMock turns a recorded rpc_response step into a typed testkit mock
// registration. The step names the procedure variable in Meta["proc"] (a Go
// expression of type *rpc.QueryDef or *parallel.TaskDef visible to the test
// package), the kind in Meta["kind"] ("query", the default, or "task") and the
// recorded payload as JSON in Value. The payload is decoded into the
// procedure's output type when the generated test runs, because the generator
// cannot see that type; Meta["outType"] lets it reject a payload that
// obviously does not fit.
func (g *testGen) planRPCMock(st replayStep) mockPlan {
	fail := func(format string, a ...any) mockPlan {
		return mockPlan{reason: fmt.Sprintf("step %d rpc_response %s: ", st.Seq, st.Target) + fmt.Sprintf(format, a...)}
	}
	proc := strings.TrimSpace(st.Meta["proc"])
	if proc == "" {
		return fail("no Meta proc names the procedure variable to mock")
	}
	if _, err := parser.ParseExpr(proc); err != nil {
		return fail("Meta proc %q is not a Go expression", proc)
	}
	if st.Value == "" || !json.Valid([]byte(st.Value)) {
		return fail("recorded payload is not valid JSON")
	}
	if reason := payloadFitsType(st.Value, st.Meta["outType"]); reason != "" {
		return fail("recorded payload cannot be decoded into %s: %s", st.Meta["outType"], reason)
	}
	switch kind := strings.TrimSpace(st.Meta["kind"]); kind {
	case "", "query":
		g.needsQueryMock = true
		if st.Meta["deferred"] == "true" {
			call := strings.TrimSpace(st.Meta["call"])
			if !validGoIdent(call) {
				return fail("deferred query needs a valid Meta call identifier")
			}
			return mockPlan{proc: proc, call: call, line: fmt.Sprintf("%s := testkit.DeferredQuery(env, %s)", call, proc)}
		}
		return mockPlan{proc: proc, line: fmt.Sprintf("mockQueryJSON(t, env, %s, %q)", proc, st.Value)}
	case "task":
		g.needsTaskMock = true
		return mockPlan{proc: proc, line: fmt.Sprintf("mockTaskJSON(t, env, %s, %q)", proc, st.Value)}
	default:
		return fail("procedure kind %q has no testkit mock (only query and task)", kind)
	}
}

func validGoIdent(s string) bool {
	return token.IsIdentifier(s)
}

// payloadFitsType reports why raw cannot decode into the Go type named by
// outType, or "" when it can or the type is not one the generator can judge.
func payloadFitsType(raw, outType string) string {
	var dst any
	switch t := strings.TrimSpace(outType); {
	case t == "string":
		dst = new(string)
	case t == "bool":
		dst = new(bool)
	case t == "int", t == "int32", t == "int64", t == "uint", t == "uint32", t == "uint64":
		dst = new(int64)
	case t == "float32", t == "float64":
		dst = new(float64)
	case strings.HasPrefix(t, "[]"):
		dst = new([]json.RawMessage)
	case strings.HasPrefix(t, "map["):
		dst = new(map[string]json.RawMessage)
	default:
		return ""
	}
	if err := json.Unmarshal([]byte(raw), dst); err != nil {
		return err.Error()
	}
	return ""
}

// mockHelpers returns the generic helpers the planned mock calls need.
func (g *testGen) mockHelpers() string {
	var b strings.Builder
	decode := `	var out Out
	dec := json.NewDecoder(strings.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		t.Errorf("recorded %s response does not decode: %%v", err)
		return out, err
	}
	return out, nil
`
	if g.needsQueryMock {
		b.WriteString("// resolveQueryJSON resolves a deferred query with its recorded response.\n")
		b.WriteString("func resolveQueryJSON[In, Out any](t *testing.T, call *testkit.DeferredCall[In, Out], payload string) {\n\tt.Helper()\n\tvar out Out\n\tdec := json.NewDecoder(strings.NewReader(payload))\n\tdec.DisallowUnknownFields()\n\tif err := dec.Decode(&out); err != nil {\n\t\tt.Fatalf(\"recorded query response does not decode: %v\", err)\n\t}\n\tcall.Resolve(out)\n}\n\n")
		b.WriteString("// mockQueryJSON mocks proc with a recorded JSON response decoded into its output type.\n")
		b.WriteString("func mockQueryJSON[In, Out any](t *testing.T, env *testkit.Env, proc *rpc.QueryDef[In, Out], payload string) {\n\tt.Helper()\n")
		b.WriteString("\ttestkit.MockQuery(env, proc, func(context.Context, In) (Out, error) {\n")
		b.WriteString(indentBlock(fmt.Sprintf(decode, "query"), "\t"))
		b.WriteString("\t})\n}\n\n")
	}
	if g.needsTaskMock {
		b.WriteString("// mockTaskJSON mocks task with a recorded JSON response decoded into its output type.\n")
		b.WriteString("func mockTaskJSON[In, Out any](t *testing.T, env *testkit.Env, task *parallel.TaskDef[In, Out], payload string) {\n\tt.Helper()\n")
		b.WriteString("\ttestkit.MockTask(env, task, func(context.Context, In) (Out, error) {\n")
		b.WriteString(indentBlock(fmt.Sprintf(decode, "task"), "\t"))
		b.WriteString("\t})\n}\n\n")
	}
	return b.String()
}

func indentBlock(s, prefix string) string {
	lines := strings.SplitAfter(s, "\n")
	var b strings.Builder
	for _, l := range lines {
		if l != "" {
			b.WriteString(prefix + l)
		}
	}
	return b.String()
}
