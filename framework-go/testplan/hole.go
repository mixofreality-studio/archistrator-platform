package testplan

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/internal/sumwire"
)

// HoleID names one hole of a plan form. It is canonical and derived; its grammar is fixed and rendered
// only by the constructors below (SPEC §5.6):
//
//	<scenario>/s<seq>/in/<param>        a step input
//	<scenario>/s<seq>/expect            a step's own outcome
//	<scenario>/s<seq>/effect            an ObserveEffect choice
//	<scenario>/s<seq>/reply/<node>      an ObserveReply
//	<scenario>/s<seq>/act               a browser step's UI actions
//	<scenario>/pre/s<seq>/<param>       a Precondition choice (nested mints append /pre/<param>)
//	<scenario>/setup                    the free setup list
//	<scenario>/env                      the environment list
//	principal/<actor>                   a RunAs
//	subjects                            the extra-subjects map
//
// An option's own holes extend the hole that offers it: /in/<param>, /expect and /as for the call the
// option makes, and /pre/<param> for a nested mint. They are scoped to their option: two options of one
// hole may carry the same child id, and only the chosen option's holes are filled (Choose.Holes).
// A form-level catalog option (PlanForm.Catalog) extends the scenario-free parent "setup": its holes are
// setup/in/<param>, setup/expect and setup/as.
type HoleID string

// catalogSetupParent is the parent of the setup catalog options' holes.
const catalogSetupParent HoleID = "setup"

// HoleKind is what a hole asks for. It is a closed enum and mirrors the Fill variants the hole accepts.
type HoleKind string

// The hole kinds.
const (
	HoleKindInput     HoleKind = "input"
	HoleKindExpect    HoleKind = "expect"
	HoleKindEffect    HoleKind = "effect"
	HoleKindReply     HoleKind = "reply"
	HoleKindAct       HoleKind = "act"
	HoleKindPre       HoleKind = "pre"
	HoleKindSetup     HoleKind = "setup"
	HoleKindEnv       HoleKind = "env"
	HoleKindPrincipal HoleKind = "principal"
	HoleKindSubjects  HoleKind = "subjects"
)

// FillKind names one Fill variant. The names are also the wire kinds of the fill envelope.
type FillKind string

// The fill kinds, one per Fill variant.
const (
	FillLiteral        FillKind = "literal"
	FillRef            FillKind = "ref"
	FillOmit           FillKind = "omit"
	FillReturns        FillKind = "returns"
	FillFails          FillKind = "fails"
	FillSucceeds       FillKind = "succeeds"
	FillChoose         FillKind = "choose"
	FillPrincipal      FillKind = "principal"
	FillUIActions      FillKind = "uiActions"
	FillUIObservations FillKind = "uiObservations"
	FillSetup          FillKind = "setup"
	FillEnv            FillKind = "env"
	FillSubjects       FillKind = "subjects"
)

// OptionID names one option of a hole. Its grammar is rendered only by the option constructors below:
//
//	probe:<component>.<Op>               a ProbeVia (effect hole)
//	mint:<component>.<Op>#/<path>        a MintBySetup (pre hole); <path> is the JSON-pointer tokens of the
//	                                     minted id in the result, "" for the result itself
//	setup:<component>.<Op>               a free setup call (setup hole)
//	principal:<key>                      the principal a call runs as (an option's "as" hole)
//	subject:<key>                        an extra subject a call runs as (an "as" hole; the fill declares
//	                                     it in its subjects, so it is no catalog option)
//	failNext:<component>.<Op>            a FailNext environment step (env hole)
//	advanceClock                         an AdvanceClock environment step (env hole)
type OptionID string

// subjectKeyFrag is an extra subject's key: the keys of TestPlanRecord.Subjects.
const subjectKeyFrag = `[A-Za-z0-9][A-Za-z0-9_.-]*`

// RefTargetID names one earlier result an input may reference: "s<seq>.result<path>",
// "setup<i>.result<path>" or "probe<seq>.<n>.result<path>", where <path> is rendered ".name" per
// member and "[n]" per index.
type RefTargetID string

// Hole is one required value or choice of a plan. The engineer answers it with exactly one Fill.
type Hole struct {
	ID   HoleID   `json:"id"`
	Kind HoleKind `json:"kind"`
	// Accepts is the closed set of Fill variants that may answer the hole, in a fixed order.
	Accepts []FillKind `json:"accepts"`
	// Schema is, for a value hole, the key in PlanForm.Schemas of the parameter or result schema with its
	// $defs inlined; for a principal hole, of the principal record's schema.
	Schema SchemaKey `json:"schema,omitempty"`
	// Options is, for a choice hole whose options belong to it alone (an effect's probes, a
	// Precondition's mints), its closed and ordered options.
	Options []Option `json:"options,omitempty"`
	// Catalog is, for a hole whose options are the same wherever it appears (the setup list, the
	// environment list, the principal a call runs as), its closed and ordered options by id; each is
	// defined once in PlanForm.Catalog.
	Catalog []OptionID `json:"catalog,omitempty"`
	// RefTargets is, for an input hole, the closed catalog of earlier results whose schema fits, by id;
	// each is defined once in its scenario's ScenarioForm.Targets. (Teaching for the accepted fills is
	// PlanForm.Teach, per FillKind.) On the wire a scenario's hole carries only the ids beyond the prefix
	// RefTargetCount names (form_reftargets.go); in memory it is always the whole catalog.
	RefTargets []RefTargetID `json:"refTargets,omitempty"`
	// RefTargetCount is set on the wire only: the hole's catalog starts with the first RefTargetCount ids
	// of its scenario's ScenarioForm.RefTargetLists[Schema]. Zero in memory.
	RefTargetCount int `json:"refTargetCount,omitempty"`
	// Codes is, for an expect hole that accepts Fails, the error codes the callee declares it fails with:
	// its contract's error model's codes, a machine Client's fronted Managers', else its layer's error
	// kinds (declaredCodes). A Fails names one of them (or a kind of the callee's layer); two Fails
	// separate only by two of them that conflict. It is not structure: the digest leaves it out.
	Codes []string `json:"codes,omitempty"`
	// Minted is, for an expect hole, every part of the call's result that is a minted id (mintedParts: a
	// string id no design can spell before the call), as "result" and its path (result.id,
	// result.todos[0].id; "result" is the whole result). A Returns never states one: a later call refs
	// it. A call whose result is wholly minted is expected as Succeeds (or Fails), never Returns. For an
	// input hole, Minted is ["value"] when the parameter is a minted id: it takes a ref, never a literal
	// (mintedInput). It is not structure: the digest leaves it out (Accepts carries what it changes about
	// the fills a hole takes).
	Minted []string `json:"minted,omitempty"`
}

// Option is one legal answer to a choice hole, or one entry of a list hole's catalog.
type Option struct {
	ID OptionID `json:"id"`
	// Discharge is the obligation discharge the option is: a ProbeVia, a MintBySetup or a PrincipalFor.
	// The catalog entries of the setup and env lists discharge no obligation; theirs is nil.
	Discharge Discharge `json:"discharge"`
	// Holes are the option's own holes: the probe's inputs, expect and principal; the mint call's
	// inputs, principal and nested mints; the setup call's inputs, expect and principal.
	Holes []Hole `json:"holes,omitempty"`
	// Fixed is, for a probe option, its parameters that take the id the step's own Precondition mints, by
	// the step parameter that Precondition fixes: the probe reads with the same minted id, so the
	// parameter has no hole (testgen passes the mint's result).
	Fixed map[string]string `json:"fixed,omitempty"`
	// Echoes is, for a probe option, where its answer holds what the step wrote: by step parameter, the
	// members of the same identity (echoPaths: the same $def, or an inline one of the same name and
	// schema), as result paths. A probe keyed by the id the step mints kills it (k3′) only by stating there
	// the literal the step wrote. It is not structure: the digest leaves it out.
	Echoes map[string][]string `json:"echoes,omitempty"`
}

// RefTarget is one earlier result, or a part of it, an input may reference. Its source and path are its
// ID's (ParseRefTargetID); the ID is the one place they are written.
type RefTarget struct {
	ID RefTargetID `json:"id"`
	// Schema is the key in PlanForm.Schemas of the target's schema.
	Schema SchemaKey `json:"schema"`
}

// From is the call whose result the target names, parsed from its ID.
func (t RefTarget) From() (RefSource, error) {
	from, _, err := ParseRefTargetID(t.ID)
	return from, err
}

// Path is the target's path into that result, parsed from its ID.
func (t RefTarget) Path() ([]PathSeg, error) {
	_, path, err := ParseRefTargetID(t.ID)
	return path, err
}

// SchemaKey names one schema of PlanForm.Schemas. It is derived from the schema's content: the $def name
// when the schema is exactly a contract $def, else "sha256:" and the first 12 hex digits of the sha256 of
// its canonical bytes.
type SchemaKey string

// RefSource is the call whose result a RefTarget names. Every switch over it is exhaustive
// (gochecksumtype).
//
//sumtype:decl
type RefSource interface{ refSource() }

// StepResult is the result of the step with seq Seq.
type StepResult struct {
	Seq int `json:"seq"`
}

// SetupResult is the result of the Index-th setup call (1-based).
type SetupResult struct {
	Index int `json:"index"`
}

// ProbeResult is the result of the N-th probe option (1-based) of the step with seq Seq.
type ProbeResult struct {
	Seq int `json:"seq"`
	N   int `json:"n"`
}

// PlanLiteral is a literal of another component's plan; the acceptance plan only. Scenario is Hole's
// scenario (its first segment), so the rendered id "plan:<component>:<hole>…" carries it.
type PlanLiteral struct {
	Component string `json:"component"`
	Scenario  string `json:"scenario"`
	Hole      HoleID `json:"hole"`
}

func (StepResult) refSource()  {}
func (SetupResult) refSource() {}
func (ProbeResult) refSource() {}
func (PlanLiteral) refSource() {}

// MarshalJSON writes the {"kind","model"} envelope.
func (v StepResult) MarshalJSON() ([]byte, error) {
	type w StepResult
	return sumwire.MarshalEnvelope("stepResult", w(v))
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v SetupResult) MarshalJSON() ([]byte, error) {
	type w SetupResult
	return sumwire.MarshalEnvelope("setupResult", w(v))
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v ProbeResult) MarshalJSON() ([]byte, error) {
	type w ProbeResult
	return sumwire.MarshalEnvelope("probeResult", w(v))
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v PlanLiteral) MarshalJSON() ([]byte, error) {
	type w PlanLiteral
	return sumwire.MarshalEnvelope("planLiteral", w(v))
}

// ---- the HoleID grammar: the one renderer ----

func stepPrefix(scn string, seq int) string { return scn + "/s" + strconv.Itoa(seq) }

// InputHole is a step input: <scenario>/s<seq>/in/<param>.
func InputHole(scn string, seq int, param string) HoleID {
	return HoleID(stepPrefix(scn, seq) + "/in/" + param)
}

// ExpectHole is a step's own outcome: <scenario>/s<seq>/expect.
func ExpectHole(scn string, seq int) HoleID { return HoleID(stepPrefix(scn, seq) + "/expect") }

// EffectHole is an ObserveEffect choice: <scenario>/s<seq>/effect.
func EffectHole(scn string, seq int) HoleID { return HoleID(stepPrefix(scn, seq) + "/effect") }

// ReplyHole is an ObserveReply: <scenario>/s<seq>/reply/<node>.
func ReplyHole(scn string, seq int, node string) HoleID {
	return HoleID(stepPrefix(scn, seq) + "/reply/" + node)
}

// ActHole is a browser step's UI actions: <scenario>/s<seq>/act.
func ActHole(scn string, seq int) HoleID { return HoleID(stepPrefix(scn, seq) + "/act") }

// PreHole is a Precondition choice: <scenario>/pre/s<seq>/<param>, and /pre/<param> per nested mint.
func PreHole(scn string, seq int, param string, nested ...string) HoleID {
	id := HoleID(scn + "/pre/s" + strconv.Itoa(seq) + "/" + param)
	for _, n := range nested {
		id = id.pre(n)
	}
	return id
}

// SetupHole is the free setup list: <scenario>/setup.
func SetupHole(scn string) HoleID { return HoleID(scn + "/setup") }

// SetupInputHole is the setup catalog's input hole of a parameter, setup/in/<param>: the id the form shows
// on every catalog option and the key of that input in a SetupCall's inputs, one spelling for both.
func SetupInputHole(param string) HoleID { return catalogSetupParent.in(param) }

// EnvHole is the environment list: <scenario>/env.
func EnvHole(scn string) HoleID { return HoleID(scn + "/env") }

// PrincipalHole is a RunAs: principal/<actor>.
func PrincipalHole(actor string) HoleID { return HoleID("principal/" + actor) }

// SubjectsHole is the extra-subjects map.
const SubjectsHole HoleID = "subjects"

// The option-hole children of a hole.
func (h HoleID) in(param string) HoleID { return h + HoleID("/in/"+param) }
func (h HoleID) expect() HoleID         { return h + "/expect" }
func (h HoleID) as() HoleID             { return h + "/as" }
func (h HoleID) pre(param string) HoleID {
	return h + HoleID("/pre/"+param)
}

// The grammar read back, for the places a hole's id carries a name the schema or the witness needs.

// preHoleStep is the step seq and parameter of a step Precondition hole of scenario scn,
// <scn>/pre/s<seq>/<param>.
func preHoleStep(scn string, id HoleID) (int, string, bool) {
	rest, ok := strings.CutPrefix(string(id), scn+"/pre/s")
	if !ok {
		return 0, "", false
	}
	seqText, param, found := strings.Cut(rest, "/")
	seq, err := strconv.Atoi(seqText)
	if !found || err != nil || param == "" || strings.Contains(param, "/") {
		return 0, "", false
	}
	return seq, param, true
}

// lastSegment is a hole id's last segment: the parameter of an input or nested pre hole.
func lastSegment(id HoleID) string { return string(id[strings.LastIndex(string(id), "/")+1:]) }

// principalActor is the actor of a RunAs hole, principal/<actor>.
func principalActor(id HoleID) (string, bool) { return strings.CutPrefix(string(id), "principal/") }

// inputParam is the parameter of an input hole, …/in/<param> (a parameter name has no "/").
func inputParam(id HoleID) (string, bool) {
	i := strings.LastIndex(string(id), "/in/")
	if i < 0 || strings.Contains(string(id[i+len("/in/"):]), "/") {
		return "", false
	}
	return string(id[i+len("/in/"):]), true
}

// ---- the OptionID grammar ----
//
// Every OptionID names a component by its System component id (e.g. "list-manager"), the identity
// Surface, MintOptions and FailNext share. SPEC §5.6's examples write the contract key instead
// ("probe:todoListAccess.RecallList"); that is an accepted spec erratum (ruling at Task 4.4/4.5).

func probeOption(component, op string) OptionID { return OptionID("probe:" + component + "." + op) }

func mintOption(component, op string, path []PathSeg) OptionID {
	tokens := make([]string, 0, len(path))
	for _, seg := range path {
		switch s := seg.(type) {
		case Member:
			tokens = append(tokens, strings.NewReplacer("~", "~0", "/", "~1").Replace(s.Name))
		case Index:
			tokens = append(tokens, strconv.Itoa(s.N))
		}
	}
	return OptionID("mint:" + component + "." + op + "#/" + strings.Join(tokens, "/"))
}

func setupOption(component, op string) OptionID { return OptionID("setup:" + component + "." + op) }

func principalOption(actor string) OptionID { return OptionID("principal:" + actor) }

// principalKey is the principal key a principal option names.
func principalKey(id OptionID) string { return strings.TrimPrefix(string(id), "principal:") }

func failNextOption(component, op string) OptionID {
	return OptionID("failNext:" + component + "." + op)
}

const advanceClockOption OptionID = "advanceClock"

// failNextTarget is the component and op a failNext option names (the op follows the last ".").
func failNextTarget(id OptionID) (component, op string, ok bool) {
	rest, found := strings.CutPrefix(string(id), "failNext:")
	if !found {
		return "", "", false
	}
	i := strings.LastIndex(rest, ".")
	if i < 0 {
		return "", "", false
	}
	return rest[:i], rest[i+1:], true
}

// ---- RefTargetID: the one renderer and the one parser ----
//
//	id     = head ".result" { seg }
//	head   = "s" N | "setup" N | "probe" N "." N | "plan:" component ":" hole
//	seg    = "." ident | "[" index "]" | "[" json-string "]"
//
// N is a positive integer, index a non-negative one, both without leading zeros. A member whose name is
// an ident ([A-Za-z_$][A-Za-z0-9_$-]*) renders ".name"; any other name renders as a JSON string in
// brackets (encoded without HTML escaping), so every path renders to exactly one id; the parser accepts
// only that canonical rendering.

// The grammar's terminals, as regular-expression fragments. The parser and the setup-ref pattern
// (setupRefPattern) are both built from them.
const (
	identFrag  = `[A-Za-z_$][A-Za-z0-9_$-]*`
	posFrag    = `[1-9][0-9]*`
	indexFrag  = `(?:0|[1-9][0-9]*)`
	quotedFrag = `"(?:[^"\\\x00-\x1f]|\\.)*"`
	segFrag    = `(?:\.` + identFrag + `|\[` + indexFrag + `\]|\[` + quotedFrag + `\])`
)

var (
	identRE   = regexp.MustCompile(`^` + identFrag)
	positive  = regexp.MustCompile(`^` + posFrag)
	nonNegRE  = regexp.MustCompile(`^` + indexFrag)
	wholeName = regexp.MustCompile(`^` + identFrag + `$`)
)

// setupRefPattern admits a reference to a free setup call's result, "setup<i>.result<path>", by the
// RefTargetID grammar. The setup list is the engineer's, so those targets are known only once it is
// filled; Check resolves them against the fill's own earlier setup calls (and ParseRefTargetID holds
// them to the canonical rendering).
const setupRefPattern = `^setup` + posFrag + `\.result` + segFrag + `*$`

func renderPath(path []PathSeg) string {
	var b strings.Builder
	for _, seg := range path {
		switch s := seg.(type) {
		case Member:
			if wholeName.MatchString(s.Name) {
				b.WriteString("." + s.Name)
			} else {
				b.WriteString("[" + quoteName(s.Name) + "]")
			}
		case Index:
			b.WriteString("[" + strconv.Itoa(s.N) + "]")
		}
	}
	return b.String()
}

// quoteName is a member name as a JSON string, without HTML escaping ("a<b" stays literal).
func quoteName(name string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(name) // a string always encodes
	return strings.TrimSuffix(b.String(), "\n")
}

// ParseRefTargetID is the inverse of the renderer: the source and path a RefTargetID names. Only the
// canonical rendering parses: refTargetID(from, path) == id.
func ParseRefTargetID(id RefTargetID) (RefSource, []PathSeg, error) {
	from, rest, err := parseRefHead(string(id))
	if err != nil {
		return nil, nil, fmt.Errorf("testplan: ref target %q: %w", id, err)
	}
	path, err := parseRefPath(rest)
	if err != nil {
		return nil, nil, fmt.Errorf("testplan: ref target %q: %w", id, err)
	}
	if canonical := refTargetID(from, path); canonical != id {
		return nil, nil, fmt.Errorf("testplan: ref target %q is not canonical; it renders as %q", id, canonical)
	}
	return from, path, nil
}

// parseRefHead reads the head and ".result"; rest is the path.
func parseRefHead(s string) (RefSource, string, error) {
	if body, ok := strings.CutPrefix(s, "plan:"); ok {
		return parsePlanHead(body)
	}
	from, rest, err := parseCallHead(s)
	if err != nil {
		return nil, "", err
	}
	rest, ok := strings.CutPrefix(rest, ".result")
	if !ok {
		return nil, "", fmt.Errorf("want .result after the source")
	}
	return from, rest, nil
}

// parsePlanHead reads "<component>:<hole>.result" after "plan:".
func parsePlanHead(body string) (RefSource, string, error) {
	component, hole, found := strings.Cut(body, ":")
	hole, rest, hasResult := strings.Cut(hole, ".result")
	if !found || component == "" || hole == "" || !hasResult {
		return nil, "", fmt.Errorf("want plan:<component>:<hole>.result")
	}
	// A plan hole's scenario is its id's first segment (the HoleID grammar).
	scn, _, _ := strings.Cut(hole, "/")
	return PlanLiteral{Component: component, Scenario: scn, Hole: HoleID(hole)}, rest, nil
}

// parseCallHead reads "s<seq>", "setup<i>" or "probe<seq>.<n>".
func parseCallHead(s string) (RefSource, string, error) {
	switch {
	case strings.HasPrefix(s, "setup"):
		n, rest, err := readInt(strings.TrimPrefix(s, "setup"), positive)
		return SetupResult{Index: n}, rest, err
	case strings.HasPrefix(s, "probe"):
		return parseProbeHead(strings.TrimPrefix(s, "probe"))
	case strings.HasPrefix(s, "s"):
		n, rest, err := readInt(strings.TrimPrefix(s, "s"), positive)
		return StepResult{Seq: n}, rest, err
	}
	return nil, "", fmt.Errorf("want s<seq>, setup<i>, probe<seq>.<n> or plan:<component>:<hole>")
}

func parseProbeHead(s string) (RefSource, string, error) {
	seq, rest, err := readInt(s, positive)
	if err != nil {
		return nil, "", err
	}
	rest, ok := strings.CutPrefix(rest, ".")
	if !ok {
		return nil, "", fmt.Errorf("want probe<seq>.<n>")
	}
	n, rest, err := readInt(rest, positive)
	return ProbeResult{Seq: seq, N: n}, rest, err
}

// readInt reads the integer re matches at the start of s.
func readInt(s string, re *regexp.Regexp) (int, string, error) {
	m := re.FindString(s)
	if m == "" {
		return 0, "", fmt.Errorf("want a number at %q", s)
	}
	n, err := strconv.Atoi(m)
	return n, s[len(m):], err
}

// parseRefPath reads the segments of a rendered path.
func parseRefPath(s string) ([]PathSeg, error) {
	path := []PathSeg{}
	for s != "" {
		seg, rest, err := parseRefSeg(s)
		if err != nil {
			return nil, err
		}
		path, s = append(path, seg), rest
	}
	return path, nil
}

func parseRefSeg(s string) (PathSeg, string, error) {
	if rest, ok := strings.CutPrefix(s, "."); ok {
		name := identRE.FindString(rest)
		if name == "" {
			return nil, "", fmt.Errorf("want a member name at %q", s)
		}
		return Member{Name: name}, rest[len(name):], nil
	}
	rest, ok := strings.CutPrefix(s, "[")
	if !ok {
		return nil, "", fmt.Errorf("want .name or [ at %q", s)
	}
	if strings.HasPrefix(rest, `"`) {
		return parseQuotedMember(rest)
	}
	n, rest, err := readInt(rest, nonNegRE)
	if err != nil {
		return nil, "", err
	}
	rest, ok = strings.CutPrefix(rest, "]")
	if !ok {
		return nil, "", fmt.Errorf("want ] at %q", rest)
	}
	return Index{N: n}, rest, nil
}

// parseQuotedMember reads `"name"]`: a member whose name is not an ident.
func parseQuotedMember(s string) (PathSeg, string, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	var name string
	if err := dec.Decode(&name); err != nil {
		return nil, "", fmt.Errorf("want a quoted member name at %q", s)
	}
	rest, ok := strings.CutPrefix(s[dec.InputOffset():], "]")
	if !ok || wholeName.MatchString(name) {
		return nil, "", fmt.Errorf("want ] after a quoted name that is not an ident at %q", s)
	}
	return Member{Name: name}, rest, nil
}

// refTargetID renders the target's canonical id from its source and path.
func refTargetID(from RefSource, path []PathSeg) RefTargetID {
	var head string
	switch s := from.(type) {
	case StepResult:
		head = "s" + strconv.Itoa(s.Seq)
	case SetupResult:
		head = "setup" + strconv.Itoa(s.Index)
	case ProbeResult:
		head = "probe" + strconv.Itoa(s.Seq) + "." + strconv.Itoa(s.N)
	case PlanLiteral:
		head = "plan:" + s.Component + ":" + string(s.Hole)
	}
	return RefTargetID(head + ".result" + renderPath(path))
}

// ---- teaching ----

// teachTable is the form's teaching: one line per FillKind (PlanForm.Teach), generated by gen-teach from
// each Fill variant's doc comment (teach.gen.go).
func teachTable() map[FillKind]string { return maps.Clone(teachFill) }

// newHole is a hole. A hole that accepts nothing (an unresolved op's expect, a reply the harness cannot
// observe) carries an empty Accepts, never a missing one.
func newHole(id HoleID, kind HoleKind, accepts []FillKind) Hole {
	if accepts == nil {
		accepts = []FillKind{}
	}
	return Hole{ID: id, Kind: kind, Accepts: accepts}
}
