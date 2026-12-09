package migrate

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// Lost is one assertion of an old plan that no hole of the form can hold, so converting the plan drops it.
// An assertion whose hole the conversion lists (unfilled) is not lost: the engineer fills that hole. A
// lost one would vanish silently, so it is reported, and Tasks 6.10 and 6.12 name each in their commit
// bodies.
type Lost struct {
	Scenario string `json:"scenario"`
	Seq      int    `json:"seq,omitempty"` // 0: the whole binding
	What     string `json:"what"`
}

// LostAssertions is every assertion of the old plan (decoded as ConvertPlan decodes it) that the form has
// no hole for, in binding and step order:
//   - every assertion of a binding whose scenario the form does not have, or lays out no hole for (a
//     variant the platform skips, NoHost), skipped or not;
//   - every assertion of a step the form's scenario has no step of (that seq and op);
//   - a probe or a Before on a step with no effect hole;
//   - a browser step's shown screen when the step has no observable reply, and a step's expect when its
//     expect hole takes nothing.
//
// A binding's assertions are its steps' expects, probes and Befores and its arrange calls' Returns and
// Fails. Otherwise a skipped binding, or one of two bindings of a scenario, asserts nothing the
// conversion drops: the scenario's holes are listed instead.
func LostAssertions(old json.RawMessage, form testplan.PlanForm) ([]Lost, error) {
	plan, err := decodeFor(old, form)
	if err != nil {
		return nil, err
	}
	scenarios := map[string]testplan.ScenarioForm{}
	for _, sf := range form.Scenarios {
		scenarios[sf.ID] = sf
	}
	count := map[string]int{}
	for _, b := range plan.Bindings {
		count[b.Scenario]++
	}
	var out []Lost
	for _, b := range plan.Bindings {
		sf, inForm := scenarios[b.Scenario]
		out = append(out, lostOfBinding(sf, inForm, b, count[b.Scenario] == 1)...)
	}
	return out, nil
}

// lostOfBinding is what one binding loses: all of it when the form has no scenario sf or no hole in it;
// else, for a live binding alone for its scenario, what its steps lose.
func lostOfBinding(sf testplan.ScenarioForm, inForm bool, b oldBinding, alone bool) []Lost {
	n := bindingAssertions(b)
	whole := func(why string) []Lost {
		return []Lost{{Scenario: b.Scenario, What: fmt.Sprintf("binding: %d assertions; the form %s %s", n, why, b.Scenario)}}
	}
	switch {
	case !inForm && n > 0:
		return whole("has no scenario")
	case !inForm:
		return nil
	case !hasHoles(sf) && n > 0:
		return whole("lays out no hole for scenario")
	case b.Skip == nil && alone: // a holeless scenario's binding here asserts nothing
		return lostInBinding(sf, b)
	}
	return nil
}

// hasHoles: the scenario has a hole that takes a fill.
func hasHoles(sf testplan.ScenarioForm) bool {
	return slices.ContainsFunc(testplan.ScenarioHoles(sf), func(h testplan.Hole) bool { return len(h.Accepts) > 0 })
}

func lostInBinding(sf testplan.ScenarioForm, b oldBinding) []Lost {
	steps := stepsBySeq(b.Steps) // a seq two old steps share is listed, not lost
	var out []Lost
	for _, st := range b.Steps {
		if _, one := steps[st.Seq]; !one {
			continue
		}
		i := slices.IndexFunc(sf.Steps, func(fs testplan.StepForm) bool { return fs.Seq == st.Seq })
		if i < 0 || sf.Steps[i].Op != st.Operation {
			if n := stepAssertions(st); n > 0 {
				out = append(out, Lost{Scenario: sf.ID, Seq: st.Seq, What: fmt.Sprintf("step %s: %d assertions; the form has no step s%d of %s", st.Operation, n, st.Seq, st.Operation)})
			}
			continue
		}
		out = append(out, lostInStep(sf.ID, sf.Steps[i], st)...)
	}
	return out
}

func lostInStep(scn string, fs testplan.StepForm, st oldStep) []Lost {
	var out []Lost
	lose := func(what string) { out = append(out, Lost{Scenario: scn, Seq: st.Seq, What: what}) }
	browser := slices.ContainsFunc(fs.Inputs, func(h testplan.Hole) bool { return h.Kind == testplan.HoleKindAct })
	observable := slices.ContainsFunc(fs.Replies, func(h testplan.Hole) bool { return slices.Contains(h.Accepts, testplan.FillUIObservations) })
	switch {
	case st.Expect == nil:
	case browser && !observable:
		lose("expect: the screen the step shows; the step has no observable reply")
	case !browser && len(fs.Expect.Accepts) == 0:
		lose("expect: the step's expect hole takes nothing")
	}
	if fs.Effect != nil {
		return out
	}
	for _, pr := range st.Probes {
		lose(fmt.Sprintf("probe %s.%s (for %s): the step has no effect hole", pr.Component, pr.Operation, pr.For))
	}
	if st.Before != nil {
		lose("before: the step has no effect hole")
	}
	return out
}

// bindingAssertions counts a binding's assertions: its steps', and each arrange call's Returns or Fails.
func bindingAssertions(b oldBinding) int {
	n := 0
	for _, st := range b.Steps {
		n += stepAssertions(st)
	}
	for _, a := range b.Arrange {
		if cc, isCall := a.(oldContractCall); isCall && !assertsOnlySuccess(cc.Expect) {
			n++
		}
	}
	return n
}

// stepAssertions counts a step's assertions: its expect, its probes and its Before.
func stepAssertions(st oldStep) int {
	n := len(st.Probes)
	if st.Expect != nil {
		n++
	}
	if st.Before != nil {
		n++
	}
	return n
}
