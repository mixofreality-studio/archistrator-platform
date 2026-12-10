package methodcheck

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	projectmodel "github.com/mixofreality-studio/archistrator-platform/framework-go-projectmodel"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/engine"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/errorcode"
	fwra "github.com/mixofreality-studio/archistrator-platform/framework-go/resourceaccess"
)

// ruleContractErrorKind holds a contract's error model to the platform's error kinds of the contract's
// layer. A contract names its error model with errorModel (the $def and its discriminator property,
// whose enum is the codes it fails with); when an operation of it can fail, every code that is not
// itself a kind of the layer maps, in errorKinds, to one. The wire carries only the layer's kinds, so a
// code with no mapping reaches a caller as an infrastructure failure: the generated fault seam could
// not arrange it as the component answers it, and no client can tell it from an outage. A $def that
// looks like an error model on a contract that declares none is a Warning: the rule cannot hold what
// the contract does not point at.
const ruleContractErrorKind RuleID = "CONTRACT-ERROR-KIND"

// errorKindFindings is CONTRACT-ERROR-KIND, contracts in key order.
func errorKindFindings(p Project) []Finding {
	var out []Finding
	for _, key := range slices.Sorted(maps.Keys(p.ServiceContracts)) {
		out = append(out, contractErrorKindFindings(key, p.ServiceContracts[key])...)
	}
	return out
}

func contractErrorKindFindings(key string, sc ServiceContract) []Finding {
	at := loc(0, "serviceContracts."+key)
	layer := ContractLayer(sc)
	if sc.ErrorModel == nil {
		return undeclaredErrorModelFindings(key, sc, layer, at)
	}
	codes, err := sc.ErrorModel.Codes(sc.Defs)
	if err != nil {
		return []Finding{errorFinding(ruleContractErrorKind, at, "%s's %v", key, err)}
	}
	kinds, _ := LayerErrorKinds(layer)
	var out []Finding
	for _, code := range slices.Sorted(maps.Keys(sc.ErrorKinds)) {
		kind := sc.ErrorKinds[code]
		switch {
		case !slices.Contains(codes, code):
			out = append(out, errorFinding(ruleContractErrorKind, at,
				"%s's errorKinds maps %s, which is no code of its error model %s.%s (%s)", key, code, sc.ErrorModel.Def, sc.ErrorModel.Discriminator, strings.Join(codes, ", ")))
		case !slices.Contains(kinds, kind):
			out = append(out, errorFinding(ruleContractErrorKind, at,
				"%s's errorKinds maps %s to %q, which is no %s error kind (%s)", key, code, kind, layer, strings.Join(kinds, ", ")))
		}
	}
	if !slices.ContainsFunc(sc.Interface.Operations, func(o ContractOperation) bool { return o.Error }) {
		return out
	}
	for _, code := range codes {
		if _, mapped := sc.ErrorKinds[code]; !mapped && !slices.Contains(kinds, code) {
			out = append(out, errorFinding(ruleContractErrorKind, at,
				"%s's error code %s is no %s error kind (%s): map it in errorKinds to the kind it reaches a caller as", key, code, layer, strings.Join(kinds, ", ")))
		}
	}
	return append(out, constructorFindings(key, sc, at)...)
}

// constructorFindings is one Error per ErrorConstructorProblems of sc.
func constructorFindings(key string, sc ServiceContract, at *Location) []Finding {
	var out []Finding
	for _, problem := range ErrorConstructorProblems(sc) {
		out = append(out, errorFinding(ruleContractErrorKind, at, "%s's %s", key, problem))
	}
	return out
}

// ErrorConstructorProblems is why the code-carrying errors of sc cannot be generated, one message per
// problem with its remedy: modelgen emits <Iface><Code>Error per code of the error model and <Iface>Error
// for a code held as a string, for a contract (not a Client's) that names an errorModel and has an
// operation that can fail. A code must be a Go identifier, no two codes may differ only in case (their
// constructors would share a name once the code's first letter is raised), and no $def may be named
// like a generated constructor. CONTRACT-ERROR-KIND refuses each at detailed design and the generator
// refuses the same set, so a contract the rule admits always generates. Nil when nothing is generated.
func ErrorConstructorProblems(sc ServiceContract) []string {
	layer := ContractLayer(sc)
	if sc.ErrorModel == nil || strings.EqualFold(layer, "client") || !slices.ContainsFunc(sc.Interface.Operations, func(o ContractOperation) bool { return o.Error }) {
		return nil
	}
	codes, err := sc.ErrorModel.Codes(sc.Defs)
	if err != nil {
		return nil // the model does not resolve: refused on its own
	}
	out := codeProblems(sc, codes)
	names := ErrorConstructorNames(sc.Interface.Name, codes)
	for _, def := range slices.Sorted(maps.Keys(sc.Defs)) {
		if slices.Contains(names, def) {
			out = append(out, fmt.Sprintf("$def %s is named like a generated constructor of its error model (%s): rename the $def", def, strings.Join(names, ", ")))
		}
	}
	return out
}

// codeProblems is every code that names no constructor, or names one another code names too.
func codeProblems(sc ServiceContract, codes []string) []string {
	model := sc.ErrorModel.Def + "." + sc.ErrorModel.Discriminator
	var out []string
	for i, code := range codes {
		if !goIdentifier(code) {
			out = append(out, fmt.Sprintf("error code %q is no Go identifier, so it names no generated constructor: rename it in %s to letters, digits and underscores, leading with a letter", code, model))
		}
		for _, other := range codes[i+1:] {
			if strings.EqualFold(code, other) {
				out = append(out, fmt.Sprintf("error codes %s and %s differ only in case, so their generated constructors share a name: keep one, or rename the other in %s", code, other, model))
			}
		}
	}
	return out
}

// ErrorConstructorNames is the generated constructors of an interface's error codes: <Iface><Code>Error
// per code (its first letter raised) and the dispatcher <Iface>Error.
func ErrorConstructorNames(iface string, codes []string) []string {
	out := []string{iface + "Error"}
	for _, code := range codes {
		if code != "" {
			out = append(out, iface+strings.ToUpper(code[:1])+code[1:]+"Error")
		}
	}
	return out
}

// goIdentifier: s is a Go identifier (ASCII letters, digits and underscores, not leading with a digit).
func goIdentifier(s string) bool {
	for i, r := range s {
		letter := r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		if !letter && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return s != ""
}

// undeclaredErrorModelFindings judges a contract that declares no errorModel: a mapping in errorKinds
// maps codes of no model (Error); a $def that looks like one is named (Warning).
func undeclaredErrorModelFindings(key string, sc ServiceContract, layer string, at *Location) []Finding {
	var out []Finding
	if len(sc.ErrorKinds) > 0 {
		out = append(out, errorFinding(ruleContractErrorKind, at,
			"%s maps codes in errorKinds but declares no errorModel: name the $def and the discriminator property its codes are the enum of", key))
	}
	if def, ok := errorModelLookalike(sc); ok {
		out = append(out, Finding{RuleID: ruleContractErrorKind, Severity: SeverityWarning, Location: at, Message: fmt.Sprintf(
			"%s's $def %s looks like an error model but errorModel is not declared: declare errorModel {\"def\": %q, \"discriminator\": \"kind\"} so its codes are held to the %s error kinds", key, def, def, layer)})
	}
	return out
}

// errorModelLookalike is the first $def, by name, that looks like an error model: named <X>Error, with
// a string enum `kind` property.
func errorModelLookalike(sc ServiceContract) (string, bool) {
	for _, name := range slices.Sorted(maps.Keys(sc.Defs)) {
		if !strings.HasSuffix(name, "Error") {
			continue
		}
		if _, err := (projectmodel.ErrorModel{Def: name, Discriminator: "kind"}).Codes(sc.Defs); err == nil {
			return name, true
		}
	}
	return "", false
}

// ErrorCodes is every code a contract's error model declares, sorted and without repeats: the enum its
// errorModel points at. Nil when it declares no errorModel or the pointer does not resolve (which
// CONTRACT-ERROR-KIND refuses).
func ErrorCodes(sc ServiceContract) []string {
	if sc.ErrorModel == nil {
		return nil
	}
	codes, err := sc.ErrorModel.Codes(sc.Defs)
	if err != nil {
		return nil
	}
	return codes
}

// ContractLayer is the Method layer a contract declares: its interface's, else its own.
func ContractLayer(sc ServiceContract) string {
	if sc.Interface.Layer != "" {
		return sc.Interface.Layer
	}
	return sc.Layer
}

// LayerErrorKinds is the platform error kinds a component of layer reaches its callers with, by name,
// and whether the layer has a fault seam a test can arm. A Manager's (and a Client's, which answers
// with its Managers') are errorcode's, the kinds the wire carries; a ResourceAccess's and a Utility's
// are resourceaccess.Kinds(), which their fault seam answers with; an Engine's are engine.Kinds(). An
// Engine has no fault seam (it is pure, runs inline, and is never arranged to fail), and neither has a
// Client: it is a subject, reached by its actor, never a callee a scenario arranges to fail. The
// zero-value Unknown kind of resourceaccess and engine is no kind a real error carries, so it is left out.
func LayerErrorKinds(layer string) (kinds []string, faultSeam bool) {
	switch strings.ToLower(layer) {
	case "resourceaccess", "utility":
		return kindNames(fwra.Kinds(), fwra.Unknown), true
	case "engine":
		return kindNames(engine.Kinds(), engine.Unknown), false
	}
	for _, k := range errorcode.Kinds() {
		kinds = append(kinds, k.Name)
	}
	return kinds, !strings.EqualFold(layer, "client")
}

// kindNames is the name of every kind but unknown.
func kindNames[K interface {
	comparable
	String() string
}](all []K, unknown K) []string {
	var out []string
	for _, k := range all {
		if k != unknown {
			out = append(out, k.String())
		}
	}
	return out
}
