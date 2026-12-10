package testgen

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// Setup calls on a machine client, and threading their results, wherever a test reaches the app over the
// wire (Task 6.10: the todomvc fixture's fills set up through each plan's own layer, so the acceptance
// plan's setup goes through the machine clients its Surface offers).

// An acceptance variant's Go test sets up through a machine client the way a machine client's own test
// does: it requests the Manager route the client's tool fronts, under the arrange prefix, as the
// principal the call names. A Go test never constructs a client.
func TestAcceptance_SetupThroughAMachineClientIsItsTool(t *testing.T) {
	out := acceptanceOutput(t, func(holes map[string]any) {
		holes[accGoVariant+"/setup"] = setupFill(setupCallFill("setup:todo-api.ListAddTodo", "team-agent",
			map[string]any{"owner": litFill("alice"), "wording": litFill("Walk dog"), "requestId": litFill("r1")},
			returnsFill(map[string]any{"outcome": "added"})))
	})
	src := string(out.Generated[accGoFile])
	requireContains(t, accGoVariant, goTestOf(t, src, accGoVariant),
		"setupArgs1 := `{\"owner\":\"alice\",\"wording\":\"Walk dog\",\"requestId\":\"r1\"}`",
		`aout, aerr = scenariohost.RESTClient(t, app, principal("team-agent"), setupRoutes).Call(h.Context(t), "todoApi.listAddTodo", setupArgs1)`,
	)
	flat := strings.Join(strings.Fields(src), " ") // gofmt aligns the table's values
	requireContains(t, "acceptance Go", flat, "var setupRoutes = map[string]scenariohost.Route{", `"todoApi.listAddTodo": {Verb: "POST"`)
	// The REST client's tool answers with the Manager's result as it is.
	requireAbsent(t, accGoVariant, goTestOf(t, src, accGoVariant), `map[string]any{"result": aout}`)
}

// An MCP client's tool answers with the Manager's result under "result" (its contract's shape), so a
// setup call made on the Manager route the tool fronts is put in that shape before it is asserted or a
// later argument reads it. A REST client's is not.
func TestArrange_McpToolSetupAnswersInTheToolsShape(t *testing.T) {
	for _, c := range []struct {
		key, component, file string
		wrapped              bool
	}{
		{"todoMcpServer", "todo-mcp-server", "internal/client/todomcpserver/list/client_scenarios.gen_test.go", true},
		{"todoApi", "todo-api", "internal/client/web/list/client_scenarios.gen_test.go", false},
	} {
		t.Run(c.key, func(t *testing.T) {
			doc, form := todomvcFillDoc(t, c.key)
			setupOnFirstScenario(t, doc, form, c.key, c.component, "x")
			out := mustGenerate(t, doc)
			src, ok := out.Generated[c.file]
			if !ok {
				t.Fatalf("missing %s; have %v", c.file, keys(out.Generated))
			}
			const wrap = `aout = map[string]any{"result": aout}`
			if got := strings.Contains(string(src), wrap); got != c.wrapped {
				t.Errorf("%s setup wraps its answer = %v, want %v:\n%s", c.key, got, c.wrapped, src)
			}
		})
	}
}

// A browser spec keeps a setup call's result when a later call's argument reads it, and threads it in
// through the runtime's resultAt: the second setup call passes the first one's outcome.
func TestPlaywright_SetupResultIsThreaded(t *testing.T) {
	const key = "todoWebApp"
	doc, form := todomvcFillDoc(t, key)
	sf := form.Scenarios[0]
	opt, call := setupCallOn(t, form, "todo-api")
	inputs := map[string]any{}
	for name := range call.Inputs {
		inputs[string(name)] = litFill("x")
	}
	first := setupCallFill(string(opt), call.As, inputs, returnsFill(map[string]any{"outcome": "added"}))
	second := setupCallFill(string(opt), call.As, map[string]any{}, succeedsFill())
	for name := range call.Inputs {
		second["inputs"].(map[string]any)[string(name)] = refFill("setup1.result.outcome")
	}
	setHole(t, doc, key, string(sf.Setup.ID), setupFill(first, second))
	spec := string(mustGenerate(t, doc).Generated["uitests/generated/"+key+"/"+sf.ID+".spec.gen.ts"])
	requireContains(t, "spec", spec,
		"const setup1 = await arrange(testInfo, { kind: 'contractCall',",
		"as: 'w-team-member' }, true);",
		"resultAt(setup1, ['outcome'], 'setup 1')",
		"import { arrange, atRest, installLatency, resultAt, settled } from './runtime.gen';",
	)
	// Only a result some argument reads is kept.
	requireAbsent(t, "spec", spec, "const setup2 =")
}

// A browser spec keeps no result but a setup call's: an argument reading a step's result is a
// generation error naming what it reads, never a call made without it.
func TestTsCallArgs_StepResultIsRefused(t *testing.T) {
	sc := methodcheck.ServiceContract{}
	op := methodcheck.ContractOperation{Name: "Open", Params: []methodcheck.ContractParam{
		{Name: "owner", Schema: json.RawMessage(`{"type":"string"}`)},
		{Name: "id", Schema: json.RawMessage(`{"type":"string"}`)},
	}}
	path := []testplan.PathSeg{testplan.Member{Name: "todo"}, testplan.Member{Name: "id"}, testplan.Index{N: 0}}
	args, threaded, err := tsCallArgs(sc, op, []LoweredArg{
		ArgLiteral{Name: "owner", JSON: json.RawMessage(`"alice"`)},
		ArgRef{Name: "id", From: testplan.SetupResult{Index: 2}, Path: path},
	})
	if err != nil || !threaded || args != `{ ...{"owner":"alice"}, 'id': resultAt(setup2, ['todo', 'id', 0], 'setup 2') }` {
		t.Errorf("setup ref: args %s threaded %v err %v", args, threaded, err)
	}
	args, threaded, err = tsCallArgs(sc, op, []LoweredArg{ArgLiteral{Name: "owner", JSON: json.RawMessage(`"alice"`)}})
	if err != nil || threaded || args != `{"owner":"alice"}` {
		t.Errorf("literals only: args %s threaded %v err %v", args, threaded, err)
	}
	_, _, err = tsCallArgs(sc, op, []LoweredArg{ArgRef{Name: "id", From: testplan.StepResult{Seq: 1}, Path: path}})
	if err == nil || !strings.Contains(err.Error(), "reads the result of step 1") {
		t.Errorf("step ref: err %v, want a refusal naming step 1", err)
	}
}

// The runtime's resultAt walks a member and index path through a result, and fails naming what it read
// when the path leads nowhere. Run under node (type stripping); it needs npm, as TestRuntime_TypeChecks.
func TestRuntime_ResultAtWalksThePath(t *testing.T) {
	if _, err := exec.LookPath("npm"); err != nil {
		t.Fatal("npm is required: the runtime cannot be run without it")
	}
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("runtime.ts", tsRuntimeSource)
	write("package.json", `{"name":"runtime-resultat","private":true,"type":"module"}`)
	write("check.mjs", `import { resultAt } from './runtime.ts';
const from = { result: { todo: { id: 't-1' }, todos: [{ id: 'a' }, { id: 'b' }], zero: 0, no: false } };
let failed = 0;
const want = (path, value) => {
  const got = resultAt(from, path, 'setup 1');
  if (got !== value) { console.error(JSON.stringify(path) + ' = ' + JSON.stringify(got) + ', want ' + JSON.stringify(value)); failed++; }
};
want(['result', 'todo', 'id'], 't-1');
want(['result', 'todos', 1, 'id'], 'b');
want(['result', 'zero'], 0);
want(['result', 'no'], false);
for (const path of [['result', 'missing'], ['result', 'todos', 2], ['result', 'todo', 0], ['result', 'todos', 'id']]) {
  try {
    resultAt(from, path, 'setup 1');
    console.error(JSON.stringify(path) + ' did not fail');
    failed++;
  } catch (e) {
    if (!String(e.message).startsWith('setup 1: the result has no ')) { console.error('message: ' + e.message); failed++; }
  }
}
process.exit(failed === 0 ? 0 : 1);
`)
	install := exec.Command("npm", "install", "--no-audit", "--no-fund", "--prefer-offline", "--ignore-scripts", "@playwright/test@^1.50.0")
	install.Dir = dir
	if out, err := install.CombinedOutput(); err != nil {
		t.Fatalf("npm install: %v\n%s", err, out)
	}
	run := exec.Command("node", "--experimental-strip-types", "--no-warnings", "check.mjs")
	run.Dir = dir
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("resultAt: %v\n%s", err, out)
	}
}
