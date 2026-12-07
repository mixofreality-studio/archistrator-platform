package testplan

import (
	"errors"
	"fmt"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// UIJudge is Check's VALUE/ui-target judgment of a UIActions or UIObservations fill of a step that lands
// on contract (StepForm.Contract; "" for the plan's own): nil exactly when every target resolves in that
// surface's UI design with a role that fits. Any other fill is no UI fill and is refused. It lets the
// old-plan converter (migrate.ConvertPlan), which holds only the form, put UI values only where Check
// admits them.
type UIJudge func(contract string, fill Fill) error

// UITargets is the UIJudge of the plan of contract key of project p, judging as Check does (the plan's
// own surface's UI design, or that of the contract an acceptance step lands on).
func UITargets(p methodcheck.Project, key string) UIJudge {
	d := newDesign(p)
	own := surfaceDesigns(d, key)
	return func(contract string, fill Fill) error {
		designs := own
		if contract != "" && contract != key {
			designs = surfaceDesigns(d, contract)
		}
		switch v := fill.(type) {
		case UIActions:
			return actionsFault(designs, v)
		case UIObservations:
			return observationsFault(designs, v)
		case Literal, Ref, Omit, Returns, Fails, Succeeds, Choose, Principal, Setup, Env, Subjects:
		}
		return fmt.Errorf("a %s fill has no UI targets", fill.kind())
	}
}

// actionsFault is Check's uiActions judgment (check.go) as an error.
func actionsFault(designs []methodcheck.UIDesignRecord, v UIActions) error {
	if len(v.Items) == 0 {
		return errors.New("a browser step needs at least one action")
	}
	var c checker
	for i, a := range v.Items {
		if why, bad := c.actionTarget(designs, a); bad {
			return fmt.Errorf("action %d (%s): %s", i+1, a.Kind(), why)
		}
	}
	return nil
}

// observationsFault is Check's uiObservations judgment (check.go) as an error.
func observationsFault(designs []methodcheck.UIDesignRecord, v UIObservations) error {
	if len(v.Items) == 0 {
		return errors.New("a reply needs at least one observation")
	}
	var c checker
	for i, o := range v.Items {
		if why, bad := c.observableTarget(designs, o); bad {
			return fmt.Errorf("observation %d (%s): %s", i+1, o.Kind(), why)
		}
	}
	return nil
}
