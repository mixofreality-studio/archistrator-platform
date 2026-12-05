package methodcheck

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// opDistinguishableFindings is TP-OP-DISTINGUISHABLE (Error), the design-time twin of
// TP-NULL-SATISFIED c3. A read-only op whose answer alone decides a scenario's branch (every
// stimulus of the scenario is that op, and the node right after the last one is a decision on
// the path) cannot be bound when its result type has too few non-zero values to give every branch
// of that decision its own non-zero answer: some branch must then answer the zero result, which
// is what a null subject returns, so no probe may read it and the contract cannot change at the
// test plan. It fires only when that is provable: the zero is admitted, the value count is
// finite, and it has fewer non-zero values than the decision has branches. Silent until the
// architecture is committed.
func opDistinguishableFindings(p Project, all []scenario.Scenario) []Finding {
	if !architectureCommitted(p) {
		return nil
	}
	var out []Finding
	for _, key := range slices.Sorted(maps.Keys(p.ServiceContracts)) {
		sc := p.ServiceContracts[key]
		projected := scenario.ForComponentAs(all, key, contractOf(key, sc).Client)
		for _, op := range sc.Interface.Operations {
			if f, ok := distinguishableFinding(key, sc, op, projected, all); ok {
				out = append(out, f)
			}
		}
	}
	return out
}

// distinguishableFinding is the finding for one op of one contract, when it fires.
func distinguishableFinding(key string, sc ServiceContract, op ContractOperation, projected, all []scenario.Scenario) (Finding, bool) {
	if !op.ReadOnly || len(op.Result) == 0 {
		return Finding{}, false
	}
	deciding := decidedScenarios(projected, op.Name)
	if len(deciding) == 0 {
		return Finding{}, false
	}
	z, ok := zeroResult(op.Result, sc.Defs, 0)
	if !ok || !zeroAdmitted(op.Result, sc.Defs, 0) {
		return Finding{}, false
	}
	n, finite := valueCount(op.Result, sc.Defs, 0)
	if !finite {
		return Finding{}, false
	}
	var parts []string
	for _, d := range deciding {
		if b := branchCount(all, d); n-1 < b {
			parts = append(parts, fmt.Sprintf("%s (%d branches at %s)", d.s.ID, b, d.node))
		}
	}
	if len(parts) == 0 {
		return Finding{}, false
	}
	zj, _ := json.Marshal(z)
	return tpFinding(ruleTPOpDistinguishable, loc(0, "serviceContracts."+key),
		"%s.%s is read-only and its answer alone decides scenario(s) %s, yet its result has only %d non-zero value(s) for those branches, so some branch must answer the zero result %s, which is indistinguishable from a null subject and no plan can bind it (TP-NULL-SATISFIED c3): give the result at least one non-zero value per branch (an outcome enum with no empty member, e.g. decision: permitted|refused, or a required reason the zero cannot satisfy), or model the refusal as a contract error code",
		key, op.Name, strings.Join(parts, ", "), n-1, zj), true
}

// decided is a scenario whose answer decides, with the decision node right after its last stimulus.
type decided struct {
	s    scenario.Scenario
	node string
}

// decidedScenarios is the scenarios, sorted by id, whose every stimulus is op and whose path
// takes a guard at the node right after the last stimulus.
func decidedScenarios(projected []scenario.Scenario, op string) []decided {
	var out []decided
	for _, s := range projected {
		if d, ok := answerDecides(s, op); ok {
			out = append(out, decided{s: s, node: d})
		}
	}
	slices.SortFunc(out, func(a, b decided) int { return strings.Compare(a.s.ID, b.s.ID) })
	return out
}

// branchCount is the number of distinct guards taken at the decision node across every derived
// scenario of the same use case (at least 2: the scenario took a guard there).
func branchCount(all []scenario.Scenario, d decided) int {
	seen := map[string]bool{}
	for _, s := range all {
		if s.UseCase != d.s.UseCase {
			continue
		}
		for _, g := range s.Guards {
			if g.At == d.node {
				seen[g.Guard] = true
			}
		}
	}
	return max(len(seen), 2)
}

// answerDecides reports a scenario whose every stimulus is op and whose path takes a guard at
// the node right after the last stimulus, and that decision node.
func answerDecides(s scenario.Scenario, op string) (string, bool) {
	if len(s.Stimuli) == 0 {
		return "", false
	}
	if slices.ContainsFunc(s.Stimuli, func(st scenario.Stimulus) bool { return st.Input.Op != op }) {
		return "", false
	}
	i := slices.Index(s.Path, s.Stimuli[len(s.Stimuli)-1].Node)
	if i < 0 || i+1 >= len(s.Path) {
		return "", false
	}
	next := s.Path[i+1]
	return next, slices.ContainsFunc(s.Guards, func(g scenario.Guard) bool { return g.At == next })
}

// admitNode is the constraint surface of a schema that decides whether its zero value is valid.
type admitNode struct {
	Type       schemaType                 `json:"type"`
	Const      json.RawMessage            `json:"const"`
	Enum       []json.RawMessage          `json:"enum"`
	MinLength  *float64                   `json:"minLength"`
	Pattern    string                     `json:"pattern"`
	Format     string                     `json:"format"`
	Minimum    *float64                   `json:"minimum"`
	ExclMin    json.RawMessage            `json:"exclusiveMinimum"`
	Properties map[string]json.RawMessage `json:"properties"`
	Required   []string                   `json:"required"`
	OneOf      []json.RawMessage          `json:"oneOf"`
	AnyOf      []json.RawMessage          `json:"anyOf"`
	AllOf      []json.RawMessage          `json:"allOf"`
}

// zeroAdmitted reports whether the Go zero value of the schema (zeroResult) satisfies the
// schema's own constraints. Anything it cannot decide (unknown type, oneOf/anyOf/allOf,
// unresolved ref, depth beyond 8) is not admitted.
func zeroAdmitted(schema json.RawMessage, defs map[string]json.RawMessage, depth int) bool {
	if depth > 8 {
		return false
	}
	n, ok := openAdmitNode(schema, defs)
	if !ok || len(n.OneOf)+len(n.AnyOf)+len(n.AllOf) > 0 || len(n.Const) > 0 {
		return false
	}
	switch n.Type {
	case "string":
		return stringAdmitsEmpty(n)
	case "integer", "number":
		return numberAdmitsZero(n)
	case "boolean":
		return enumHas(n.Enum, func(v any) bool { return v == false })
	case "object", "":
		return objectAdmitsZero(n, defs, depth)
	}
	return false
}

// openAdmitNode follows the $ref chain and decodes the node.
func openAdmitNode(schema json.RawMessage, defs map[string]json.RawMessage) (admitNode, bool) {
	for range 8 {
		tail, isRef := schemaRefTail(schema)
		if !isRef {
			break
		}
		def, ok := defs[tail]
		if !ok {
			return admitNode{}, false
		}
		schema = def
	}
	var n admitNode
	if len(schema) == 0 || json.Unmarshal(schema, &n) != nil {
		return admitNode{}, false
	}
	return n, true
}

// enumHas is true when the enum is absent or some member satisfies match.
func enumHas(enum []json.RawMessage, match func(any) bool) bool {
	if len(enum) == 0 {
		return true
	}
	for _, raw := range enum {
		var v any
		if json.Unmarshal(raw, &v) == nil && match(v) {
			return true
		}
	}
	return false
}

func stringAdmitsEmpty(n admitNode) bool {
	return (n.MinLength == nil || *n.MinLength < 1) && n.Pattern == "" && n.Format == "" && enumHas(n.Enum, func(v any) bool { return v == "" })
}

func numberAdmitsZero(n admitNode) bool {
	if n.Minimum != nil && *n.Minimum > 0 {
		return false
	}
	var ex float64
	if json.Unmarshal(n.ExclMin, &ex) == nil && ex >= 0 {
		return false
	}
	return enumHas(n.Enum, func(v any) bool { return v == float64(0) })
}

func objectAdmitsZero(n admitNode, defs map[string]json.RawMessage, depth int) bool {
	if len(n.Properties) == 0 {
		return false
	}
	for _, r := range n.Required {
		sub, ok := n.Properties[r]
		if ok && !zeroAdmitted(sub, defs, depth+1) {
			return false
		}
	}
	return true
}

// countCap bounds valueCount; a count reaching it is treated as infinite.
const countCap = 1 << 30

// valueCount is the number of distinct values the schema admits, and whether that is finite.
// Anything it cannot count (unknown type, oneOf/anyOf/allOf, unresolved ref, depth beyond 8) is
// infinite: no prediction, no finding.
func valueCount(schema json.RawMessage, defs map[string]json.RawMessage, depth int) (int, bool) {
	if depth > 8 {
		return 0, false
	}
	n, ok := openAdmitNode(schema, defs)
	if !ok || len(n.OneOf)+len(n.AnyOf)+len(n.AllOf) > 0 {
		return 0, false
	}
	if len(n.Const) > 0 {
		return 1, true
	}
	switch n.Type {
	case "boolean":
		if len(n.Enum) > 0 {
			return len(n.Enum), true
		}
		return 2, true
	case "string", "integer", "number":
		if len(n.Enum) > 0 {
			return len(n.Enum), true
		}
	case "object", "":
		return objectValueCount(n, defs, depth)
	}
	return 0, false
}

// objectValueCount is the product over required members of their counts and over optional
// members of count+1 (absent is a value).
func objectValueCount(n admitNode, defs map[string]json.RawMessage, depth int) (int, bool) {
	if len(n.Properties) == 0 {
		return 0, false
	}
	total := 1
	for name, sub := range n.Properties {
		c, finite := valueCount(sub, defs, depth+1)
		if !finite {
			return 0, false
		}
		if !slices.Contains(n.Required, name) {
			c++
		}
		if c > countCap/total {
			return 0, false
		}
		total *= c
	}
	return total, true
}
