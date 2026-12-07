package methodcheck

import (
	"testing"
)

func TestUID_Role(t *testing.T) {
	d := todoDesign()
	wantRules(t, uiDesignFindings("billingManager", d), ruleUIDRole, 0)
	d.Screens[0].Elements[3].Role = "bttn"
	wantRules(t, uiDesignFindings("billingManager", d), ruleUIDRole, 1)
}

func TestUID_Name(t *testing.T) {
	d := todoDesign()
	wantRules(t, uiDesignFindings("billingManager", d), ruleUIDName, 0) // list has no name: allowed
	d.Screens[0].Elements[3].Name = ""                                  // a button must be named
	wantRules(t, uiDesignFindings("billingManager", d), ruleUIDName, 1)
}

func TestUID_IDUnique(t *testing.T) {
	d := todoDesign()
	wantRules(t, uiDesignFindings("billingManager", d), ruleUIDIDUnique, 0)
	d.Screens[1].Elements[0].ID = "todo-add" // duplicates across screens
	wantRules(t, uiDesignFindings("billingManager", d), ruleUIDIDUnique, 1)
}

func TestUID_Within(t *testing.T) {
	d := todoDesign()
	wantRules(t, uiDesignFindings("billingManager", d), ruleUIDWithin, 0)
	d.Screens[0].Elements[2].Within = "nowhere"
	wantRules(t, uiDesignFindings("billingManager", d), ruleUIDWithin, 1)
	d = todoDesign()
	d.Screens[0].Elements[2].Within = "active-title" // an element of another screen
	wantRules(t, uiDesignFindings("billingManager", d), ruleUIDWithin, 1)
}

// uidProject is the contract design with billingManager's UI design recorded; mutate edits that design
// before the project is checked.
func uidProject(t *testing.T, mutate func(d *UIDesignRecord)) Project {
	t.Helper()
	p := loadProject(t, "contract_design.json")
	d := todoDesign()
	if mutate != nil {
		mutate(&d)
	}
	p.PhaseArtifacts = &PhaseArtifacts{UIDesign: map[string]UIDesignRecord{"billingManager": d}}
	return p
}

// The UID record rules fire through the project check pipeline (ValidateProject), not only when
// uiDesignFindings is called directly.
func TestUID_RecordRulesRunInProjectCheck(t *testing.T) {
	cases := []struct {
		name   string
		rule   RuleID
		mutate func(d *UIDesignRecord)
	}{
		{"UID-ROLE", ruleUIDRole, func(d *UIDesignRecord) { d.Screens[0].Elements[3].Role = "bttn" }},
		{"UID-NAME", ruleUIDName, func(d *UIDesignRecord) { d.Screens[0].Elements[3].Name = "" }},
		{"UID-ID-UNIQUE", ruleUIDIDUnique, func(d *UIDesignRecord) { d.Screens[1].Elements[0].ID = "todo-add" }},
		{"UID-WITHIN", ruleUIDWithin, func(d *UIDesignRecord) { d.Screens[0].Elements[2].Within = "nowhere" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantRules(t, validated(t, uidProject(t, nil)), c.rule, 0)
			wantRules(t, validated(t, uidProject(t, c.mutate)), c.rule, 1)
		})
	}
}
