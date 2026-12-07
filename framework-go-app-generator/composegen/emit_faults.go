package composegen

import (
	"fmt"
	"go/format"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-projectmodel"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/errorcode"
)

// FaultsFile is the generated fault wrapper of a container that serves web-exposed Managers, beside
// null.gen.go. A web scenario's failNext (Plan 3 Task 3.5) is registered on the scenario host
// serving the arrange endpoint; this wrapper asks that host, before each Manager operation, whether
// the operation was told to fail, and answers it with the Manager error kind of the registered code.
const FaultsFile = "faults.gen.go"

// emitFaults renders FaultsFile for r's web-exposed Managers: a fault wrapper per Manager and
// applyFaults, which RunGenerated calls once, right before applyNullOps, so the null wrapper stays
// outermost.
func emitFaults(m *projectmodel.Model, r *resolved) ([]byte, error) {
	g := &scenarioGen{m: m, r: r, imp: newImportSet(), byKey: map[string]scenarioComp{}}
	for _, mc := range r.webMgrs {
		c := m.Contracts[mc.key]
		if c == nil || c.Doc == nil {
			return nil, fmt.Errorf("composegen: fault wrapper: manager %q has no contract document to wrap", mc.key)
		}
		g.imp.add(mc.importPath, importAliasFor(mc.importPath, mc.alias))
		comp := scenarioComp{key: mc.key, iface: mc.iface, alias: mc.alias, importPath: mc.importPath, contract: c}
		if err := g.emitFault(comp, "fwm.Context", "faultError"); err != nil {
			return nil, err
		}
	}
	for _, p := range []string{"encoding/json", "fmt", "net/http", "net/url", "time"} {
		g.imp.add(p, "")
	}
	g.imp.add(pathFwManager, "fwm")
	var b strings.Builder
	b.WriteString(genHeader)
	b.WriteString("\npackage " + r.pkgName + "\n\n")
	b.WriteString("// The fault wrapper of web scenarios (Plan 3 Task 3.5): with a scenario host's address configured,\n")
	b.WriteString("// the web-exposed Managers fail the operations a scenario registered with failNext, over every\n")
	b.WriteString("// transport at once. A test instrument: the local profile only.\n\n")
	b.WriteString(g.imp.render())
	b.WriteString(faultsSource)
	kinds, err := errorKindsSource(m)
	if err != nil {
		return nil, err
	}
	b.WriteString(kinds)
	b.WriteString(g.body.String())
	b.WriteString(applyFaultsSource(r))
	src, err := format.Source([]byte(b.String()))
	if err != nil {
		return nil, wrapFormatErr(err, b.String())
	}
	return src, nil
}

// emitFault renders the fault<Iface> wrapper of one component: every operation that can return an
// error asks the host first and answers a registered fault with errFn(code); the rest pass through.
// ctxType is the layer's call Context (fwm.Context, fwra.Context).
func (g *scenarioGen) emitFault(comp scenarioComp, ctxType, errFn string) error {
	iface, typ := comp.iface, comp.alias+"."+comp.iface
	fmt.Fprintf(&g.body, "// fault%s wraps a %s, failing the operations the scenario host was told to.\n", iface, iface)
	fmt.Fprintf(&g.body, "type fault%s struct {\n\tinner %s\n\ttake  func(component, op string) (string, bool)\n}\n\n", iface, typ)
	for _, op := range comp.contract.Doc.Interface.Operations {
		if err := g.emitFaultMethod(comp, op, ctxType, errFn); err != nil {
			return err
		}
	}
	return nil
}

// emitFaultMethod renders one wrapper method.
func (g *scenarioGen) emitFaultMethod(comp scenarioComp, op projectmodel.Operation, ctxType, errFn string) error {
	params := []string{"rc " + ctxType}
	args := []string{"rc"}
	for i, p := range op.Params {
		if err := g.checkExported(comp, op, p.Schema); err != nil {
			return err
		}
		name := "p" + strconv.Itoa(i)
		params = append(params, name+" "+scenarioGoType(p.Schema, p.Pointer, comp.alias))
		args = append(args, name)
		g.addSchemaImports(p.Schema)
	}
	if err := g.checkExported(comp, op, op.Result); err != nil {
		return err
	}
	g.addSchemaImports(op.Result)
	ret, _ := nullResults(op, comp.alias)
	call := "f.inner." + op.Name + "(" + strings.Join(args, ", ") + ")"
	fmt.Fprintf(&g.body, "func (f fault%s) %s(%s)%s {\n", comp.iface, op.Name, strings.Join(params, ", "), ret)
	switch {
	case op.Error && op.Result != nil:
		t := scenarioGoType(op.Result, false, comp.alias)
		fmt.Fprintf(&g.body, "\tif code, ok := f.take(%q, %q); ok {\n\t\tvar zero %s\n\t\treturn zero, %s(%q, code)\n\t}\n", comp.key, op.Name, t, errFn, comp.key)
		fmt.Fprintf(&g.body, "\treturn %s\n}\n\n", call)
	case op.Error:
		fmt.Fprintf(&g.body, "\tif code, ok := f.take(%q, %q); ok {\n\t\treturn %s(%q, code)\n\t}\n", comp.key, op.Name, errFn, comp.key)
		fmt.Fprintf(&g.body, "\treturn %s\n}\n\n", call)
	case ret == "":
		fmt.Fprintf(&g.body, "\t%s\n}\n\n", call)
	default:
		fmt.Fprintf(&g.body, "\treturn %s\n}\n\n", call)
	}
	return nil
}

// applyFaultsSource renders applyFaults(profile, url, managers): the bundle unchanged when no scenario
// host address is configured; an error under any profile but local; otherwise each Manager in its fault
// wrapper.
func applyFaultsSource(r *resolved) string {
	var b strings.Builder
	b.WriteString("// applyFaults wraps each web-exposed Manager in its fault wrapper when url, the scenario host's\n")
	b.WriteString("// address, is set. Unset, it returns managers unchanged under every profile; set under any profile\n")
	b.WriteString("// but " + localProfile + ", it refuses, so a deployed binary cannot be told to take faults from a test host.\n")
	b.WriteString("func applyFaults(profile, url string, managers WebManagers) (WebManagers, error) {\n")
	b.WriteString("\tif url == \"\" {\n\t\treturn managers, nil\n\t}\n")
	fmt.Fprintf(&b, "\tif profile != %q {\n", localProfile)
	fmt.Fprintf(&b, "\t\treturn managers, fmt.Errorf(\"a scenario host address is set under profile %%q: fault injection is a %s-profile test instrument, so the process refuses to start\", profile)\n\t}\n", localProfile)
	b.WriteString("\ttake := faultTaker(url)\n")
	b.WriteString("\t// A Null wrapper (outermost) takes the fault armed on the call it nulls: see nullTake.\n")
	b.WriteString("\tnullTake = func(component, op string) { _, _ = take(component, op) }\n")
	for _, mc := range r.webMgrs {
		fmt.Fprintf(&b, "\tmanagers.%s = fault%s{inner: managers.%s, take: take}\n", mc.iface, mc.iface, mc.iface)
	}
	b.WriteString("\treturn managers, nil\n}\n")
	return b.String()
}

var faultsSource = faultTakerSource + managerFaultSource

const faultTakerSource = `// faultTimeout bounds one question to the scenario host.
const faultTimeout = 2 * time.Second

// faultTaker asks the scenario host at url whether the next call of (component, op) was told to
// fail: GET <url>/faults/take answers 200 {"errorCode"} for a registered fault (consumed by the
// asking) and 204 for none. A host that cannot be asked fails the call (code "scenariohost
// unreachable") instead of letting a scenario run on as if its fault had not been registered.
func faultTaker(base string) func(component, op string) (string, bool) {
	client := &http.Client{Timeout: faultTimeout}
	return func(component, op string) (string, bool) {
		q := url.Values{"component": {component}, "op": {op}}
		res, err := client.Get(base + "/faults/take?" + q.Encode())
		if err != nil {
			return "scenariohost unreachable: " + err.Error(), true
		}
		defer func() { _ = res.Body.Close() }()
		switch res.StatusCode {
		case http.StatusNoContent:
			return "", false
		case http.StatusOK:
			var body struct {
				ErrorCode string ` + "`json:\"errorCode\"`" + `
			}
			if err := json.NewDecoder(res.Body).Decode(&body); err != nil || body.ErrorCode == "" {
				return "scenariohost answered a fault with no error code", true
			}
			return body.ErrorCode, true
		}
		return fmt.Sprintf("scenariohost answered %d", res.StatusCode), true
	}
}

`

// managerFaultSource is the Manager fault helpers: faultKinds, rendered from errorcode (the one table of
// Manager error kind and wire code httpgen's handlers and testgen's REST dialect read too), and
// faultError.
var managerFaultSource = faultKindsSource() + managerFaultErrorSource

// faultKindsSource is the generated faultKinds: each Manager error kind by its own name and by the wire
// code a generated handler answers it with.
func faultKindsSource() string {
	var b strings.Builder
	b.WriteString("// faultKinds is the Manager error kind of each error code a plan may name: the kind's own name or the\n")
	b.WriteString("// wire code a generated handler answers it with. A code of no kind is an infrastructure failure.\n")
	b.WriteString("var faultKinds = map[string]fwm.Kind{\n")
	for _, k := range errorcode.Kinds() {
		fmt.Fprintf(&b, "\t%q: fwm.%s,\n\t%q: fwm.%s,\n", k.Name, k.Name, k.Wire, k.Name)
	}
	b.WriteString("}\n\n")
	return b.String()
}

const managerFaultErrorSource = `// faultError is the error an operation of component told to fail with code answers with: the kind
// the component's contract maps the code to (its errorKinds), else the kind the code names, so the
// failure reaches a caller as the component's own would. Its detail names the code, so the refusal a
// client sees says the failure was arranged.
func faultError(component, code string) error {
	name := code
	if mapped, ok := contractErrorKinds[component][code]; ok {
		name = mapped
	}
	kind, ok := faultKinds[name]
	if !ok {
		kind = fwm.Infrastructure
	}
	return fwm.New(kind, "scenario fault: "+code)
}

`

// errorKindsSource is the generated contractErrorKinds: per contract that declares an errorModel, by
// contract key, the platform kind each code of that model reaches the wire as (its errorKinds mapping,
// else the code itself, which CONTRACT-ERROR-KIND holds to be a kind of the contract's layer). The
// fault seams read it, so an arranged failure named by a contract's code is answered as that kind. A
// pointer that does not resolve is an error: the seam would answer the model's codes as outages.
func errorKindsSource(m *projectmodel.Model) (string, error) {
	var b strings.Builder
	b.WriteString("// contractErrorKinds is the platform error kind each code of a contract's error model reaches the\n")
	b.WriteString("// wire as, by contract key.\n")
	b.WriteString("var contractErrorKinds = map[string]map[string]string{\n")
	for _, key := range slices.Sorted(maps.Keys(m.Contracts)) {
		c := m.Contracts[key]
		if c == nil || c.ErrorModel == nil {
			continue
		}
		entries, err := errorKindEntries(c)
		if err != nil {
			return "", fmt.Errorf("composegen: contract %s: %w", key, err)
		}
		fmt.Fprintf(&b, "\t%q: {%s},\n", key, entries)
	}
	b.WriteString("}\n\n")
	return b.String(), nil
}

// errorKindEntries is c's row of contractErrorKinds: each code of its error model by its kind.
func errorKindEntries(c *projectmodel.Contract) (string, error) {
	codes, err := c.ErrorCodes()
	if err != nil {
		return "", err
	}
	entries := make([]string, len(codes))
	for i, code := range codes {
		kind, ok := c.ErrorKinds[code]
		if !ok {
			kind = code
		}
		entries[i] = fmt.Sprintf("%q: %q", code, kind)
	}
	return strings.Join(entries, ", "), nil
}
