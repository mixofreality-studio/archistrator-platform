package methodcheck

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// SYS-RESOURCE-UNREAD and TP-OP-OBSERVABLE: a Resource that is written and never read, and
// the ResourceAccess op whose scenario expects outputs nothing can read back (RUN-032).

// unreadSystem is the RUN-032 shape: a Manager announces through a ResourceAccess into a
// Resource nothing reads.
func unreadSystem(t *testing.T, label string) (System, Component, Component, Component) {
	t.Helper()
	mgr := comp(t, "ListManager", kindManager)
	ra := comp(t, "ViewNoticeAccess", kindResourceAccess)
	res := comp(t, "ViewNoticeChannel", kindResource)
	s := System{
		Components: []Component{mgr, ra, res},
		Relationships: []Relationship{
			{From: mgr.ID, To: ra.ID, Mode: modeSync, Label: "announceListChanged(owner)"},
			{From: ra.ID, To: res.ID, Mode: modeSync},
		},
		DynamicViews: []DynamicView{{UseCaseID: "uc", Key: "uc1", Steps: []CallStep{{Calls: []TraceCall{
			{From: mgr.ID, To: ra.ID, Mode: modeSync, Label: label},
			{From: ra.ID, To: res.ID, Mode: modeSync},
		}}}}},
	}
	return s, mgr, ra, res
}

func TestSysResourceUnread(t *testing.T) {
	cases := []struct {
		name  string
		label string
		edit  func(s *System, mgr, ra, res Component)
		want  int
	}{
		{"RUN-032 shape fires", "announceListChanged(owner)", nil, 1},
		{"bare trailing arrow does not count", "announceListChanged(owner) →", nil, 1},
		{"arrow inside brackets does not count", "announceListChanged(owner → x)", nil, 1},
		{"store read label is clean", "recallList(owner) → todos", nil, 0},
		{"second call reads", "announceListChanged(owner)", func(s *System, mgr, ra, res Component) {
			s.DynamicViews[0].Steps[0].Calls = append(s.DynamicViews[0].Steps[0].Calls,
				TraceCall{From: mgr.ID, To: ra.ID, Mode: modeSync, Label: "getPendingNotices(owner) → notices"})
		}, 0},
		{"relationship out of the resource is not a read", "announceListChanged(owner)", func(s *System, mgr, ra, res Component) {
			web := comp(t, "WebApp", kindClient)
			s.Components = append(s.Components, web)
			s.Relationships = append(s.Relationships, Relationship{From: res.ID, To: web.ID, Mode: modeEventPubSub})
		}, 1},
		{"client subscription into the resource is not a read", "announceListChanged(owner)", func(s *System, mgr, ra, res Component) {
			web := comp(t, "WebApp", kindClient)
			s.Components = append(s.Components, web)
			s.Relationships = append(s.Relationships, Relationship{From: web.ID, To: res.ID, Mode: modeEventPubSub})
		}, 1},
		{"encapsulates note does not discharge", "announceListChanged(owner)", func(s *System, mgr, ra, res Component) {
			s.Components[2].Encapsulates = "read later by the web app"
		}, 1},
		{"a read through a second RA over a different Resource does not discharge", "announceListChanged(owner)", func(s *System, mgr, ra, res Component) {
			// RUN-032: list-manager recalls through list-access into todos while
			// view-notice-channel is still never read.
			la := comp(t, "ListAccess", kindResourceAccess)
			todos := comp(t, "Todos", kindResource)
			s.Components = append(s.Components, la, todos)
			s.Relationships = append(s.Relationships, Relationship{From: mgr.ID, To: la.ID, Mode: modeSync, Label: "recallList(owner)"}, Relationship{From: la.ID, To: todos.ID, Mode: modeSync})
			s.DynamicViews[0].Steps[0].Calls = append(s.DynamicViews[0].Steps[0].Calls,
				TraceCall{From: mgr.ID, To: la.ID, Mode: modeSync, Label: "recallList(owner) → todos"},
				TraceCall{From: la.ID, To: todos.ID, Mode: modeSync})
		}, 1},
		{"findX with a result is not a read", "findShowingSurfaces(owner) → surfaces", nil, 1},
		{"pickUpX with a result is not a read", "pickUpTodo → y", nil, 1},
		{"getX with a result reads", "getTodo(owner) → y", nil, 0},
		{"recallX with a result reads", "recallTodo(owner) → y", nil, 0},
		{"a read among alternatives reads", "markTodo(owner) | listTodos(owner) → y", nil, 0},
		{"no dynamic views is silent", "announceListChanged(owner)", func(s *System, mgr, ra, res Component) {
			s.DynamicViews = nil
		}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, mgr, ra, res := unreadSystem(t, tc.label)
			if tc.edit != nil {
				tc.edit(&s, mgr, ra, res)
			}
			fs := resourceUnread(s)
			wantRules(t, fs, ruleSysResourceUnread, tc.want)
			for _, f := range fs {
				if f.Severity != SeverityError {
					t.Errorf("severity = %v, want error", f.Severity)
				}
			}
		})
	}
}

// TestSysResourceUnreadReachesArchitectureGate pins the wiring: the architecture gate
// (validateArchitecture, which putDraftModel and the CI validate run) refuses the RUN-032
// shape with exactly one SYS-RESOURCE-UNREAD Error, and admits the same design once
// something reads the Resource.
func TestSysResourceUnreadReachesArchitectureGate(t *testing.T) {
	s, mgr, ra, _ := unreadSystem(t, "announceListChanged(owner)")
	res, err := validateArchitecture(s, CoreUseCases{})
	if err != nil {
		t.Fatal(err)
	}
	wantRules(t, res.Findings, ruleSysResourceUnread, 1)
	for _, f := range res.Findings {
		if f.RuleID == ruleSysResourceUnread && f.Severity != SeverityError {
			t.Errorf("severity = %v, want error", f.Severity)
		}
	}

	s.DynamicViews[0].Steps[0].Calls = append(s.DynamicViews[0].Steps[0].Calls,
		TraceCall{From: mgr.ID, To: ra.ID, Mode: modeSync, Label: "getPendingNotices(owner) → notices"})
	res2, err := validateArchitecture(s, CoreUseCases{})
	if err != nil {
		t.Fatal(err)
	}
	wantRules(t, res2.Findings, ruleSysResourceUnread, 0)
}

// observableProject adds to tp_clean a ResourceAccess "orderAccess" over a Resource, called
// by orderManager in uc1's first step, so the stimulus into it carries the expected output.
func observableProject(t *testing.T, ops []ContractOperation, other bool, otherContract bool) Project {
	t.Helper()
	p := loadProject(t, "tp_clean.json")
	setSlotModel(t, p, kindSystem, func(m map[string]any) {
		comps := m["components"].([]any)
		add := func(id, name, kind, layer string) {
			comps = append(comps, map[string]any{"id": id, "name": name, "kind": kind, "layer": layer, "encapsulates": "x"})
		}
		add("order-access", "OrderAccess", kindResourceAccess, layerResourceAccess)
		add("order-store", "OrderStore", kindResource, "resource")
		rels := m["relationships"].([]any)
		rel := func(from, to string) {
			rels = append(rels, map[string]any{"from": from, "to": to, "mode": modeSync, "label": ""})
		}
		rel("order-manager", "order-access")
		rel("order-access", "order-store")
		if other {
			add("audit-access", "AuditAccess", kindResourceAccess, layerResourceAccess)
			rel("audit-access", "order-store")
		}
		m["components"], m["relationships"] = comps, rels
		for _, v := range m["dynamicViews"].([]any) {
			view := v.(map[string]any)
			if view["key"] != "uc1" {
				continue
			}
			step := view["steps"].([]any)[0].(map[string]any)
			step["calls"] = append(step["calls"].([]any), map[string]any{"from": "order-manager", "to": "order-access", "mode": modeSync, "label": "AnnounceOrder(owner)"})
		}
	})
	p.ServiceContracts["orderAccess"] = ServiceContract{
		Component: "orderAccess", Layer: "ResourceAccess",
		Interface: ContractInterface{Name: "OrderAccess", Layer: "ResourceAccess", Operations: ops},
	}
	performedBy(t, p, "inv-req", "order-access")
	if other && otherContract {
		p.ServiceContracts["auditAccess"] = ServiceContract{
			Component: "auditAccess", Layer: "ResourceAccess",
			Interface: ContractInterface{Name: "AuditAccess", Layer: "ResourceAccess", Operations: []ContractOperation{
				{Name: "Recall", Params: []ContractParam{}, Result: json.RawMessage(`{"type":"string"}`), ReadOnly: true},
			}},
		}
	}
	return p
}

var (
	voidAnnounce   = ContractOperation{Name: "AnnounceOrder", Params: []ContractParam{{Name: "owner", Schema: json.RawMessage(`{"type":"string"}`)}}}
	pendingNotices = ContractOperation{Name: "PendingNotices", Params: []ContractParam{}, Result: json.RawMessage(`{"type":"string"}`)}
)

func TestTP_OpObservable(t *testing.T) {
	// The projection must give the void op a stimulus that expects something, or the
	// cases below prove nothing.
	base := observableProject(t, []ContractOperation{voidAnnounce}, false, false)
	if fs := runTP(t, base); !hasRuleFindings(fs, ruleTPOpObservable) {
		t.Fatalf("void RA op with expected outputs must fire TP-OP-OBSERVABLE:\n%s", dumpFindings(fs))
	}
	cases := []struct {
		name  string
		build func() Project
		want  int
	}{
		{"only a void op", func() Project { return base }, 1},
		{"same contract has a result op", func() Project {
			return observableProject(t, []ContractOperation{voidAnnounce, pendingNotices}, false, false)
		}, 1},
		{"same contract has a readOnly result op", func() Project {
			ro := pendingNotices
			ro.ReadOnly = true
			return observableProject(t, []ContractOperation{voidAnnounce, ro}, false, false)
		}, 0},
		{"another RA over the Resource has only a result-returning write", func() Project {
			p := observableProject(t, []ContractOperation{voidAnnounce}, true, true)
			sc := p.ServiceContracts["auditAccess"]
			sc.Interface.Operations[0].ReadOnly = false
			p.ServiceContracts["auditAccess"] = sc
			return p
		}, 1},
		{"same contract has a readOnly op", func() Project {
			ro := ContractOperation{Name: "Peek", Params: []ContractParam{}, ReadOnly: true}
			return observableProject(t, []ContractOperation{voidAnnounce, ro}, false, false)
		}, 0},
		{"another RA over the Resource has a reader", func() Project {
			return observableProject(t, []ContractOperation{voidAnnounce}, true, true)
		}, 0},
		{"another RA is uncontracted: no prediction", func() Project {
			return observableProject(t, []ContractOperation{voidAnnounce}, true, false)
		}, 0},
		{"the op declares a result", func() Project {
			op := voidAnnounce
			op.Result = json.RawMessage(`{"type":"string"}`)
			return observableProject(t, []ContractOperation{op}, false, false)
		}, 1},
		{"a Manager with only void ops whose callee has a reader is silent", func() Project {
			p := loadProject(t, "tp_clean.json")
			setSlotModel(t, p, kindSystem, func(m map[string]any) {
				m["relationships"] = append(m["relationships"].([]any), map[string]any{"from": "order-manager", "to": "billing-manager", "mode": modeSync, "label": ""})
			})
			sc := p.ServiceContracts["orderManager"]
			for i := range sc.Interface.Operations {
				sc.Interface.Operations[i].Result, sc.Interface.Operations[i].ReadOnly = nil, false
			}
			p.ServiceContracts["orderManager"] = sc
			return p
		}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := runTP(t, tc.build())
			wantRules(t, fs, ruleTPOpObservable, tc.want)
			assertObservableMessage(t, fs)
		})
	}
	t.Run("silent before the architecture is committed", func(t *testing.T) {
		p := observableProject(t, []ContractOperation{voidAnnounce}, false, false)
		uncommit(t, p, kindSystem)
		wantRules(t, runTP(t, p), ruleTPOpObservable, 0)
	})
}

// assertObservableMessage pins the TP-OP-OBSERVABLE wording: it names readOnly, and neither
// returns-nothing nor a receipt is offered as a remedy.
func assertObservableMessage(t *testing.T, fs []Finding) {
	t.Helper()
	for _, f := range fs {
		if f.RuleID != ruleTPOpObservable {
			continue
		}
		if !strings.Contains(f.Message, "readOnly") || strings.Contains(f.Message, "receipt from") || strings.Contains(f.Message, "returns nothing") {
			t.Errorf("message = %q, want it to name readOnly and not offer a receipt or say returns nothing", f.Message)
		}
	}
}

// performedBy puts uc1's activity node in component's lane, so that component performs what the
// node observes (the performer rule) and the stimulus into it owes the observation. A call that
// merely trails the step owes nothing.
func performedBy(t *testing.T, p Project, node, component string) {
	t.Helper()
	found := false
	setSlotModel(t, p, kindCoreUseCases, func(m map[string]any) {
		for _, d := range m["decisions"].([]any) {
			activity := d.(map[string]any)["useCase"].(map[string]any)["activity"].(map[string]any)
			for _, n := range activity["nodes"].([]any) {
				if nm := n.(map[string]any); nm["id"] == node {
					nm["roleName"], found = component, true
				}
			}
		}
	})
	if !found {
		t.Fatalf("no activity node %s", node)
	}
}

// busProject is trailingBusProject where the bus performs the observed state: the RUN-035 shape.
func busProject(t *testing.T, kind, layer string, ops []ContractOperation) Project {
	t.Helper()
	p := trailingBusProject(t, kind, layer, ops)
	performedBy(t, p, "inv-req", "message-bus")
	return p
}

// TestTP_OpObservableTrailingPublish pins ISS-044-1: a void publish that only trails the step
// inherits nothing of the Manager's observations, so nothing is owed by it.
func TestTP_OpObservableTrailingPublish(t *testing.T) {
	p := trailingBusProject(t, kindUtility, layerUtility, []ContractOperation{voidPublish})
	wantRules(t, runTP(t, p), ruleTPOpObservable, 0)
}

// trailingBusProject adds to tp_clean a non-RA component (kind/layer given) with contract key
// "messageBus", called by orderManager at the end of uc1's first step.
func trailingBusProject(t *testing.T, kind, layer string, ops []ContractOperation) Project {
	t.Helper()
	p := loadProject(t, "tp_clean.json")
	setSlotModel(t, p, kindSystem, func(m map[string]any) {
		comps := m["components"].([]any)
		comps = append(comps, map[string]any{"id": "message-bus", "name": "MessageBus", "kind": kind, "layer": layer, "encapsulates": "x"})
		rels := m["relationships"].([]any)
		rels = append(rels, map[string]any{"from": "order-manager", "to": "message-bus", "mode": modeSync, "label": ""})
		m["components"], m["relationships"] = comps, rels
		for _, v := range m["dynamicViews"].([]any) {
			view := v.(map[string]any)
			if view["key"] != "uc1" {
				continue
			}
			step := view["steps"].([]any)[0].(map[string]any)
			step["calls"] = append(step["calls"].([]any), map[string]any{"from": "order-manager", "to": "message-bus", "mode": modeSync, "label": "Publish(announcement)"})
		}
	})
	p.ServiceContracts["messageBus"] = ServiceContract{
		Component: "messageBus", Layer: layer,
		Interface: ContractInterface{Name: "MessageBus", Layer: layer, Operations: ops},
	}
	return p
}

var voidPublish = ContractOperation{Name: "Publish", Params: []ContractParam{{Name: "announcement", Schema: json.RawMessage(`{"type":"string"}`)}}}

// TestTP_OpObservableNonRA pins TP-OP-OBSERVABLE for a contracted component that is not a
// ResourceAccess (RUN-035): its observers are only its own contract's ops.
func TestTP_OpObservableNonRA(t *testing.T) {
	receipt := voidPublish
	receipt.Result = json.RawMessage(`{"type":"string"}`)
	drain := ContractOperation{Name: "Drain", Params: []ContractParam{}, ReadOnly: true}
	cases := []struct {
		name        string
		kind, layer string
		ops         []ContractOperation
		want        int
	}{
		{"utility with only void Publish", kindUtility, layerUtility, []ContractOperation{voidPublish}, 1},
		{"engine with only void Publish", kindEngine, layerEngine, []ContractOperation{voidPublish}, 1},
		{"utility plus a readOnly op", kindUtility, layerUtility, []ContractOperation{voidPublish, drain}, 0},
		{"Publish returns a receipt", kindUtility, layerUtility, []ContractOperation{receipt}, 1},
		{"Publish returns a receipt plus a readOnly Drain", kindUtility, layerUtility, []ContractOperation{receipt, drain}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := runTP(t, busProject(t, tc.kind, tc.layer, tc.ops))
			wantRules(t, fs, ruleTPOpObservable, tc.want)
			assertObservableMessage(t, fs)
			for _, f := range fs {
				if f.RuleID == ruleTPOpObservable && (f.Severity != SeverityError || !strings.Contains(f.Message, "messageBus.Publish")) {
					t.Errorf("finding = %+v, want an Error naming messageBus.Publish", f)
				}
			}
		})
	}
	// ISS-044-2 (RUN-044): Publish + readOnly Subscribe has no probeable observer.
	subscribe := ContractOperation{Name: "Subscribe", Params: []ContractParam{}, ReadOnly: true, Result: json.RawMessage(`{"type":"string"}`)}
	getSequence := ContractOperation{Name: "GetSequence", Params: []ContractParam{}, ReadOnly: true, Result: json.RawMessage(`{"type":"integer"}`)}
	t.Run("a utility whose only reader is a Subscribe long poll fires", func(t *testing.T) {
		fs := runTP(t, busProject(t, kindUtility, layerUtility, []ContractOperation{voidPublish, subscribe}))
		wantRules(t, fs, ruleTPOpObservable, 1)
		assertObservableMessage(t, fs)
		for _, f := range fs {
			if f.RuleID != ruleTPOpObservable {
				continue
			}
			if f.Severity != SeverityError || !strings.Contains(f.Message, "messageBus.Publish") || strings.Contains(f.Message, "messageBus.Subscribe") {
				t.Errorf("finding = %+v, want an Error for Publish only", f)
			}
			for _, want := range []string{"non-blocking", "getSequence", "long poll", "TP-PROBE-POLLING"} {
				if !strings.Contains(f.Message, want) {
					t.Errorf("message %q lacks %q", f.Message, want)
				}
			}
		}
	})
	t.Run("a non-blocking read a dynamic view calls clears it", func(t *testing.T) {
		p := busProject(t, kindUtility, layerUtility, []ContractOperation{voidPublish, subscribe, getSequence})
		setSlotModel(t, p, kindSystem, addBusCall("getSequence(owner) → seq"))
		wantRules(t, runTP(t, p), ruleTPOpObservable, 0)
	})
	t.Run("a Manager whose reachable components all lack a reader fires", func(t *testing.T) {
		p := loadProject(t, "tp_clean.json")
		for k, sc := range p.ServiceContracts {
			for i := range sc.Interface.Operations {
				sc.Interface.Operations[i].Result, sc.Interface.Operations[i].ReadOnly = nil, false
			}
			p.ServiceContracts[k] = sc
		}
		found := false
		for _, f := range runTP(t, p) {
			found = found || (f.RuleID == ruleTPOpObservable && strings.Contains(f.Message, "orderManager."))
		}
		if !found {
			t.Error("want a TP-OP-OBSERVABLE finding naming orderManager when no reachable component observes")
		}
	})
	// downstream builds busProject(void Publish) and chains the given (id, kind, ops) components
	// after message-bus; a nil ops means the component stays uncontracted.
	type hop struct {
		id, key, kind, layer string
		ops                  []ContractOperation
	}
	downstream := func(t *testing.T, hops []hop) Project {
		p := busProject(t, kindUtility, layerUtility, []ContractOperation{voidPublish})
		setSlotModel(t, p, kindSystem, func(m map[string]any) {
			prev := "message-bus"
			for _, h := range hops {
				m["components"] = append(m["components"].([]any), map[string]any{"id": h.id, "name": h.id, "kind": h.kind, "layer": h.layer, "encapsulates": "x"})
				m["relationships"] = append(m["relationships"].([]any), map[string]any{"from": prev, "to": h.id, "mode": modeSync, "label": ""})
				prev = h.id
			}
		})
		for _, h := range hops {
			if h.ops != nil {
				p.ServiceContracts[h.key] = ServiceContract{Component: h.key, Layer: h.layer, Interface: ContractInterface{Name: h.key, Layer: h.layer, Operations: h.ops}}
			}
		}
		return p
	}
	t.Run("a void bus whose only downstream component is uncontracted: no prediction", func(t *testing.T) {
		p := downstream(t, []hop{{id: "sink-engine", key: "sinkEngine", kind: kindEngine, layer: layerEngine}})
		wantRules(t, runTP(t, p), ruleTPOpObservable, 0)
	})
	t.Run("a void bus reaches a reader through a void Engine", func(t *testing.T) {
		read := ContractOperation{Name: "Read", Params: []ContractParam{}, ReadOnly: true}
		p := downstream(t, []hop{
			{id: "sink-engine", key: "sinkEngine", kind: kindEngine, layer: layerEngine, ops: []ContractOperation{{Name: "Apply", Params: []ContractParam{}}}},
			{id: "sink-access", key: "sinkAccess", kind: kindResourceAccess, layer: layerResourceAccess, ops: []ContractOperation{read}},
		})
		wantRules(t, runTP(t, p), ruleTPOpObservable, 0)
	})
	t.Run("a downstream Subscribe-only contract does not observe", func(t *testing.T) {
		p := downstream(t, []hop{{id: "sink-utility", key: "sinkUtility", kind: kindUtility, layer: layerUtility,
			ops: []ContractOperation{{Name: "Subscribe", Params: []ContractParam{}, ReadOnly: true}}}})
		if !slices.ContainsFunc(runTP(t, p), func(f Finding) bool {
			return f.RuleID == ruleTPOpObservable && strings.Contains(f.Message, "messageBus.Publish")
		}) {
			t.Error("want TP-OP-OBSERVABLE for messageBus.Publish")
		}
	})
	t.Run("void op whose scenarios expect nothing is silent", func(t *testing.T) {
		sc := ServiceContract{Interface: ContractInterface{Name: "MessageBus", Operations: []ContractOperation{voidPublish}}}
		projected := []scenario.Scenario{{ID: "S1", Stimuli: []scenario.Stimulus{{Seq: 1, Input: scenario.InputEv{Kind: "call", Op: "Publish"}}}}}
		if fs := ownContractObservableFindings(Project{}, System{}, Component{}, sc, "messageBus", projected); len(fs) != 0 {
			t.Errorf("findings = %v, want none", fs)
		}
	})
}

// TestSysResourceUnreadTaughtFixesStayLegal pins that the two relationship shapes that once
// counted as reads are refused by the architecture gate as a whole, with the layer-rule
// Errors, and that SYS-RESOURCE-UNREAD still fires: no design that draws them is admitted.
func TestSysResourceUnreadTaughtFixesStayLegal(t *testing.T) {
	for _, mode := range []string{modeSync, modeEventPubSub} {
		for _, intoResource := range []bool{true, false} {
			s, _, _, res := unreadSystem(t, "announceListChanged(owner)")
			web := comp(t, "WebApp", kindClient)
			s.Components = append(s.Components, web)
			rel := Relationship{From: res.ID, To: web.ID, Mode: mode}
			if intoResource {
				rel = Relationship{From: web.ID, To: res.ID, Mode: mode}
			}
			s.Relationships = append(s.Relationships, rel)
			out, err := validateArchitecture(s, CoreUseCases{})
			if err != nil {
				t.Fatal(err)
			}
			wantRules(t, out.Findings, ruleSysResourceUnread, 1)
			errs := 0
			for _, f := range out.Findings {
				if f.Severity == SeverityError && f.RuleID != ruleSysResourceUnread {
					errs++
				}
			}
			if errs == 0 {
				t.Errorf("mode=%s intoResource=%v: the architecture gate admitted a Client/Resource edge", mode, intoResource)
			}
		}
	}
}

// TestUnobservedOpsNeedsExpectation pins the precondition that limits TP-OP-OBSERVABLE to
// the design-time twin of TP-STATE: a stimulus into a void op that expects no state and no
// output proves nothing is owed, so the op is not flagged.
func TestUnobservedOpsNeedsExpectation(t *testing.T) {
	sc := ServiceContract{Interface: ContractInterface{Name: "OrderAccess", Operations: []ContractOperation{voidAnnounce}}}
	stim := func(o scenario.Outcome) []scenario.Scenario {
		return []scenario.Scenario{{ID: "S1", Stimuli: []scenario.Stimulus{{Seq: 1, Input: scenario.InputEv{Kind: "call", Op: "AnnounceOrder"}, Outcome: o}}}}
	}
	cases := []struct {
		name string
		o    scenario.Outcome
		want int
	}{
		{"nothing expected is silent", scenario.Outcome{}, 0},
		{"hints alone are silent", scenario.Outcome{Hints: []string{"h"}}, 0},
		{"expected output fires", scenario.Outcome{ExpectedOutputs: []scenario.Output{{Kind: "sendSignal", Label: "x"}}}, 1},
		{"expected state fires", scenario.Outcome{ExpectedStates: []scenario.State{{}}}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := len(unobservedOps(sc, stim(tc.o))); got != tc.want {
				t.Errorf("unobservedOps = %d ops, want %d", got, tc.want)
			}
		})
	}
}

func TestSysResourceUnreadNamesNonReadOp(t *testing.T) {
	s, _, _, _ := unreadSystem(t, "findShowingSurfaces(owner) → surfaces")
	fs := resourceUnread(s)
	wantRules(t, fs, ruleSysResourceUnread, 1)
	for _, want := range []string{"findShowingSurfaces is not a read by name", "read verb", "TP-OP-REACHED"} {
		if !strings.Contains(fs[0].Message, want) {
			t.Errorf("message %q lacks %q", fs[0].Message, want)
		}
	}
}

func TestOperationReadOnly(t *testing.T) {
	verbs := []string{"Get", "Read", "List", "Query", "Observe", "Retrieve", "Fetch", "Describe"}
	for _, layer := range []string{"resourceaccess", "utility", "manager", "client", "ResourceAccess", "engine"} {
		for _, v := range verbs {
			if !OperationReadOnly(layer, v+"Thing") {
				t.Errorf("%s %sThing want read-only", layer, v)
			}
		}
	}
	cases := []struct {
		layer, op string
		want      bool
	}{
		{"resourceaccess", "RecallList", true},
		{"ResourceAccess", "RecallList", true},
		{"utility", "RecallList", false},
		{"utility", "SubscribeFeed", true},
		{"resourceaccess", "SubscribeFeed", false},
		{"resourceaccess", "OpenActivity", false},
		{"manager", "OpenList", true},
		{"client", "OpenList", true},
		{"engine", "Anything", true},
		{"ENGINE", "Anything", true},
		{"resourceaccess", "FindThing", false},
		{"resourceaccess", "PickUpThing", false},
		{"resourceaccess", "LoadThing", false},
		{"resourceaccess", "getThing", false},
	}
	for _, tc := range cases {
		if got := OperationReadOnly(tc.layer, tc.op); got != tc.want {
			t.Errorf("OperationReadOnly(%q, %q) = %v, want %v", tc.layer, tc.op, got, tc.want)
		}
	}
}

func TestLabelOpNames(t *testing.T) {
	cases := []struct {
		label string
		want  []string
	}{
		{"getTodo(owner) → y", []string{"GetTodo"}},
		{"GetTodo(owner)", []string{"GetTodo"}},
		{"markTodo(owner) | listTodos(owner) → y", []string{"MarkTodo", "ListTodos"}},
		{"requests one list action", nil},
		{"", nil},
	}
	for _, tc := range cases {
		if got := labelOpNames(tc.label); !slices.Equal(got, tc.want) {
			t.Errorf("labelOpNames(%q) = %v, want %v", tc.label, got, tc.want)
		}
	}
}

// leafUnobservedFindings runs the architecture gate over busProject's System and CoreUseCases
// after edit, and returns its SYS-LEAF-UNOBSERVED findings.
func leafUnobservedFindings(t *testing.T, kind, layer string, edit func(m map[string]any)) []Finding {
	t.Helper()
	p := busProject(t, kind, layer, nil)
	if edit != nil {
		setSlotModel(t, p, kindSystem, edit)
	}
	s, ok, err := p.system()
	if err != nil || !ok {
		t.Fatalf("system: %v %v", ok, err)
	}
	c, ok, err := p.coreUseCases()
	if err != nil || !ok {
		t.Fatalf("coreUseCases: %v %v", ok, err)
	}
	out, err := validateArchitecture(s, c)
	if err != nil {
		t.Fatal(err)
	}
	var fs []Finding
	for _, f := range out.Findings {
		if f.RuleID == ruleSysLeafUnobserved {
			fs = append(fs, f)
		}
	}
	return fs
}

// addOtherViewCall appends calls to the first step of uc2, a use case that does not drive
// Publish. A read drawn in the Publish use case's own path is a probe inside that scenario and
// discharges the owed effect by itself, so only a read in another use case exercises the rule's
// two discharge clauses.
func addOtherViewCall(m map[string]any, calls ...map[string]any) {
	for _, v := range m["dynamicViews"].([]any) {
		view := v.(map[string]any)
		if view["key"] != "uc2" {
			continue
		}
		step := view["steps"].([]any)[0].(map[string]any)
		for _, c := range calls {
			step["calls"] = append(step["calls"].([]any), c)
		}
	}
}

func addBusCall(label string) func(m map[string]any) {
	return func(m map[string]any) {
		addOtherViewCall(m, map[string]any{"from": "order-manager", "to": "message-bus", "mode": modeSync, "label": label})
	}
}

// TestSysLeafUnobserved pins SYS-LEAF-UNOBSERVED (ISS-037-2): a Utility only written to, as
// RUN-037's message-bus was, needs its receiving side drawn in the architecture.
func TestSysLeafUnobserved(t *testing.T) {
	t.Run("a Utility with only publish fires once", func(t *testing.T) {
		fs := leafUnobservedFindings(t, kindUtility, layerUtility, nil)
		if len(fs) != 1 {
			t.Fatalf("findings = %v, want 1", fs)
		}
		f := fs[0]
		for _, want := range []string{"MessageBus", "publish", "not a read by name", "NON-BLOCKING read", "getSequence", "long poll", "TP-PROBE-POLLING", "TP-OP-OBSERVABLE", "TP-OP-REACHED"} {
			if !strings.Contains(f.Message, want) {
				t.Errorf("message %q lacks %q", f.Message, want)
			}
		}
		if strings.Contains(f.Message, "subscribe(") {
			t.Errorf("message %q offers subscribe(...) as the cure", f.Message)
		}
		if f.Severity != SeverityError || !strings.Contains(f.Location.Section, "MessageBus") {
			t.Errorf("finding = %+v, want an Error located at the component", f)
		}
	})
	// ISS-044-2: a long poll is a read by name that no probe may call, so it observes nothing.
	for _, poll := range []string{"subscribe(ListChanged) → notice", "awaitChange(owner) → notice", "waitForChange(owner) → notice"} {
		t.Run("a long poll into the Utility does not discharge: "+poll, func(t *testing.T) {
			fs := leafUnobservedFindings(t, kindUtility, layerUtility, addBusCall(poll))
			if len(fs) != 1 || fs[0].Severity != SeverityError || !strings.Contains(fs[0].Message, "publish") {
				t.Errorf("findings = %v, want one Error for publish", fs)
			}
		})
	}
	t.Run("a non-blocking read beside the subscribe discharges", func(t *testing.T) {
		fs := leafUnobservedFindings(t, kindUtility, layerUtility, func(m map[string]any) {
			addBusCall("subscribe(ListChanged) → notice")(m)
			addBusCall("getSequence(owner) → seq")(m)
		})
		if len(fs) != 0 {
			t.Errorf("findings = %v, want none", fs)
		}
	})
	t.Run("a long poll downstream does not discharge", func(t *testing.T) {
		fs := leafUnobservedFindings(t, kindUtility, layerUtility, func(m map[string]any) {
			m["components"] = append(m["components"].([]any), map[string]any{"id": "sink-utility", "name": "SinkUtility", "kind": kindUtility, "layer": layerUtility, "encapsulates": "x"})
			m["relationships"] = append(m["relationships"].([]any), map[string]any{"from": "message-bus", "to": "sink-utility", "mode": modeSync, "label": ""})
			addOtherViewCall(m, map[string]any{"from": "message-bus", "to": "sink-utility", "mode": modeSync, "label": "subscribe(topic) → y"})
		})
		if !slices.ContainsFunc(fs, func(f Finding) bool { return strings.Contains(f.Location.Section, "MessageBus") }) {
			t.Errorf("findings = %v, want one for MessageBus", fs)
		}
	})
	t.Run("an Engine is exempt", func(t *testing.T) {
		if fs := leafUnobservedFindings(t, kindEngine, layerEngine, nil); len(fs) != 0 {
			t.Errorf("findings = %v, want none", fs)
		}
	})
	t.Run("a drawn read downstream discharges", func(t *testing.T) {
		fs := leafUnobservedFindings(t, kindUtility, layerUtility, func(m map[string]any) {
			m["components"] = append(m["components"].([]any), map[string]any{"id": "sink-access", "name": "SinkAccess", "kind": kindResourceAccess, "layer": layerResourceAccess, "encapsulates": "x"})
			m["relationships"] = append(m["relationships"].([]any), map[string]any{"from": "message-bus", "to": "sink-access", "mode": modeSync, "label": ""})
			addOtherViewCall(m, map[string]any{"from": "message-bus", "to": "sink-access", "mode": modeSync, "label": "getDelivered(topic) → y"})
		})
		if len(fs) != 0 {
			t.Errorf("findings = %v, want none", fs)
		}
	})
	t.Run("a publish stimulus expecting nothing is silent", func(t *testing.T) {
		owed := owedOps([]scenario.Scenario{{ID: "S1", Stimuli: []scenario.Stimulus{{Seq: 1, Input: scenario.InputEv{Kind: "call", Op: "Publish"}}}}},
			func(op string) (string, bool) { return op, !OperationReadOnly(kindUtility, op) })
		if len(owed) != 0 {
			t.Errorf("owed = %v, want none", owed)
		}
	})
}
