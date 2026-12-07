package methodcheck

import (
	"sort"
	"strings"
)

// ruleContractOpError: every operation of a Manager, Engine or ResourceAccess contract declares error:true.
const ruleContractOpError RuleID = "CONTRACT-OP-ERROR"

// opsReturnErrorLayers are the layers whose every operation returns an error as its last result, by
// lower-cased layer name. It is the app generator's contract table (modelgen's layerOpsReturnError, which
// its TestContractLayerRulesMatchArch pins to the construction arch gate): the generated port of such a
// layer returns an error from every method, and the gate refuses one that does not. A Client and a Utility
// are free.
var opsReturnErrorLayers = map[string]bool{"manager": true, "engine": true, "resourceaccess": true}

// OpsReturnError reports whether every operation of a contract of layer (any case) must declare
// error:true. A design change that declares an operation (a testplan remedy) reads it, so the operation
// it adds honours the convention CONTRACT-OP-ERROR holds.
func OpsReturnError(layer string) bool { return opsReturnErrorLayers[strings.ToLower(layer)] }

// contractLayer is a contract's layer: its interface's, else its own.
func contractLayer(sc ServiceContract) string {
	if sc.Interface.Layer != "" {
		return sc.Interface.Layer
	}
	return sc.Layer
}

// contractOpErrorFindings is CONTRACT-OP-ERROR (Error): an operation of a Manager, Engine or
// ResourceAccess contract that does not declare error:true. The app generator refuses such a contract at
// record, so without this rule a design the whole-document gate passes could still be refused there.
// Contracts are visited in key order, operations in declaration order.
func contractOpErrorFindings(p Project) ([]Finding, error) {
	keys := make([]string, 0, len(p.ServiceContracts))
	for key := range p.ServiceContracts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var out []Finding
	for _, key := range keys {
		sc := p.ServiceContracts[key]
		layer := contractLayer(sc)
		if !OpsReturnError(layer) {
			continue
		}
		for _, op := range sc.Interface.Operations {
			if op.Error {
				continue
			}
			out = append(out, errorFinding(ruleContractOpError, loc(0, "serviceContracts."+key),
				"%s.%s does not declare error:true, and every %s operation returns an error as its last result (its generated port does, and the construction gate refuses one that does not); declare error:true, and a total operation simply returns nil",
				key, op.Name, layer))
		}
	}
	return out, nil
}
