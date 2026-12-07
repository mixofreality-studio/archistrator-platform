package testplan

import (
	"reflect"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// todomvcWithout is todomvc with the service contract of key removed: the state a project is in while
// one of its alternative Clients is not designed yet.
func todomvcWithout(t *testing.T, key string) methodcheck.Project {
	t.Helper()
	p := todomvc(t)
	if _, ok := p.ServiceContracts[key]; !ok {
		t.Fatalf("todomvc has no contract %s", key)
	}
	delete(p.ServiceContracts, key)
	return p
}

// observeReplies counts the ObserveReply obligations of os.
func observeReplies(os []Obligation) int {
	n := 0
	for _, o := range os {
		if _, ok := o.(ObserveReply); ok {
			n++
		}
	}
	return n
}

// The web app and the MCP App are alternatives of one act (n1a). Whichever of them has a contract first,
// the other's obligations, form and kill adequacy are the ones it has once both do: a sibling Client
// without a contract stays its own stimulus target, so it never takes the replies or turns the Manager
// call into the actor's stimulus. Every other contract's plan is unmoved too.
func TestAltClient_PlanIsInvariantToSiblingContract(t *testing.T) {
	full := todomvc(t)
	if n := observeReplies(must1(t, full, "todoMcpApp")); n != 31 {
		t.Fatalf("todoMcpApp has %d ObserveReply obligations with every contract, want 31", n)
	}
	for _, missing := range []string{"todoWebApp", "todoMcpApp"} {
		partial := todomvcWithout(t, missing)
		for _, key := range sortedKeys(partial.ServiceContracts) {
			if a, b := must1(t, full, key), must1(t, partial, key); !reflect.DeepEqual(a, b) {
				t.Errorf("without %s: %s's obligations move (%d ObserveReply, want %d)", missing, key, observeReplies(b), observeReplies(a))
			}
			if a, b := formOf(t, full, key), formOf(t, partial, key); a.Digest != b.Digest {
				t.Errorf("without %s: %s's form digest moves: %s, want %s", missing, key, b.Digest, a.Digest)
			}
		}
	}
	for _, c := range []struct{ surface, missing string }{{"todoMcpApp", ""}, {"todoMcpApp", "todoWebApp"}, {"todoWebApp", ""}, {"todoWebApp", "todoMcpApp"}} {
		p := full
		if c.missing != "" {
			p = todomvcWithout(t, c.missing)
		}
		a := NewAnalysis(p)
		fs := append(a.Unsatisfiable(ContractScope{Contract: c.surface}), a.Unsatisfiable(UIDesignScope{Surface: c.surface})...)
		if got := withCode(fs, CodeDiscNoKill); len(got) > 0 {
			t.Errorf("%s without %q: DISC-E/no-kill = %s, want none", c.surface, c.missing, renderFindings(got))
		}
	}
}

func must1(t *testing.T, p methodcheck.Project, key string) []Obligation {
	t.Helper()
	os, err := Obligations(p, key)
	if err != nil {
		t.Fatalf("Obligations(%s): %v", key, err)
	}
	return os
}
