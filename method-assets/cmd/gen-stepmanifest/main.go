// Command gen-stepmanifest regenerates stepmanifest.gen.go — the per-step
// prompt-surface manifest — from the embedded .claude assets.
//
// It derives, never invents. Every field traces to a source that already
// exists and is already asserted by another test in this package:
//
//	Agent  <- the command's "**Agent + skills.**" line (commandwrites_test.go
//	          parses the same line for the write-verb gate)
//	Skills <- the [[wikilinks]] on that line, transitively closed over
//	          skill-to-skill links so no seated skill points at an unseated one
//	Tools  <- the agent charter's `tools:` frontmatter (frontmatter_test.go
//	          asserts its read/write membership), narrowed to the step's job
//	          mode and to whether the step is a project-design step, minus the
//	          tools the step withdraws (methodassets.WithdrawnTools)
//
// Run from the module root:
//
//	go run ./cmd/gen-stepmanifest
//
// -o writes the generated source somewhere else instead. That is how the drift
// gate (stepmanifest_test.go's TestStepManifestRegenerationIsNoOp) regenerates
// and diffs WITHOUT rewriting the committed file: a check must not mutate the
// tree it is checking.
//
// stepmanifest_test.go fails if the committed file differs from this output.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/format"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	methodassets "github.com/mixofreality-studio/archistrator-platform/method-assets"
)

// defaultOutPath is the committed manifest, relative to the module root.
const defaultOutPath = "stepmanifest.gen.go"

// ---------------------------------------------------------------------------
// job modes
// ---------------------------------------------------------------------------

const (
	modeDraft     = "draft"
	modeCritique  = "critique"
	modeAnswer    = "answer"
	modeConstruct = "construct"
)

// orchestrationCommands are human-facing or server-assembled commands that are
// NEVER dispatched to an agent, so they get no manifest: /system-design and
// /project-design are operator entry points, /add-use-case and
// /implement-project are driven interactively, and /sdp-review is assembled
// server-side from committed slots.
var orchestrationCommands = map[string]bool{
	"system-design":     true,
	"project-design":    true,
	"add-use-case":      true,
	"implement-project": true,
	"sdp-review":        true,
}

// modeFor derives a command's job mode from its slug — the same suffix
// convention projectstateaccess.go's CommandFor/DesignCommandFor emit.
func modeFor(slug string) string {
	switch {
	case strings.HasPrefix(slug, "design-answer"):
		return modeAnswer
	case strings.HasSuffix(slug, "-critique"):
		return modeCritique
	case strings.HasSuffix(slug, "-draft"):
		return modeDraft
	default:
		// The construction phase commands: <type>-requirements,
		// -detailed-design, -test-plan, -construction, -integration.
		return modeConstruct
	}
}

// composedVerbModes mirrors cmd/aiarch-state-mcp's composedVerbs registry: the
// job modes in which each hand-curated verb is registered at all. A manifest
// may never grant a verb its mode cannot serve. Keep in sync with tools.go —
// stepmanifest_test.go asserts every name here is a real registered verb.
var composedVerbModes = map[string][]string{
	// ambient-kind-independent reads: legal in every mode, construct included
	"listResearchSources": {modeDraft, modeCritique, modeAnswer, modeConstruct},
	"getResearchSource":   {modeDraft, modeCritique, modeAnswer, modeConstruct},
	"getCommittedSlot":    {modeDraft, modeCritique, modeAnswer, modeConstruct},
	"publishDraft":        {modeDraft, modeCritique, modeAnswer, modeConstruct},
	// reads that resolve the ambient artifact Kind — construct sets no Kind
	"getDraftSlot":    {modeDraft, modeCritique, modeAnswer},
	"getCritique":     {modeDraft, modeCritique, modeAnswer},
	"getReviewThread": {modeDraft, modeCritique, modeAnswer},
	// mode-specific writes
	"setCritiqueVerdict":     {modeCritique},
	"putDraftModel":          {modeDraft},
	"respondToReviewComment": {modeDraft, modeAnswer},
	"recordServiceContract":  {modeConstruct},
	"recordPhaseArtifact":    {modeConstruct},
	"recordTestingState":     {modeConstruct},
	"reportPlanDefect":       {modeConstruct},
	"reportPlanBlocker":      {modeConstruct},
	"reportUpstreamDefect":   {modeDraft, modeConstruct},
	// the read of the operator's steer for this attempt: every mode that runs a
	// lifecycle task (draft, critique, construct) — not answer
	"getOperatorNotes": {modeDraft, modeCritique, modeConstruct},
	// the step's own gate: every lifecycle task runs its checks. NOT answer mode
	// (ruling R53): an answer job is not a lifecycle task, carries no task spec
	// (R30), and so has no checks for run_checks to resolve.
	"run_checks": {modeDraft, modeCritique, modeConstruct},
}

// modeImplicitVerbs are the composed verbs EVERY step of a mode is granted,
// whatever its charter lists. getOperatorNotes is the operator's steer for
// the attempt (a dispatch note, a send-back, retry or re-queue note): every draft,
// critique and construct command tells the agent to call it first, so every such
// step must hold it —
// a step whose charter predates the tool would otherwise have it filtered out
// of its surface (archistrator B1, amendment §C.1 finding H9). run_checks is
// the step's own gate: every lifecycle step runs its checks, whatever its
// charter lists. Answer mode has none (ruling R53): it runs no task spec.
var modeImplicitVerbs = map[string][]string{
	modeDraft:     {"getOperatorNotes", "run_checks"},
	modeCritique:  {"getOperatorNotes", "run_checks"},
	modeConstruct: {"getOperatorNotes", "run_checks"},
}

// commandVerbs are composed verbs ONE command is granted, whatever its charter lists: a charter
// spans every step its agent runs, and these verbs belong to one step. reportPlanDefect is
// integration's allegation that a named scenario's binding is wrong. It reaches the commands
// of the lifecycles that declare the route; the shared integration lifecycle's activities are
// refused by the verb itself. reportUpstreamDefect is the architecture draft's report that a
// core-use-case node has no call to make (its lifecycle task declares sendsUpstreamTo).
// reportPlanBlocker is a test-plan step's report that its plan is blocked only by design findings
// (SPEC §9): the service and frontend test-plan steps hold it (an acceptance plan has no
// contract, so no blocker of its own); the test engineer's harness and perf steps do not.
var commandVerbs = map[string][]string{
	"service-integration":  {"reportPlanDefect"},
	"frontend-integration": {"reportPlanDefect"},
	"system-draft":         {"reportUpstreamDefect"},
	"service-test-plan":    {"reportPlanBlocker"},
	"frontend-test-plan":   {"reportPlanBlocker"},
}

// withCommandVerbs adds a command's own verbs to its tool list, sorted and without duplicates.
func withCommandVerbs(tools []string, slug string) []string {
	for _, v := range commandVerbs[slug] {
		if name := "mcp__aiarch-state__" + v; !contains(tools, name) {
			tools = append(tools, name)
		}
	}
	sort.Strings(tools)
	return tools
}

// withoutWithdrawn removes the tools the command withdraws from its charter's
// grant (methodassets.WithdrawnTools): a charter spans every step its agent
// runs, and the test-plan steps withdraw Bash.
func withoutWithdrawn(tools []string, slug string) []string {
	withdrawn := methodassets.WithdrawnTools(slug)
	return slices.DeleteFunc(tools, func(t string) bool { return slices.Contains(withdrawn, t) })
}

// withModeImplicit adds the mode-implicit verbs to an already-narrowed tool
// list, sorted and without duplicates.
func withModeImplicit(tools []string, mode string) []string {
	for _, v := range modeImplicitVerbs[mode] {
		if name := "mcp__aiarch-state__" + v; !contains(tools, name) {
			tools = append(tools, name)
		}
	}
	sort.Strings(tools)
	return tools
}

// projectDesignVerbs are the raw generated tools that serve Phase 2 (project
// design) ONLY — the estimation engines, the cross-branch project read, and
// the manager-facing intervention/review proposals. This is the founder's
// headline case: a system-design step must not carry the project-design tool
// surface. Granted only to projectDesignCommands.
var projectDesignVerbs = map[string]bool{
	"estimationComputeNetwork":         true,
	"estimationEstimateForOption":      true,
	"estimationDerivePlan":             true,
	"estimationComputeEarnedValue":     true,
	"designSessionReadProjectOnBranch": true,
	"interventionDecideOnVariance":     true,
	"reviewProposeReviews":             true,
}

// projectDesignCommands are the Phase 2 artifact steps — the only steps that
// may hold projectDesignVerbs.
var projectDesignCommands = map[string]bool{
	"planning-assumptions-draft":  true,
	"activity-list-draft":         true,
	"network-draft":               true,
	"normal-solution-draft":       true,
	"subcritical-solution-draft":  true,
	"compressed-solution-draft":   true,
	"decompressed-solution-draft": true,
	"risk-model-draft":            true,
}

// ---------------------------------------------------------------------------
// parsing
// ---------------------------------------------------------------------------

var (
	agentPathRe = regexp.MustCompile(`\.claude/agents/([a-z-]+)\.md`)
	wikilinkRe  = regexp.MustCompile(`\[\[([a-z0-9-]+)\]\]`)
	toolLineRe  = regexp.MustCompile(`^\s+-\s+(\S+)\s*$`)
)

func main() {
	out := flag.String("o", defaultOutPath, "write the generated manifest to this path instead of the committed one")
	flag.Parse()
	if err := run(*out); err != nil {
		fmt.Fprintln(os.Stderr, "gen-stepmanifest:", err)
		os.Exit(1)
	}
}

func run(outPath string) error {
	files, err := methodassets.ClaudeFiles()
	if err != nil {
		return err
	}

	skillLinks := parseSkillGraph(files)
	charters := parseCharters(files)

	manifests := map[string]methodassets.StepManifest{}
	for path, body := range files {
		slug, ok := commandSlug(path)
		if !ok || orchestrationCommands[slug] {
			continue
		}
		m, merr := manifestFor(slug, string(body), skillLinks, charters)
		if merr != nil {
			return merr
		}
		manifests[slug] = m
	}
	if len(manifests) == 0 {
		return fmt.Errorf("no dispatchable commands found in the asset set")
	}

	src, ferr := render(manifests)
	if ferr != nil {
		return ferr
	}
	return os.WriteFile(outPath, src, 0o600)
}

func commandSlug(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, ".claude/commands/")
	if !ok || !strings.HasSuffix(rest, ".md") || strings.Contains(rest, "/") {
		return "", false
	}
	return strings.TrimSuffix(rest, ".md"), true
}

// manifestFor builds one step's manifest from its command body.
func manifestFor(slug, body string, skillLinks map[string][]string, charters map[string]charter) (methodassets.StepManifest, error) {
	line := agentSkillsLine(body)
	if line == "" {
		return methodassets.StepManifest{}, fmt.Errorf("command %q has no %q line (add one, or list it in orchestrationCommands)", slug, "**Agent + skills.**")
	}

	agent := ""
	if m := agentPathRe.FindStringSubmatch(line); m != nil {
		agent = m[1]
	}
	if agent == "" {
		return methodassets.StepManifest{}, fmt.Errorf("command %q names no agent charter on its Agent + skills line", slug)
	}

	seeds := []string{}
	for _, m := range wikilinkRe.FindAllStringSubmatch(line, -1) {
		seeds = append(seeds, m[1])
	}
	skills := closeOver(seeds, skillLinks)

	c, ok := charters[agent]
	if !ok {
		return methodassets.StepManifest{}, fmt.Errorf("command %q names agent %q, which has no charter", slug, agent)
	}
	if c.model == "" {
		return methodassets.StepManifest{}, fmt.Errorf("charter %s has no model: line", agent)
	}

	mode := modeFor(slug)
	tools := withoutWithdrawn(withCommandVerbs(withModeImplicit(allowedTools(c.tools, mode, projectDesignCommands[slug]), mode), slug), slug)

	return methodassets.StepManifest{
		Command: slug,
		Agent:   agent,
		Skills:  skills,
		Tools:   tools,
		Mode:    mode,
		Model:   c.model,
	}, nil
}

// agentSkillsLine returns the command's "**Agent + skills.**" line.
func agentSkillsLine(body string) string {
	for l := range strings.SplitSeq(body, "\n") {
		if strings.Contains(l, "Agent + skills") {
			return l
		}
	}
	return ""
}

// allowedTools narrows a charter's declared tools to what this step may hold:
// built-ins pass through; a composed verb passes only if its registry serves
// this mode; a project-design verb passes only for a project-design step; any
// other raw read passes through (they are side-effect-free and cheap).
func allowedTools(charter []string, mode string, isProjectDesign bool) []string {
	out := []string{}
	for _, t := range charter {
		if toolAllowed(t, mode, isProjectDesign) {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out
}

// toolAllowed decides one charter tool against the step: a built-in always
// passes, a composed verb passes only in the modes its registry serves, a
// project-design verb passes only on a project-design step, and every other
// raw read passes.
func toolAllowed(tool, mode string, isProjectDesign bool) bool {
	verb, isMCP := strings.CutPrefix(tool, "mcp__aiarch-state__")
	if !isMCP {
		return true
	}
	if modes, composed := composedVerbModes[verb]; composed {
		return contains(modes, mode)
	}
	return isProjectDesign || !projectDesignVerbs[verb]
}

// parseSkillGraph maps each skill name to the skill names its body links to.
func parseSkillGraph(files map[string][]byte) map[string][]string {
	known := knownSkills(files)
	graph := map[string][]string{}
	for p, body := range files {
		n, ok := skillName(p)
		if !ok {
			continue
		}
		if links := skillLinks(n, body, known); len(links) > 0 {
			graph[n] = append(graph[n], links...)
		}
	}
	return graph
}

// knownSkills is the set of skill names seated anywhere in the asset tree.
func knownSkills(files map[string][]byte) map[string]bool {
	known := map[string]bool{}
	for p := range files {
		if n, ok := skillName(p); ok {
			known[n] = true
		}
	}
	return known
}

// skillLinks returns, in body order, the seated skills one file of skill `name`
// links to. A self-link, or a link to a name no skill is seated under, is not
// an edge.
func skillLinks(name string, body []byte, known map[string]bool) []string {
	var out []string
	for _, m := range wikilinkRe.FindAllStringSubmatch(string(body), -1) {
		if target := m[1]; known[target] && target != name {
			out = append(out, target)
		}
	}
	return out
}

func skillName(p string) (string, bool) {
	rest, ok := strings.CutPrefix(p, ".claude/skills/")
	if !ok {
		return "", false
	}
	before, _, ok0 := strings.Cut(rest, "/")
	if !ok0 {
		return "", false
	}
	return before, true
}

// closeOver returns the transitive closure of seeds over the skill link graph,
// sorted. Closure — rather than the two directly-named skills — is what
// guarantees a seated skill never contains a [[link]] to an unseated one.
func closeOver(seeds []string, graph map[string][]string) []string {
	seen := map[string]bool{}
	stack := append([]string{}, seeds...)
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[n] {
			continue
		}
		seen[n] = true
		stack = append(stack, graph[n]...)
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// charter is what the generator reads from one agent charter's frontmatter.
type charter struct {
	tools []string
	model string
}

// parseCharters maps each agent stem to its `tools:` list and `model:` line.
func parseCharters(files map[string][]byte) map[string]charter {
	out := map[string]charter{}
	for p, body := range files {
		rest, ok := strings.CutPrefix(p, ".claude/agents/")
		if !ok || !strings.HasSuffix(rest, ".md") {
			continue
		}
		out[strings.TrimSuffix(rest, ".md")] = charter{tools: parseToolsBlock(string(body)), model: parseModel(string(body))}
	}
	return out
}

// parseModel extracts the `model:` line from a charter's frontmatter.
func parseModel(body string) string {
	fm, _, ok := strings.Cut(strings.TrimPrefix(body, "---\n"), "\n---")
	if !ok {
		return ""
	}
	for l := range strings.SplitSeq(fm, "\n") {
		if v, ok := strings.CutPrefix(l, "model:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// parseToolsBlock extracts the YAML `tools:` sequence from a charter's
// frontmatter. It stops at the frontmatter terminator or the next key, so
// prose in the body can never bleed into the list.
func parseToolsBlock(body string) []string {
	fm, _, ok := strings.Cut(strings.TrimPrefix(body, "---\n"), "\n---")
	if !ok {
		return nil
	}
	tools := []string{}
	inBlock := false
	for l := range strings.SplitSeq(fm, "\n") {
		if strings.HasPrefix(l, "tools:") {
			inBlock = true
			continue
		}
		if !inBlock {
			continue
		}
		m := toolLineRe.FindStringSubmatch(l)
		if m == nil {
			break // next key, or a non-item line: the sequence ended
		}
		tools = append(tools, m[1])
	}
	return tools
}

func contains(hay []string, needle string) bool {
	return slices.Contains(hay, needle)
}

// ---------------------------------------------------------------------------
// rendering
// ---------------------------------------------------------------------------

func render(manifests map[string]methodassets.StepManifest) ([]byte, error) {
	slugs := make([]string, 0, len(manifests))
	for s := range manifests {
		slugs = append(slugs, s)
	}
	sort.Strings(slugs)

	var b bytes.Buffer
	b.WriteString("// Code generated by cmd/gen-stepmanifest; DO NOT EDIT.\n\n")
	b.WriteString("package methodassets\n\n")
	b.WriteString("// stepManifests is the per-step prompt surface, one entry per dispatchable\n")
	b.WriteString("// command slug. See stepmanifest.go for what each field means and\n")
	b.WriteString("// cmd/gen-stepmanifest for how each is derived.\n")
	b.WriteString("var stepManifests = map[string]StepManifest{\n")
	for _, s := range slugs {
		m := manifests[s]
		fmt.Fprintf(&b, "\t%q: {\n", s)
		fmt.Fprintf(&b, "\t\tCommand: %q,\n", m.Command)
		fmt.Fprintf(&b, "\t\tAgent:   %q,\n", m.Agent)
		fmt.Fprintf(&b, "\t\tMode:    %q,\n", m.Mode)
		fmt.Fprintf(&b, "\t\tModel:   %q,\n", m.Model)
		fmt.Fprintf(&b, "\t\tSkills:  []string{%s},\n", quoteList(m.Skills))
		fmt.Fprintf(&b, "\t\tTools:   []string{%s},\n", quoteList(m.Tools))
		b.WriteString("\t},\n")
	}
	b.WriteString("}\n")
	return format.Source(b.Bytes())
}

func quoteList(xs []string) string {
	if len(xs) == 0 {
		return ""
	}
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = fmt.Sprintf("%q", x)
	}
	return "\n\t\t\t" + strings.Join(parts, ",\n\t\t\t") + ",\n\t\t"
}
