package testplan

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// derivedMirrorErrors is the CONTRACT-OP-REACHED Errors the app raises over p's derived machine-client
// contracts, by key. The app derives each built machine client's contract when a Manager's is recorded
// (RecordMachineClientContracts): its operations are the Manager operations the views reach through the
// client (scenario.ManagerOpsThrough, Utilities left out), named as the client exposes them
// (scenario.ClientOpName); then CONTRACT-OP-REACHED judges them like any op. The platform derives no such
// contract, so the whole-document gate over p cannot see an op of one no stimulus into the client reaches:
// a remedy that draws a machine client's call into a Manager nobody asks the client for would pass gate 3
// and be refused at the app's Manager record. This models the derivation over p, so gate 3 judges it too:
// each client's contract family is replaced by its mirror, the scenarios derived again, and every mirrored
// op no stimulus into the client drives is an Error.
func derivedMirrorErrors(t *testing.T, p methodcheck.Project) map[string]string {
	t.Helper()
	sys, committed, err := p.System()
	if err != nil || !committed {
		return nil
	}
	in, err := methodcheck.ScenarioInput(p)
	if err != nil {
		t.Fatalf("scenario input: %v", err)
	}
	mirrors := map[string][]string{}
	for _, c := range sys.Components {
		if !isMachineSurface(c) || c.BuildStatus == "planned" || c.BuildStatus == "external" {
			continue
		}
		var ops []string
		for key, reached := range scenario.ManagerOpsThrough(in, c.ID) {
			if strings.EqualFold(contractLayerOf(p.ServiceContracts[key]), "utility") {
				continue
			}
			for _, op := range reached {
				ops = append(ops, op.Name())
			}
		}
		if len(ops) > 0 {
			slices.Sort(ops)
			mirrors[c.ID] = slices.Compact(ops)
		}
	}
	if len(mirrors) == 0 {
		return nil
	}
	contracts := maps.Clone(in.Contracts)
	for client, ops := range mirrors {
		maps.DeleteFunc(contracts, func(key string, sc scenario.Contract) bool {
			return slices.Contains([]string{scenario.Normalize(key), scenario.Normalize(sc.Component), scenario.Normalize(sc.FacetOf)}, scenario.Normalize(client))
		})
		mirror := scenario.Contract{Component: client, Client: true, Interface: client}
		for _, op := range ops {
			mirror.Ops = append(mirror.Ops, scenario.Op{Name: op})
		}
		contracts[client] = mirror
	}
	scns, err := scenario.Derive(scenario.Input{Diagrams: in.Diagrams, Views: in.Views, Actors: in.Actors, Contracts: contracts})
	if err != nil {
		t.Fatalf("deriving over the mirrored contracts: %v", err)
	}
	reached := map[string]bool{}
	for _, s := range scns {
		for _, st := range s.Stimuli {
			if st.Input.Op != "" {
				reached[scenario.Normalize(st.Input.To)+"."+st.Input.Op] = true
			}
		}
	}
	out := map[string]string{}
	for client, ops := range mirrors {
		for _, op := range ops {
			if !reached[scenario.Normalize(client)+"."+op] {
				k := fmt.Sprintf("[CONTRACT-OP-REACHED] (derived machine client %s) %s.%s", client, client, op)
				out[k] = k + ": the views reach the Manager op through the client, and no call into the client asks for it"
			}
		}
	}
	return out
}
