package testplan

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// RUN-047 review round 4 (B1): k1, a Fails, is an honest kill only where some scenario of the op can
// honestly be expected to fail: a decision the subject can affect splits the path at the step (one side
// refuses), the step takes a minted id it can be given unminted (a not-found refusal, N1), or the env
// offers a failNext on a call the step makes. A declared error alone is no failure branch.

const ownSnapshotPath = "../../framework-go-app-generator/testdata/archistrator.own.project.json"

// TestK1_DeclaredErrorIsNoFailureBranch: the keptAt kit with RecordTodo declaring an error. No scenario of
// RecordTodo can honestly fail (every path records a todo), and its probe echoes nothing it wrote: the
// design admits no honest kill, so DISC-E/no-kill, not a remedy to assert a Fails on a success path.
func TestK1_DeclaredErrorIsNoFailureBranch(t *testing.T) {
	p := withTodoDef(t, withTodosOps(t, func(ops map[string]*methodcheck.ContractOperation) {
		keyedByID(ops["RetrieveList"])
		keyedByID(ops["RetrieveItemsLeft"])
	}), `{"type":"object","properties":{"id":{"$ref":"#/$defs/TodoId"},"keptAt":{"type":"string"}},"required":["id","keptAt"]}`)
	fs := Unsatisfiable(p, ContractScope{Contract: todosKey})
	if !slices.ContainsFunc(fs, func(f Finding) bool { return f.Code == CodeDiscNoKill && strings.Contains(f.Message(), "RecordTodo") }) {
		t.Fatalf("Unsatisfiable = %s, want DISC-E/no-kill on RecordTodo", renderFindings(fs))
	}
}

// TestGate1_EveryAdmittedContractHasAKillingWitness (gate gap): on the own snapshot, every recorded run
// fixture and todomvc, every contract Unsatisfiable admits has a witness that passes Check with every op
// it owes a Kill killed (∃ ⇒ ∀ on real designs, not only the kits).
func TestGate1_EveryAdmittedContractHasAKillingWitness(t *testing.T) {
	subjects := map[string]methodcheck.Project{
		"own":     loadProjectFile(t, ownSnapshotPath),
		"todomvc": loadProjectFile(t, todomvcPath),
	}
	files, err := filepath.Glob(filepath.Join("testdata", "recorded", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		subjects["recorded/"+filepath.Base(f)] = loadKit(t, filepath.Join("recorded", filepath.Base(f)))
	}
	witnessed := 0
	for _, name := range sortedKeys(subjects) {
		p := subjects[name]
		arch := Unsatisfiable(p, ArchitectureScope{})
		for _, key := range sortedKeys(p.ServiceContracts) {
			if len(Unsatisfiable(p, ContractScope{Contract: key})) > 0 {
				continue
			}
			r, err := Witness(p, key)
			var unsat ErrUnsatisfiable
			if errors.As(err, &unsat) && slices.ContainsFunc(unsat.Findings, func(f Finding) bool {
				return slices.ContainsFunc(arch, func(a Finding) bool { return a.Code == f.Code })
			}) {
				continue // refused for an architecture finding (a drawing the contract scope does not show)
			}
			if err != nil {
				t.Errorf("%s/%s: admitted, and Witness fails: %v", name, key, err)
				continue
			}
			witnessed++
			if fs := checkRecord(t, p, key, r, CheckOptions{}); len(fs) > 0 {
				t.Errorf("%s/%s: witness findings %s", name, key, renderFindings(fs))
			}
			verdicts, err := KillVerdicts(p, key, r)
			if err != nil {
				t.Fatal(err)
			}
			for _, op := range sortedKeys(verdicts) {
				if !verdicts[op] {
					t.Errorf("%s/%s: the witness kills no %s", name, key, op)
				}
			}
		}
	}
	if witnessed < 10 {
		t.Fatalf("only %d contracts witnessed: vacuous", witnessed)
	}
}

// TestK1_PlanRemedyOffersNoFailsOnASuccessPath: RecordTodo declares an error and no step on it can
// honestly fail; the design is killable (k3′ through its own-result probe). A plan whose probe states
// nothing the step wrote is DISC/kill, and its remedies never suggest a Fails there; the witness writes no
// Fails on RecordTodo either.
func TestK1_PlanRemedyOffersNoFailsOnASuccessPath(t *testing.T) {
	p := withTodosOps(t, func(ops map[string]*methodcheck.ContractOperation) {
		ops["RecordTodo"].Error = true
		keyedByID(ops["RetrieveList"])
		keyedByID(ops["RetrieveItemsLeft"])
	})
	if fs := Unsatisfiable(p, ContractScope{Contract: todosKey}); len(fs) != 0 {
		t.Fatalf("Unsatisfiable = %s, want none (k3′ is honest here)", renderFindings(fs))
	}
	r := witnessOf(t, p, todosKey)
	f := formOf(t, p, todosKey)
	for _, s := range stepsOn(f, "RecordTodo") {
		if _, fails := r.Holes[s.st.Expect.ID].(Fails); fails {
			t.Fatalf("the witness expects %s to fail on a success path", s.st.Expect.ID)
		}
	}
	for _, s := range stepsOn(f, "RecordTodo") {
		ch, ok := r.Holes[s.st.Effect.ID].(Choose)
		if !ok {
			continue
		}
		for id, fill := range ch.Holes {
			if _, ok := fill.(Returns); ok && strings.HasSuffix(string(id), "/expect") {
				ch.Holes[id] = returnsOf(`{"todos":[{"done":true}]}`)
			}
		}
		r.Holes[s.st.Effect.ID] = ch
	}
	fs := checkRecord(t, p, todosKey, r, CheckOptions{})
	i := slices.IndexFunc(fs, func(f Finding) bool { return f.Code == CodeDiscKill && strings.Contains(f.Message(), "RecordTodo") })
	if i < 0 {
		t.Fatalf("findings = %s, want DISC/kill on RecordTodo", renderFindings(fs))
	}
	if strings.Contains(fs[i].Message(), "a Fails") {
		t.Errorf("DISC/kill message suggests a Fails on a success path: %s", fs[i].Message())
	}
	for _, rm := range fs[i].Remedies() {
		if fh, ok := rm.(FillHole); ok && strings.Contains(fh.Constraint, "Fails") {
			t.Errorf("remedy %v suggests a Fails on a success path", fh)
		}
	}
}
