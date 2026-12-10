package modelgen

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// emitErrorConstructors writes, for a contract that names its error model (errorModel) and has an
// operation that can fail, the code-carrying error of each declared code: <Iface><Code>Error(detail),
// the layer's error of the kind the code reaches a caller as (errorKinds, else the kind the code
// names), its detail leading with the code; and <Iface>Error(code, detail), which answers a code held
// as a string with its constructor.
//
// The detail is what every caller reads the code from: the generated errorHasCode matches the kind or
// the code in the error text, a generated REST handler writes the detail as the error body's message,
// and a generated MCP tool returns "<kind>: <detail>". An implementation that returns its refusals
// through these constructors satisfies every Fails{code} its test plan states; one that builds its own
// error with another text does not. A Client answers with its Managers' errors and gets none; so does a
// contract whose codes are not all kinds of its layer once mapped (CONTRACT-ERROR-KIND refuses it).
func emitErrorConstructors(buf *bytes.Buffer, iface Interface, meta contractMeta) error {
	if meta.ErrorModel == nil || iface.Layer == "client" || !slices.ContainsFunc(iface.Operations, func(o Operation) bool { return o.Error }) {
		return nil
	}
	codes, err := meta.ErrorModel.Codes(meta.Defs)
	if err != nil {
		return fmt.Errorf("interface %q: %w", iface.Name, err)
	}
	// The one predicate CONTRACT-ERROR-KIND refuses at detailed design: a contract the rule admits
	// generates, and one it refuses is never emitted with a clash.
	if problems := methodcheck.ErrorConstructorProblems(asServiceContract(iface, meta)); len(problems) > 0 {
		return fmt.Errorf("interface %q: CONTRACT-ERROR-KIND refuses its error model: %s", iface.Name, strings.Join(problems, "; "))
	}
	names := methodcheck.ErrorConstructorNames(iface.Name, codes)
	ctor := func(i int) string { return names[i+1] }
	lc := layerContext[iface.Layer]
	kinds, _ := methodcheck.LayerErrorKinds(iface.Layer)
	pendingImports[lc.path] = lc.alias
	typ := "*" + lc.alias + ".Error"
	fmt.Fprintf(buf, "// The code-carrying errors of %s's error model (%s.%s): return a refusal through its\n", iface.Name, meta.ErrorModel.Def, meta.ErrorModel.Discriminator)
	buf.WriteString("// constructor, whose detail leads with the code, so every caller (the generated errorHasCode, a REST\n")
	buf.WriteString("// handler's message, an MCP tool's text) reads the code the test plan names.\n\n")
	for i, code := range codes {
		kind, err := codeKind(iface, meta, kinds, code)
		if err != nil {
			return err
		}
		fmt.Fprintf(buf, "// %s is %s's %s error: a %s.%s whose detail leads with %q.\n", ctor(i), iface.Name, code, lc.alias, kind, code)
		fmt.Fprintf(buf, "func %s(detail string) %s {\n\treturn %s.New(%s.%s, %q+detail)\n}\n\n", ctor(i), typ, lc.alias, lc.alias, kind, code+": ")
	}
	fmt.Fprintf(buf, "// %sError is the error of code, one of %s's declared codes, by its constructor; any other code is\n", iface.Name, iface.Name)
	fmt.Fprintf(buf, "// no code of the error model, answered as an infrastructure failure that still names it.\n")
	fmt.Fprintf(buf, "func %s(code, detail string) %s {\n\tswitch code {\n", names[0], typ)
	for i, code := range codes {
		fmt.Fprintf(buf, "\tcase %q:\n\t\treturn %s(detail)\n", code, ctor(i))
	}
	fmt.Fprintf(buf, "\t}\n\treturn %s.New(%s, code+\": \"+detail)\n}\n\n", lc.alias, undeclaredKind(lc.alias, kinds))
	return nil
}

// codeKind is the layer kind code reaches a caller as: its errorKinds mapping, else the kind it names.
// A code that reaches no kind of the layer (kinds) is an error (CONTRACT-ERROR-KIND refuses it too).
func codeKind(iface Interface, meta contractMeta, kinds []string, code string) (string, error) {
	kind := code
	if mapped, ok := meta.ErrorKinds[code]; ok {
		kind = mapped
	}
	if !slices.Contains(kinds, kind) {
		return "", fmt.Errorf("interface %q: error code %s reaches a caller as %q, which is no %s error kind (%s): map it in errorKinds", iface.Name, code, kind, iface.Layer, strings.Join(kinds, ", "))
	}
	return kind, nil
}

// asServiceContract is the part of the contract ErrorConstructorProblems reads: its interface's name,
// layer and which operations fail, its error model and its $defs.
func asServiceContract(iface Interface, meta contractMeta) methodcheck.ServiceContract {
	ops := make([]methodcheck.ContractOperation, 0, len(iface.Operations))
	for _, o := range iface.Operations {
		ops = append(ops, methodcheck.ContractOperation{Name: o.Name, Error: o.Error})
	}
	return methodcheck.ServiceContract{
		Layer: iface.Layer, ErrorModel: meta.ErrorModel, ErrorKinds: meta.ErrorKinds, Defs: meta.Defs,
		Interface: methodcheck.ContractInterface{Name: iface.Name, Layer: iface.Layer, Operations: ops},
	}
}

// undeclaredKind is the kind an undeclared code is answered with: the layer's Infrastructure, else (an
// Engine, which does no IO) its InternalInvariant.
func undeclaredKind(alias string, kinds []string) string {
	if slices.Contains(kinds, "Infrastructure") {
		return alias + ".Infrastructure"
	}
	return alias + ".InternalInvariant"
}
