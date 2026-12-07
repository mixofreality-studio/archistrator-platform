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
	return out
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
