package methodcheck

import (
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// Cross-rule tests (ISS-043-1): every outlet TP-NULL-SATISFIED c3 names is run through the whole
// per-binding rule set (planBindingFindings), never through one rule's helper, so a remedy another rule
// refuses fails here.

var (
	bobOwner = TestArg{Name: "owner", Value: lit(`"bob"`)}
	eveOwner = TestArg{Name: "owner", Value: lit(`"eve"`)}
)

const (
	zeroTally  = `{"count":0}`
	zeroRecall = `{"todos":null}`
)

// emptyStateContract is a list whose owner may have kept nothing: Record creates, Recall and Tally read.
func emptyStateContract() ServiceContract {
	c := todosContract()
	raw := func(s string) []byte { return []byte(s) }
	c.Defs["Todo"] = raw(`{"type":"object","properties":{"id":{"$ref":"#/$defs/TodoID"},"wording":{"type":"string"}}}`)
	c.Defs["ItemsLeft"] = raw(`{"type":"object","properties":{"count":{"type":"integer"}},"required":["count"]}`)
	c.Interface.Operations = append(c.Interface.Operations, ContractOperation{
		Name: "Tally", ReadOnly: true, Error: true, Params: []ContractParam{{Name: "owner", Schema: raw(`{"$ref":"#/$defs/OwnerID"}`)}}, Result: raw(`{"$ref":"#/$defs/ItemsLeft"}`)})
	return c
}

// emptyStateFindings runs b through the full per-binding rule set against a scenario projecting one
// stimulus per op.
func emptyStateFindings(ops []string, b ScenarioBinding) []Finding {
	s := scenario.Scenario{ID: "s-P1"}
	for i, op := range ops {
		s.Stimuli = append(s.Stimuli, scenario.Stimulus{Seq: i + 1, Input: scenario.InputEv{To: "todosaccess", Op: op}})
	}
	p := Project{ServiceContracts: map[string]ServiceContract{"todosAccess": emptyStateContract()}}
	return bindingFindings(p, tpEnv{}, "todosAccess", s, b, nil, loc(0, "x"))
}

// requireAccepted fails on any Error finding, and on any TP-NULL-SATISFIED finding.
func requireAccepted(t *testing.T, fs []Finding) {
	t.Helper()
	for _, f := range fs {
		if f.Severity == SeverityError || f.RuleID == ruleTPNullSatisfied {
			t.Errorf("%s: %s", f.RuleID, f.Message)
		}
	}
}

func readCall(op, result string, owner TestArg) ContractCall {
	return ContractCall{Component: "todosAccess", Operation: op, Inputs: []TestArg{owner}, Expect: TestExpect{Result: result}}
}

func recordFor(owner TestArg) ContractCall {
	return ContractCall{Component: "todosAccess", Operation: "Record",
		Inputs: []TestArg{owner, {Name: "wording", Value: lit(`"alpha"`)}}, Expect: TestExpect{Result: `{"wording":"alpha"}`}}
}

func TestTP_NullSatisfied_OutletsPassEveryRule_AllStepsCall(t *testing.T) {
	ops := []string{"Tally"}
	for name, b := range map[string]ScenarioBinding{
		"non-zero answer for the step": {
			Arrange: []ArrangeCall{recordFor(bobOwner)},
			Steps:   []StepBinding{rulesStep(1, "Tally", `{"count":1}`, bobOwner)}},
		"arrange read of another subject expecting a non-zero answer": {
			Arrange: []ArrangeCall{recordFor(bobOwner), readCall("Tally", `{"count":1}`, bobOwner)},
			Steps:   []StepBinding{rulesStep(1, "Tally", zeroTally, eveOwner)}},
		"arrange read of another subject expecting an error": {
			Arrange: []ArrangeCall{ContractCall{Component: "todosAccess", Operation: "Tally", Inputs: []TestArg{bobOwner}, Expect: TestExpect{ErrorExpected: true}}},
			Steps:   []StepBinding{rulesStep(1, "Tally", zeroTally, eveOwner)}},
	} {
		t.Run(name, func(t *testing.T) { requireAccepted(t, emptyStateFindings(ops, b)) })
	}
}

func mixedReadsBinding(arrange ...ArrangeCall) ScenarioBinding {
	return ScenarioBinding{Arrange: arrange, Steps: []StepBinding{
		rulesStep(1, "Recall", zeroRecall, eveOwner),
		rulesStep(2, "Tally", zeroTally, eveOwner),
	}}
}

// TestTP_NullSatisfied_OutletsPassEveryRule_MixedReads is the RUN-043 shape: two reads on an empty-state
// branch. Each outlet of the mixed-reads message appears.
func TestTP_NullSatisfied_OutletsPassEveryRule_MixedReads(t *testing.T) {
	ops := []string{"Recall", "Tally"}
	nonZeroRecall := `{"todos":[{"wording":"alpha"}]}`
	probed := ScenarioBinding{
		Arrange: []ArrangeCall{recordFor(bobOwner)},
		Steps: []StepBinding{
			rulesStep(1, "Recall", nonZeroRecall, bobOwner),
			rulesStep(2, "Tally", `{"count":1}`, bobOwner),
		}}
	for name, b := range map[string]ScenarioBinding{
		"arrange reads of another owner": mixedReadsBinding(recordFor(bobOwner),
			readCall("Recall", nonZeroRecall, bobOwner), readCall("Tally", `{"count":1}`, bobOwner)),
		"non-zero answers for the steps": probed,
		"a later step refs the answer": {
			Arrange: []ArrangeCall{recordFor(bobOwner), readCall("Tally", `{"count":1}`, bobOwner)},
			Steps: []StepBinding{
				rulesStep(1, "Recall", zeroRecall, eveOwner),
				rulesStep(2, "Tally", zeroTally, TestArg{Name: "owner", Value: ref(1, "owner")}),
			}},
	} {
		t.Run(name, func(t *testing.T) { requireAccepted(t, emptyStateFindings(ops, b)) })
	}
	t.Run("without the arrange reads c3 still fires", func(t *testing.T) {
		fs := emptyStateFindings(ops, mixedReadsBinding(recordFor(bobOwner)))
		if !hasRuleFindings(fs, ruleTPNullSatisfied) {
			t.Errorf("want TP-NULL-SATISFIED:\n%s", dumpFindings(fs))
		}
	})
}

// A probe on a mutating step is the mixed message's remaining outlet.
func TestTP_NullSatisfied_OutletsPassEveryRule_ProbeOnMutatingStep(t *testing.T) {
	record := rulesStep(1, "Record", `{"wording":"alpha"}`, bobOwner, TestArg{Name: "wording", Value: lit(`"alpha"`)})
	record.Probes = []Probe{{For: "n", Component: "todosAccess", Operation: "Tally", Inputs: []TestArg{bobOwner}, Expect: TestExpect{Result: `{"count":1}`}}}
	s := scenario.Scenario{ID: "s-P1", Path: []string{"n"}, Stimuli: []scenario.Stimulus{
		{Seq: 1, Input: scenario.InputEv{To: "todosaccess", Op: "Record"}},
		{Seq: 2, Input: scenario.InputEv{To: "todosaccess", Op: "Tally"}},
	}}
	p := Project{ServiceContracts: map[string]ServiceContract{"todosAccess": emptyStateContract()}}
	b := ScenarioBinding{Steps: []StepBinding{record, rulesStep(2, "Tally", zeroTally, eveOwner)}}
	requireAccepted(t, bindingFindings(p, tpEnv{}, "todosAccess", s, b, nil, loc(0, "x")))
}

func TestTP_Hook_ArrangeOfStimulus_EveryRule(t *testing.T) {
	hookMessages := func(fs []Finding) []string {
		var out []string
		for _, f := range fs {
			if f.RuleID == ruleTPHook {
				out = append(out, f.Message)
			}
		}
		return out
	}
	t.Run("a mutating stimulus is refused", func(t *testing.T) {
		b := ScenarioBinding{Arrange: []ArrangeCall{recordFor(bobOwner)}, Steps: []StepBinding{
			rulesStep(1, "Record", `{"wording":"beta"}`, eveOwner, TestArg{Name: "wording", Value: lit(`"beta"`)})}}
		got := hookMessages(emptyStateFindings([]string{"Record"}, b))
		if len(got) != 1 || !strings.Contains(got[0], "arranging by performing the action under test") {
			t.Errorf("TP-HOOK = %q", got)
		}
	})
	t.Run("a read with a step's inputs is refused", func(t *testing.T) {
		b := mixedReadsBinding(recordFor(bobOwner), readCall("Recall", `{"todos":[{"wording":"alpha"}]}`, bobOwner), readCall("Tally", `{"count":1}`, eveOwner))
		got := hookMessages(emptyStateFindings([]string{"Recall", "Tally"}, b))
		if len(got) != 1 || !strings.Contains(got[0], "arrange 2: the setup calls todosAccess.Tally with the inputs of step 2") {
			t.Errorf("TP-HOOK = %q", got)
		}
	})
}
