package testplan

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// A drawn Manager operation is classified by its drawn call chain, never by its name
// (operationReadOnly's own doc): the platform mirror of APP's ManagerOpsReadOnly, over the
// drawn segments. Every stimulus into the Manager opens a segment for the ops its call names; the
// segment's calls are the call stimuli from the Manager, or from an Engine the segment has reached, until
// the next actor stimulus (or un-called event) or the next call into the Manager. Callers of the same op
// drawn side by side share one segment. The op is
//   - Reads iff it opens at least one segment, every segment has at least one call, and every call goes
//     into an Engine or into a leaf (ResourceAccess, Utility) op that AccessOf classifies as a read;
//   - Writes iff some segment calls a leaf op AccessOf classifies as a write;
//   - undetermined otherwise (a call into a Manager, a Client or no component, a call naming no op, an op
//     on no path): AccessOf then answers Writes with SourceUndetermined, and no existential gate fires on
//     it.
//
// Scenarios are derived over drawnInput: every System component but a Resource stands as a component,
// the uncontracted ones with no op, so every drawn call is a stimulus.

// chainVerdict is what the segments of one Manager op showed.
type chainVerdict struct {
	opened  int
	write   bool
	allRead bool
}

// access is the verdict as an Access and its Source.
func (v *chainVerdict) access() (Access, Source) {
	switch {
	case v == nil:
		return Writes{}, SourceUndetermined
	case v.write:
		return Writes{}, SourceDrawn
	case v.opened > 0 && v.allRead:
		return Reads{Blocking: false}, SourceDrawn
	}
	return Writes{}, SourceUndetermined
}

// managerChains classifies the drawn ops of Managers, deriving the scenarios once and each Manager's
// verdicts once.
type managerChains struct {
	p        design
	sys      methodcheck.System
	in       scenario.Input
	scns     []scenario.Scenario
	derived  bool
	err      error // the derivation's error; nil with ok false when no System is committed
	ok       bool
	verdicts map[string]map[string]*chainVerdict // by Normalize of the Manager id, then op
	// input is drawnInput alone (resolvesDeclared), built once without deriving.
	input     scenario.Input
	inputDone bool
	inputOK   bool
}

// resolvesDeclared: a name drawn into component c resolves, as the derivation resolves a label
// (scenario.UnresolvedOps: under Normalize, and into a machine client through the Managers it fronts), to
// an op c's contract family declares. Such a name is that op, not a drawn op of its own.
func (m *managerChains) resolvesDeclared(c, name string) bool {
	if len(contractsOf(m.p, c)) == 0 {
		return false
	}
	if !m.inputDone {
		m.inputDone = true
		if _, committed, err := m.p.System(); err == nil && committed {
			if in, err := m.p.drawnInput(); err == nil {
				m.input, m.inputOK = in, true
			}
		}
	}
	return m.inputOK && len(scenario.UnresolvedOps(m.input, c, name)) == 0
}

func newManagerChains(p design) *managerChains {
	return &managerChains{p: p, verdicts: map[string]map[string]*chainVerdict{}}
}

// access is AccessOf's answer for a drawn op of Manager c.
func (m *managerChains) access(c methodcheck.Component, op string) (Access, Source) {
	v, ok := m.verdictsOf(c)
	if !ok {
		return Writes{}, SourceUndetermined
	}
	return v[op].access()
}

// derive derives the drawn scenarios once: false when there is no committed System or the derivation
// fails (m.err).
func (m *managerChains) derive() bool {
	if m.derived {
		return m.ok
	}
	m.derived = true
	sys, committed, err := m.p.System()
	if err != nil || !committed {
		m.err = err
		return false
	}
	in, err := m.p.drawnInput()
	if err != nil {
		m.err = fmt.Errorf("testplan: scenario input: %w", err)
		return false
	}
	r, err := scenario.DeriveReport(in)
	if err != nil {
		m.err = fmt.Errorf("testplan: derive scenarios: %w", err)
		return false
	}
	m.sys, m.in, m.scns, m.ok = sys, in, r.Scenarios, true
	return true
}

func (m *managerChains) verdictsOf(c methodcheck.Component) (map[string]*chainVerdict, bool) {
	key := scenario.Normalize(c.ID)
	if v, ok := m.verdicts[key]; ok {
		return v, true
	}
	if !m.derive() {
		return nil, false
	}
	w := m.walkOf(key)
	for _, s := range m.scns {
		w.walk(s)
	}
	m.verdicts[key] = w.out
	return w.out, true
}

// walkOf is the chain walk of the Manager key (Normalize of its id): the stimuli into it are those into
// its id and into every contract key that answers for it.
func (m *managerChains) walkOf(key string) chainWalk {
	w := chainWalk{m: m, mgr: key, owned: map[string]bool{key: true}, out: map[string]*chainVerdict{}}
	for _, k := range sortedContractKeys(m.p) {
		sc := m.p.ServiceContracts[k]
		if scenario.Normalize(k) == key || scenario.Normalize(sc.Component) == key {
			w.owned[scenario.Normalize(k)] = true
		}
	}
	return w
}

// segmentWrites is what the one segment a stimulus into Manager c opens shows, on drawn scenario scn:
// the stimulus at st's node calling st's op (by its call provenance when it has one). writes: some call
// of the segment goes into a leaf op AccessOf classifies as a write. determined: the segment was found,
// calls something, and either writes or classifies every call as a read; a segment that is not (no
// drawn call, a call into a Manager or a Client, an op on no path) is undetermined, and an obligation
// read off it fails closed.
func (m *managerChains) segmentWrites(c methodcheck.Component, scn string, st scenario.Stimulus) (writes, determined bool) {
	if !m.derive() {
		return false, false
	}
	w := m.walkOf(scenario.Normalize(c.ID))
	i := slices.IndexFunc(m.scns, func(s scenario.Scenario) bool { return s.ID == scn })
	if i < 0 {
		return false, false
	}
	seg := w.segmentOf(m.scns[i].Stimuli, st)
	if seg == nil {
		return false, false
	}
	return seg.write, seg.calls > 0 && (seg.write || seg.allRead)
}

// segmentOf is the segment the drawn stimulus st projects opens among stimuli, with its calls walked,
// or nil when no stimulus opens it.
func (w *chainWalk) segmentOf(stimuli []scenario.Stimulus, st scenario.Stimulus) *chainSegment {
	var seg *chainSegment
	for _, x := range stimuli {
		switch {
		case seg == nil:
			if w.opens(x, st) {
				seg = &chainSegment{ops: w.m.callOps(x), allRead: true, down: map[string]bool{w.mgr: true}}
			}
		case w.closes(seg, x):
			return seg
		case seg.down[scenario.Normalize(x.Input.From)]:
			w.call(seg, x)
		}
	}
	return seg
}

// opens: drawn stimulus x is the one st projects (into the Manager, at st's node, by st's call when it
// has one, calling st's op).
func (w *chainWalk) opens(x, st scenario.Stimulus) bool {
	return w.owned[x.Input.To] && x.Node == st.Node && (st.Input.Call == "" || x.Input.Call == st.Input.Call) &&
		slices.Contains(w.m.callOps(x), st.Input.Op)
}

// closes: x ends the open segment (step's rule): another call into the Manager (but a sibling caller of
// the same op drawn side by side), or an actor's or an un-called stimulus.
func (w *chainWalk) closes(seg *chainSegment, x scenario.Stimulus) bool {
	if w.owned[x.Input.To] {
		return seg.calls > 0 || !slices.Equal(seg.ops, w.m.callOps(x))
	}
	return x.Input.From == "" || w.m.in.Actors[x.Input.From]
}

// chainSegment is the calls one stimulus into the Manager makes.
type chainSegment struct {
	ops     []string
	calls   int
	write   bool
	allRead bool
	down    map[string]bool // Normalize of the Manager and the Engines the segment reached
}

type chainWalk struct {
	m     *managerChains
	mgr   string
	owned map[string]bool
	out   map[string]*chainVerdict
}

func (w *chainWalk) walk(s scenario.Scenario) {
	var seg *chainSegment
	for _, st := range s.Stimuli {
		seg = w.step(seg, st)
	}
	w.finish(seg)
}

// step reads one stimulus against the open segment and returns the segment open after it.
func (w *chainWalk) step(seg *chainSegment, st scenario.Stimulus) *chainSegment {
	switch {
	case w.owned[st.Input.To]:
		ops := w.m.callOps(st)
		if seg != nil && seg.calls == 0 && slices.Equal(seg.ops, ops) {
			return seg // sibling callers of the same op drawn side by side: one segment
		}
		w.finish(seg)
		if len(ops) == 0 {
			return nil
		}
		return &chainSegment{ops: ops, allRead: true, down: map[string]bool{w.mgr: true}}
	case st.Input.From == "" || w.m.in.Actors[st.Input.From]:
		w.finish(seg)
		return nil
	case seg != nil && seg.down[scenario.Normalize(st.Input.From)]:
		w.call(seg, st)
	}
	return seg
}

// call counts one call of the segment.
func (w *chainWalk) call(seg *chainSegment, st scenario.Stimulus) {
	seg.calls++
	callee, ok := findComponent(w.m.sys, st.Input.To)
	switch {
	case !ok:
		seg.allRead = false
	case strings.EqualFold(callee.Kind, "engine"):
		seg.down[scenario.Normalize(callee.ID)] = true
	case strings.EqualFold(callee.Kind, "resourceAccess") || strings.EqualFold(callee.Kind, "utility"):
		w.leafCall(seg, callee, w.m.callOps(st))
	default:
		seg.allRead = false // a Manager, a Client: the chain does not decide
	}
}

// leafCall judges a call into a leaf by AccessOf over the ops it names.
func (w *chainWalk) leafCall(seg *chainSegment, callee methodcheck.Component, ops []string) {
	if len(ops) == 0 {
		seg.allRead = false
		return
	}
	for _, op := range ops {
		a, _ := accessOf(w.m.p, callee.ID, op, w.m)
		switch a.(type) {
		case Writes:
			seg.write, seg.allRead = true, false
		case Reads:
		}
	}
}

func (w *chainWalk) finish(seg *chainSegment) {
	if seg == nil {
		return
	}
	for _, op := range seg.ops {
		v := w.out[op]
		if v == nil {
			v = &chainVerdict{allRead: true}
			w.out[op] = v
		}
		v.opened++
		v.write = v.write || seg.write
		v.allRead = v.allRead && seg.calls > 0 && seg.allRead
	}
}

// callOps is the ops a stimulus calls: its resolved op, else the ops its drawn call's label leads with.
func (m *managerChains) callOps(st scenario.Stimulus) []string {
	if st.Input.Op != "" {
		return []string{st.Input.Op}
	}
	label, ok := callLabel(m.sys, st.Input.Call)
	if !ok {
		return nil
	}
	return scenario.LabelOpNames(label)
}

// callLabel is the label of the drawn call a stimulus's provenance names (drawnCall).
func callLabel(sys methodcheck.System, call string) (string, bool) {
	c, ok := drawnCall(sys, call)
	return c.Label, ok
}

// drawnCall is the drawn call a stimulus's provenance ("<useCase>/<node>/<index>[.<k>]") names.
func drawnCall(sys methodcheck.System, call string) (methodcheck.TraceCall, bool) {
	parts := strings.Split(call, "/")
	if len(parts) < 3 {
		return methodcheck.TraceCall{}, false
	}
	idx, _, _ := strings.Cut(parts[len(parts)-1], ".")
	i, err := strconv.Atoi(idx)
	uc, node := strings.Join(parts[:len(parts)-2], "/"), parts[len(parts)-2]
	calls := viewCallsAt(sys, uc, node)
	if err != nil || i < 0 || i >= len(calls) {
		return methodcheck.TraceCall{}, false
	}
	return calls[i], true
}

// drawnInputOf is the scenario input of p with every uncontracted System component but a Resource standing
// as a component with no op, so a call into it is a stimulus whose op is drawn, not declared.
func drawnInputOf(p design, sys methodcheck.System) (scenario.Input, error) {
	in, err := p.scenarioInput()
	if err != nil {
		return in, err
	}
	contracts := make(map[string]scenario.Contract, len(in.Contracts))
	for k, c := range in.Contracts {
		contracts[k] = c
	}
	for _, c := range sys.Components {
		if strings.EqualFold(c.Kind, "resource") || len(contractsOf(p, c.ID)) > 0 {
			continue
		}
		contracts[c.ID] = scenario.Contract{Component: c.ID, Client: strings.EqualFold(c.Kind, "client")}
	}
	in.Contracts = contracts
	return in, nil
}
