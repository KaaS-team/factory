package mcp_test

import (
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolRegistry: the server lists exactly the registered tools, so a registration whose add
// func names a different tool, or adds none, fails here.
func TestToolRegistry(t *testing.T) {
	cs := connect(t, newFake(), factorymcp.Handlers{})
	var listed []string
	for tool, err := range cs.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		listed = append(listed, tool.Name)
	}
	sort.Strings(listed)
	if want := factorymcp.ToolNames(); !slices.Equal(listed, want) {
		t.Errorf("server lists %v, registry has %v", listed, want)
	}
	reg := slices.Clone(toolNames)
	sort.Strings(reg)
	if !slices.Equal(reg, factorymcp.ToolNames()) {
		t.Errorf("toolNames in this test is %v, registry has %v", reg, factorymcp.ToolNames())
	}
}

// TestOneFilePerTool: each tool registers from its own tool_<name>.go, so parallel work adds a
// file and never edits a shared table.
func TestOneFilePerTool(t *testing.T) {
	for _, n := range factorymcp.ToolNames() {
		src, err := os.ReadFile(filepath.Join(".", "tool_"+n+".go"))
		if err != nil {
			t.Errorf("tool %s: %v", n, err)
			continue
		}
		if !strings.Contains(string(src), `registerTool("`+n+`"`) {
			t.Errorf("tool_%s.go does not register %s", n, n)
		}
	}
}

// TestEveryToolHasATest: each registered tool has tool_<name>_test.go declaring TestTool<Name>, and
// that test names the tool in a string literal, so it calls the tool. A tool added without its own
// test, or a test whose tool was removed, fails here.
func TestEveryToolHasATest(t *testing.T) {
	registered := map[string]bool{}
	for _, n := range factorymcp.ToolNames() {
		registered[n] = true
		file := "tool_" + n + "_test.go"
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Errorf("tool %s has no test: %v", n, err)
			continue
		}
		fn := testFunc(f, "TestTool"+camel(n))
		if fn == nil {
			t.Errorf("tool %s: %s does not declare TestTool%s", n, file, camel(n))
			continue
		}
		if !namesString(fn.Body, n) {
			t.Errorf("tool %s: TestTool%s never names %q, so it does not call the tool", n, camel(n), n)
		}
	}
	files, err := filepath.Glob("tool_*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if n := strings.TrimSuffix(strings.TrimPrefix(f, "tool_"), "_test.go"); !registered[n] {
			t.Errorf("%s tests %q, which is not a registered tool", f, n)
		}
	}
}

func testFunc(f *ast.File, name string) *ast.FuncDecl {
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == name {
			return fn
		}
	}
	return nil
}

func namesString(body ast.Node, s string) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if v, err := strconv.Unquote(lit.Value); err == nil && v == s {
				found = true
			}
		}
		return !found
	})
	return found
}

// camel turns approve_plan into ApprovePlan.
func camel(s string) string {
	parts := strings.Split(s, "_")
	for i, p := range parts {
		if p != "" {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, "")
}

// errOperator carries operator detail that no tool result may show.
var errOperator = errors.New("dial tcp 10.0.0.5:5432 (/home/op/x.go:42) goroutine 1 panic")

// callTool calls one tool and fails the test on a protocol error; a tool error is returned.
func callTool(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) *sdk.CallToolResult {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	r, err := cs.CallTool(t.Context(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error %v", name, err)
	}
	return r
}

// mustOK fails unless r succeeded and returns its structured result as JSON with sorted keys.
func mustOK(t *testing.T, name string, r *sdk.CallToolResult) string {
	t.Helper()
	if r.IsError {
		t.Fatalf("%s: tool error %s", name, text(t, r))
	}
	b, err := json.Marshal(r.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// mustToolErr fails unless r is a tool error naming the tool, containing want and no operator detail.
func mustToolErr(t *testing.T, name string, r *sdk.CallToolResult, want string) {
	t.Helper()
	got := text(t, r)
	if !r.IsError {
		t.Fatalf("%s: want tool error, got %s", name, got)
	}
	if !strings.Contains(got, name) || !strings.Contains(got, want) {
		t.Errorf("%s: error %q does not name the tool or say %q", name, got, want)
	}
	if m := operatorDetail.FindString(got); m != "" {
		t.Errorf("%s: error leaks %q", name, m)
	}
}

// checkTextTool covers a Handlers-backed tool: missing handler, answer and failure.
func checkTextTool(t *testing.T, name string, args map[string]any, with func(answer string, err error) factorymcp.Handlers) {
	t.Helper()
	mustToolErr(t, name, callTool(t, connect(t, newFake(), factorymcp.Handlers{}), name, args), "not available in this build")
	if got := mustOK(t, name, callTool(t, connect(t, newFake(), with("answer-42", nil)), name, args)); !strings.Contains(got, "answer-42") {
		t.Errorf("%s: output %q lacks the handler's answer", name, got)
	}
	mustToolErr(t, name, callTool(t, connect(t, newFake(), with("", errOperator)), name, args), "failed")
}

// checkTicketAct covers dispatch, cancel and retry: one Control write, an OK naming the tool,
// a safe error and refusal in read-only mode.
func checkTicketAct(t *testing.T, name, wantCall string) {
	t.Helper()
	f := newFake()
	got := mustOK(t, name, callTool(t, connect(t, f, factorymcp.Handlers{}), name, map[string]any{"ticket": "7"}))
	if want := `{"done":"` + name + `","ticket":"7"}`; got != want {
		t.Errorf("%s = %s, want %s", name, got, want)
	}
	if c := f.Calls(); len(c) != 1 || c[0] != wantCall {
		t.Errorf("%s: control calls %v, want [%s]", name, c, wantCall)
	}
	mustToolErr(t, name, callTool(t, connect(t, &spy{Control: newFake(), failWith: errOperator}, factorymcp.Handlers{}), name, map[string]any{"ticket": "7"}), "failed")
	checkReadOnly(t, name, true, map[string]any{"ticket": "7"})
}

// checkReadOnly asserts that --read-only hides a write tool and keeps a read tool.
func checkReadOnly(t *testing.T, name string, write bool, args map[string]any) {
	t.Helper()
	f := newFake()
	cs := connect(t, f, factorymcp.Handlers{ReadOnly: true})
	listed := false
	for tool, err := range cs.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		listed = listed || tool.Name == name
	}
	if listed == write {
		t.Errorf("%s: listed=%v in read-only mode, write=%v", name, listed, write)
	}
	if !write {
		return
	}
	if r, err := cs.CallTool(t.Context(), &sdk.CallToolParams{Name: name, Arguments: args}); err == nil && !r.IsError {
		t.Errorf("%s: read-only mode ran a write tool", name)
	}
	if c := f.Calls(); len(c) != 0 {
		t.Errorf("%s: read-only mode reached Control: %v", name, c)
	}
}
