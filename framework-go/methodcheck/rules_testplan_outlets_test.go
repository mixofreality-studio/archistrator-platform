package methodcheck

import "testing"

// TestTP_NullSatisfied_AllStepsOutletsPassFalsifiable pins that the outlets c3 names for an all-steps-call
// binding survive TP-FALSIFIABLE: the own-component arrange call the null fails, or a non-zero answer,
// silences c3 and leaves the step with no probe, while the probe outlet c3 does not name is refused.
func TestTP_NullSatisfied_AllStepsOutletsPassFalsifiable(t *testing.T) {
	sc := todosScope(rulesContract())
	bob := TestArg{Name: "owner", Value: lit(`"bob"`)}
	read, _ := sc.op("PermitRead")
	alice := TestArg{Name: "owner", Value: lit(`"alice"`)} // a different subject: TP-HOOK refuses the step's own inputs
	arrange := ContractCall{Component: "todosAccess", Operation: "PermitRead", Inputs: []TestArg{alice}, Expect: TestExpect{Result: `{"permitted":true}`}}
	for name, b := range map[string]ScenarioBinding{
		"own-component arrange call the null fails": {Arrange: []ArrangeCall{arrange}, Steps: []StepBinding{rulesStep(1, "PermitRead", `{"permitted":false}`, bob)}},
		"non-zero answer for the step":              {Steps: []StepBinding{rulesStep(1, "PermitRead", `{"permitted":true}`, bob)}},
	} {
		t.Run(name, func(t *testing.T) {
			if fs := sc.nullSatisfiedFindings(b); len(fs) != 0 {
				t.Errorf("c3 should be silent: %+v", fs)
			}
			for _, st := range b.Steps {
				if fs := sc.falsifiableFindings(st, read, "s"); len(fs) != 0 {
					t.Errorf("TP-FALSIFIABLE should be silent: %+v", fs)
				}
			}
		})
	}
	probed := StepBinding{Seq: 1, Operation: "PermitRead", Inputs: []TestArg{bob}, Expect: TestExpect{Result: `{"permitted":false}`}, Probes: []Probe{
		{For: "x", Component: "todosAccess", Operation: "PermitRead", Inputs: []TestArg{{Name: "owner", Value: lit(`"alice"`)}}, Expect: TestExpect{Result: `{"permitted":true}`}}}}
	if fs := sc.falsifiableFindings(probed, read, "s"); len(fs) == 0 {
		t.Errorf("a probe on a read-only step must be refused, which is why c3 does not name it")
	}
}
