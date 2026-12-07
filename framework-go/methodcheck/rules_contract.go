package methodcheck

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// rules_contract.go is the design rules over the contracts: checks of the DESIGN, not of a plan (the
// plan families are testplan's: STALE, VALUE, OBS, PRE, RUNAS, DISC). CONTRACT-OP-REACHED refuses a
// contract op no use case's dynamic view calls. It is an Error (ruling A5, every API has a use case):
// Check fails the app repo on it, and every aiarch-state write that validates with methodcheck rejects a
// write that leaves an op unreached. It speaks only once slot 4 (core use cases) and slot 5 (system) are
// both committed: before that there are no scenarios, and a contract designed ahead of the architecture
// is not a defect. The Client rules (CONTRACT-CLIENT, CONTRACT-LABEL-OP, CONTRACT-CLIENT-OPS,
// CLIENT-MACHINE-MIRROR) keep a client's contract from drifting from what is generated or derived.

// Rule ids of the contract rules.
const (
	// ruleContractOpReached: every contract op is called by some use case's dynamic view.
	ruleContractOpReached RuleID = "CONTRACT-OP-REACHED"
	// ruleContractClientOps holds a browser surface's contract family to the ops its labels derive.
	ruleContractClientOps RuleID = "CONTRACT-CLIENT-OPS"
	// ruleContractLabelOp refuses a "|" alternative that names no op of a contracted callee.
	ruleContractLabelOp RuleID = "CONTRACT-LABEL-OP"
	// ruleClientMachineMirror holds a machine client's contract to the Manager behind it.
	ruleClientMachineMirror RuleID = "CLIENT-MACHINE-MIRROR"
)

// contractFindings is the contract rules: CONTRACT-OP-REACHED over the whole derived set (all, from
// DeriveScenarios), then the Client rules.
func contractFindings(p Project, all []scenario.Scenario) []Finding {
	return append(opReachedFindings(p, all), clientContractFindings(p)...)
}

// opReachedFindings is CONTRACT-OP-REACHED (Error): every operation of every contract is
// the input of at least one derived scenario, i.e. some use case's dynamic view calls
// it. Silent until both slot 4 and slot 5 are committed (architectureCommitted).
// Contracts are visited in key order.
func opReachedFindings(p Project, all []scenario.Scenario) []Finding {
	if !architectureCommitted(p) {
		return nil
	}
	reached := reachedOps(all)
	keys := make([]string, 0, len(p.ServiceContracts))
	for key := range p.ServiceContracts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var out []Finding
	for _, key := range keys {
		for _, op := range p.ServiceContracts[key].Interface.Operations {
			if reached[scenario.Normalize(key)+"."+op.Name] {
				continue
			}
			out = append(out, errorFinding(ruleContractOpReached, loc(0, "serviceContracts."+key),
				"%s.%s is called by no use case's dynamic view (every API has a use case): add the op's call to a use case's dynamic view, or delete the op", key, op.Name))
		}
	}
	return out
}

// clientContractFindings are the rules that read a Client's contract against the design. Each
// holds one way of keeping contracts from drifting from what is generated or derived; none
// fires before the architecture is committed.
func clientContractFindings(p Project) []Finding {
	sys, ok, err := p.System()
	if err != nil || !ok || !architectureCommitted(p) {
		return nil
	}
	in, err := ScenarioInput(p)
	if err != nil {
		return nil
	}
	out := labelOpFindings(sys, in)
	out = append(out, clientContractedFindings(p, sys)...)
	tools := generatedToolNames(p)
	for _, c := range sys.Components {
		switch {
		case c.isBrowserSurface():
			out = append(out, browserOpsFindings(sys, in, c)...)
		case c.Kind == kindClient:
			out = append(out, machineMirrorFindings(in, c, tools)...)
		}
	}
	return out
}

// ruleContractClient: every Client component has a serviceContracts entry.
const ruleContractClient RuleID = "CONTRACT-CLIENT"

// clientContractedFindings is CONTRACT-CLIENT. A Client with no contract has no
// operations for a scenario to address, so every stimulus into it is unaddressed and
// its tests cannot be generated. A contract names a component either by its key or by
// its `component` field (a facet), compared under scenario.Normalize.
func clientContractedFindings(p Project, sys System) []Finding {
	contracted := map[string]bool{}
	for key, sc := range p.ServiceContracts {
		contracted[scenario.Normalize(key)] = true
		contracted[scenario.Normalize(sc.Component)] = true
	}
	var out []Finding
	for _, c := range sys.Components {
		if c.Kind != kindClient || contracted[scenario.Normalize(c.ID)] {
			continue
		}
		out = append(out, errorFinding(ruleContractClient, loc(0, "component "+c.ID),
			"client component %q has no serviceContracts entry; every Client's operations are tested through its contract, so record one", c.ID))
	}
	return out
}

// labelOpFindings is CONTRACT-LABEL-OP: an op name in a label (a "|" alternative, or a label's one
// leading operation) that resolves to no op would silently lose its stimulus, and with it the proof
// of that op. A bare name that is an operation of several Managers one machine client fronts is
// ambiguous, and must be named as the client exposes it. A prose label (no op name) is not this rule's:
// the labels partition, and the existential design gate judges prose (testplan DISC-E/prose-label at
// architecture record: a stimulus that carries no op can assert nothing).
func labelOpFindings(sys System, in scenario.Input) []Finding {
	var out []Finding
	for i, dv := range sys.DynamicViews {
		for _, call := range stepCalls(dv) {
			for _, u := range scenario.UnresolvedOps(in, call.To, call.Label) {
				out = append(out, labelOpFinding(loc(i+1, "dynamicView "+viewLabel(dv)), call, u))
			}
		}
	}
	return out
}

func labelOpFinding(at *Location, call Relationship, u scenario.Unresolved) Finding {
	if len(u.Candidates) > 0 {
		return errorFinding(ruleContractLabelOp, at,
			"the call %s→%s is labelled %q, and %q is an operation of more than one Manager %s fronts; name the one meant as %s exposes it, one of %v", call.From, call.To, call.Label, u.Alt, call.To, call.To, u.Candidates)
	}
	return errorFinding(ruleContractLabelOp, at,
		"the call %s→%s is labelled %q, and %q names no operation of %s's contract; name an operation, or move outcomes after the \"—\"", call.From, call.To, call.Label, u.Alt, call.To)
}

// browserOpsFindings is CONTRACT-CLIENT-OPS: a browser surface's contract is derived from its labels,
// so its family's ops must equal that set exactly. How they split across facets is free.
func browserOpsFindings(sys System, in scenario.Input, c Component) []Finding {
	have, ok := scenario.FamilyOps(in, c.ID)
	if !ok {
		return nil // written when the surface's UI design is recorded
	}
	want, err := scenario.ClientOps(browserLabels(sys, in.Actors, c.ID))
	if err != nil {
		return nil // SYS-CLIENT-OP-LABEL's to report
	}
	sort.Strings(want)
	if slices.Equal(have, want) {
		return nil
	}
	return []Finding{errorFinding(ruleContractClientOps, loc(0, "component "+c.ID),
		"browser surface %q's contract has operations %v, but the labels of the actor calls into it derive %v; a browser contract is derived, so correct the design's labels and re-record the UI design", c.ID, have, want)}
}

// browserLabels is the labels of the actor calls into a browser surface, in view order: the
// input of scenario.ClientOps. Only design's own words reach the derivation.
func browserLabels(sys System, actors map[string]bool, componentID string) []string {
	var out []string
	for _, dv := range sys.DynamicViews {
		for _, call := range stepCalls(dv) {
			if call.To == componentID && actors[call.From] {
				out = append(out, call.Label)
			}
		}
	}
	return out
}

// generatedToolNames is every operation name a machine client can have: a Manager's
// interface name without its stereotype, then the operation.
func generatedToolNames(p Project) map[string]bool {
	out := map[string]bool{}
	for _, sc := range p.ServiceContracts {
		if !strings.EqualFold(sc.Layer, kindManager) && !strings.EqualFold(sc.Interface.Layer, kindManager) {
			continue
		}
		base := strings.TrimSuffix(sc.Interface.Name, "Manager")
		for _, op := range sc.Interface.Operations {
			out[base+op.Name] = true
		}
	}
	return out
}

// machineMirrorFindings is CLIENT-MACHINE-MIRROR. A machine client's contract is derived from the
// Manager behind it when that Manager's contract is recorded, so it has operations and each is
// one of that Manager's, as the generators name it, over REST and MCP alike.
func machineMirrorFindings(in scenario.Input, c Component, tools map[string]bool) []Finding {
	if !c.isBuilt() {
		return nil
	}
	have, ok := scenario.FamilyOps(in, c.ID)
	if !ok {
		return nil
	}
	section := "component " + c.ID
	if len(have) == 0 {
		return []Finding{errorFinding(ruleClientMachineMirror, loc(0, section), "machine client %q has a contract with no operations; its contract is derived from the Manager operations its views call", c.ID)}
	}
	var out []Finding
	for _, op := range have {
		if !tools[op] {
			out = append(out, errorFinding(ruleClientMachineMirror, loc(0, section), "machine client %q has contract operation %q, which is none of its Manager's: a machine contract mirrors the Manager's operations (the Manager's name without its stereotype, then the operation)", c.ID, op))
		}
	}
	return out
}

// architectureCommitted reports whether slot 4 (core use cases) and slot 5 (system)
// are both committed: the point from which the derived scenario set is the design's
// whole call surface, so an op it does not reach is genuinely unreached.
func architectureCommitted(p Project) bool {
	_, ucs := p.slotByKind(kindCoreUseCases)
	_, sys := p.slotByKind(kindSystem)
	return ucs && sys
}

// reachedOps is the set of "<normalized component>.<op>" some stimulus drives.
func reachedOps(all []scenario.Scenario) map[string]bool {
	reached := map[string]bool{}
	for _, s := range all {
		for _, st := range s.Stimuli {
			if st.Input.Op != "" {
				reached[st.Input.To+"."+st.Input.Op] = true
			}
		}
	}
	return reached
}

// errorFinding builds an Error finding.
func errorFinding(id RuleID, l *Location, format string, args ...any) Finding {
	return Finding{RuleID: id, Severity: SeverityError, Message: fmt.Sprintf(format, args...), Location: l}
}

// refTail returns the trailing $def name of a "#/$defs/Name" ref (or the input when it
// carries no path separator).
func refTail(ref string) string {
	if i := strings.LastIndexByte(ref, '/'); i >= 0 {
		return ref[i+1:]
	}
	return ref
}

// SchemaRefTail returns the $def name a schema node references via "$ref", and whether
// the node is a $ref at all.
func SchemaRefTail(schema json.RawMessage) (string, bool) {
	if len(schema) == 0 {
		return "", false
	}
	var node struct {
		Ref string `json:"$ref"`
	}
	if err := json.Unmarshal(schema, &node); err != nil || node.Ref == "" {
		return "", false
	}
	return refTail(node.Ref), true
}
