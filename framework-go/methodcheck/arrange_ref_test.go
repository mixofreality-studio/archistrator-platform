package methodcheck

import (
	"encoding/json"
	"strings"
	"testing"
)

// arrange_ref_test.go: the "arrangeRef" argument value (ISS-042-1), the result of an earlier
// arrange contractCall of the same binding.

func arrangeRef(i int, path string) TestArgValue { return ArrangeRef{Arrange: i, Path: path} }

func TestBindings_ArrangeRefRoundTripsAndDecodesStrictly(t *testing.T) {
	raw, err := json.Marshal(ArrangeRef{Arrange: 1, Path: "id"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"kind":"arrangeRef","model":{"arrange":1,"path":"id"}}`; string(raw) != want {
		t.Fatalf("envelope = %s, want %s", raw, want)
	}
	back, err := UnmarshalTestArgValue(raw)
	if err != nil {
		t.Fatal(err)
	}
	if back != (ArrangeRef{Arrange: 1, Path: "id"}) || back.Kind() != TestArgArrangeRef {
		t.Fatalf("round trip = %#v", back)
	}
	_, err = UnmarshalTestArgValue([]byte(`{"kind":"arrangeRef","model":{"arrange":0,"path":"id","step":1}}`))
	if err == nil || !strings.Contains(err.Error(), `unknown field "step"`) {
		t.Fatalf("an undeclared field must be refused, got %v", err)
	}
}

// getOrder is an arrange call whose result is an Order {id, ...}.
func getOrder(orderID TestArgValue) ContractCall {
	return ContractCall{Component: "orderManager", Operation: "GetOrder", As: "customer",
		Inputs: []TestArg{{Name: "orderId", Value: orderID}}}
}

func argRefMessages(fs []Finding) []string {
	var out []string
	for _, f := range fs {
		if f.RuleID == ruleTPArgRef {
			out = append(out, f.Message)
		}
	}
	return out
}

func TestTP_ArgRef_ArrangeRefResolves(t *testing.T) {
	p := loadProject(t, "tp2_clean.json")
	b := binding(t, p, "billingManager", "process-order-P2")
	b.Arrange = []ArrangeCall{getOrder(lit("o-2")), getOrder(arrangeRef(0, "id"))}
	b.Steps[0].Inputs[0].Value = arrangeRef(0, "id")
	b.Steps[0].Probes[0].Inputs[0].Value = arrangeRef(1, "id")
	wantRules(t, runTP(t, p), ruleTPArgRef, 0)
	wantRules(t, runTP(t, p), ruleTPArrange, 0)
}

func TestTP_ArgRef_ArrangeRefRefusals(t *testing.T) {
	seed := SeedResource{Resource: "OrderDB", Fixture: json.RawMessage(goodSeed)}
	void := ContractCall{Component: "billingManager", Operation: "RecordPayment", As: "customer",
		Inputs: []TestArg{{Name: "invoiceId", Value: lit("inv-o-2")}, {Name: "amount", Value: lit("1")}}}
	cases := map[string]struct {
		arrange []ArrangeCall
		step    TestArgValue // nil keeps the fixture's literal
		want    string
	}{
		"arrange 0 reads arrange 1": {[]ArrangeCall{getOrder(arrangeRef(1, "id")), getOrder(lit("o-2"))}, nil, "refers to arrange 1, which does not run before it"},
		"an arrange reads itself":   {[]ArrangeCall{getOrder(lit("o-2")), getOrder(arrangeRef(1, "id"))}, nil, "refers to arrange 1, which does not run before it"},
		"a seedResource target":     {[]ArrangeCall{seed}, arrangeRef(0, "id"), "refers to arrange 0, a seedResource, which returns no result"},
		"index past the end":        {[]ArrangeCall{getOrder(lit("o-2"))}, arrangeRef(1, "id"), "refers to arrange 1, which this binding does not have (it has 1)"},
		"negative index":            {[]ArrangeCall{getOrder(lit("o-2"))}, arrangeRef(-1, "id"), "refers to arrange -1, which this binding does not have"},
		"bad path":                  {[]ArrangeCall{getOrder(lit("o-2"))}, arrangeRef(0, "owner"), `path "owner" does not resolve in the result of GetOrder`},
		"result-less operation":     {[]ArrangeCall{void}, arrangeRef(0, ""), "refers to the result of RecordPayment, which declares none"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := loadProject(t, "tp2_clean.json")
			b := binding(t, p, "billingManager", "process-order-P2")
			b.Arrange = c.arrange
			if c.step != nil {
				b.Steps[0].Inputs[0].Value = c.step
			}
			msgs := argRefMessages(runTP(t, p))
			if len(msgs) != 1 || !strings.Contains(msgs[0], c.want) {
				t.Fatalf("want one TP-ARG-REF saying %q, got %q", c.want, msgs)
			}
		})
	}
}

// An acceptance binding carries arrange too, and its arrangeRefs are held to the same rule.
func TestATP_ArrangeRefIsCheckedLikeAClientPlans(t *testing.T) {
	p := webProject(t)
	rec := p.PhaseArtifacts.AcceptancePlan
	for i := range rec.Bindings {
		b := &rec.Bindings[i]
		if b.Skip != nil || len(b.Steps) == 0 || len(b.Steps[0].Inputs) == 0 {
			continue
		}
		b.Steps[0].Inputs[0].Value = arrangeRef(len(b.Arrange), "id")
		msgs := argRefMessages(runATP(t, p))
		if len(msgs) != 1 || !strings.Contains(msgs[0], "which this binding does not have") {
			t.Fatalf("want one TP-ARG-REF, got %q", msgs)
		}
		return
	}
	t.Fatal("the fixture has no live acceptance binding with an input")
}

func TestTP_ProbeSelf_ComparesArrangeRefs(t *testing.T) {
	if !sameValue(arrangeRef(0, "id"), arrangeRef(0, "id")) {
		t.Error("equal arrangeRefs are the same value")
	}
	if sameValue(arrangeRef(0, "id"), arrangeRef(1, "id")) || sameValue(arrangeRef(0, "id"), ref(0, "id")) {
		t.Error("another arrange entry, or a step ref, is another value")
	}
}

// A Discard-first scenario acting on the todo an arrange call created is not inert (c2): the same
// zero-answering step on a literal id nothing handed out is.
func TestTP_NullSatisfied_ArrangeRefTargetIsNotInert(t *testing.T) {
	sc := todosScope(todosContract())
	discardFirst := func(target TestArgValue) ScenarioBinding {
		return ScenarioBinding{Arrange: recordArrange(), Steps: []StepBinding{
			todosStep(1, "Discard", `{"discarded":false}`, TestArg{Name: "todoId", Value: target}),
			recall(2, alphaList),
		}}
	}
	if fs := sc.nullSatisfiedFindings(discardFirst(lit(`"todo-not-in-list"`))); len(fs) != 1 {
		t.Fatalf("control: an unknown literal id fires, got %+v", fs)
	}
	if fs := sc.nullSatisfiedFindings(discardFirst(arrangeRef(0, "id"))); len(fs) != 0 {
		t.Errorf("an arrangeRef-ed target was created: %+v", fs)
	}
}
