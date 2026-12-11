package methodassets

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestWorkflowTemplates(t *testing.T) {
	for _, name := range []string{"aiarch-design.yml.tmpl", "aiarch-construct.yml.tmpl"} {
		body, err := assetsFS.ReadFile("assets/workflows/" + name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s := string(body)
		if strings.Contains(s, "design_prompt") {
			t.Errorf("%s: raw design_prompt input must be gone (thin dispatch)", name)
		}
		if !strings.Contains(s, "/${{ inputs.command }}") {
			t.Errorf("%s: prompt must be the thin slash-command invocation", name)
		}
		if !strings.Contains(s, "[[.AppSlug]]") {
			t.Errorf("%s: allowed_bots must be templated on [[.AppSlug]]", name)
		}
	}
	// Construct must NOT build the MCP from source (app repos have no server source).
	c, _ := assetsFS.ReadFile("assets/workflows/aiarch-construct.yml.tmpl")
	if strings.Contains(string(c), "go build ./cmd/aiarch-state-mcp") {
		t.Error("construct template still builds MCP from checked-out source; must go install [[.StateMcpModulePath]]@[[.StateMcpModuleVersion]]")
	}
}

// TestWorkflowTemplatesScopeThePromptSurface pins the CLOUD rail's half of the
// per-step scoping. The local executor is covered by its own tests; without
// this, the two rails could silently diverge and the same step would carry a
// different context in CI than it does locally — the exact defect that makes a
// benchmark result untransferable to production.
func TestWorkflowTemplatesScopeThePromptSurface(t *testing.T) {
	for _, name := range []string{"aiarch-design.yml.tmpl", "aiarch-construct.yml.tmpl"} {
		body, err := assetsFS.ReadFile("assets/workflows/" + name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s := string(body)

		// The seat step must scope to this step, not render all 59 commands, and the
		// MCP server must know the step, or it registers the full tool catalog. Both
		// workflows map every value through env: and build the config with jq
		// (construct_injection_test.go, workflow_injection_test.go).
		seat, stamp := `seat-assets --dest . --command "${AIARCH_COMMAND}"`, `AIARCH_COMMAND: $command`
		if !strings.Contains(s, seat) {
			t.Errorf("%s: seat step must scope the surface with --command", name)
		}
		if !strings.Contains(s, stamp) {
			t.Errorf("%s: MCP config must stamp AIARCH_COMMAND (the step manifest key)", name)
		}
		// Prompt-surface isolation: without this the runner's ambient ~/.claude
		// (plugins, skills, agents) loads into the dispatched agent.
		if !strings.Contains(s, "--setting-sources project") {
			t.Errorf("%s: claude_args must pass --setting-sources project", name)
		}
		if !strings.Contains(s, "--strict-mcp-config") {
			t.Errorf("%s: claude_args must keep --strict-mcp-config", name)
		}
		// The built-in surface is the task spec's allowlist (--tools), resolved by
		// the binary from the same code the server hashed. The old deny path
		// (step-tools --disallowed) is gone: an allowlist cannot silently admit a
		// tool a future CLI adds.
		if !strings.Contains(s, "--tools '${{ steps.spec.outputs.builtin }}'") {
			t.Errorf("%s: claude_args must restrict the built-ins to the spec's allowlist", name)
		}
		if !strings.Contains(s, "--model ${{ steps.spec.outputs.model }}") {
			t.Errorf("%s: claude_args must run the spec's model", name)
		}
	}
}

// TestWorkflowTemplatesRunTheSpec pins the job half of the agent task spec
// (spec §5.2): the job recomputes the spec and refuses a drifted hash, runs the
// agent on the spec's model and built-in allowlist, then gates the edit scope,
// runs the full check set, uploads the logs, records the CheckRun and fails red.
func TestWorkflowTemplatesRunTheSpec(t *testing.T) {
	for _, name := range []string{"aiarch-construct.yml.tmpl", "aiarch-design.yml.tmpl"} {
		raw, err := assetsFS.ReadFile("assets/workflows/" + name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		body := string(raw)
		for _, want := range []string{
			`task-spec --activity "${AIARCH_ACTIVITY_ID}" --task "${AIARCH_TASK_ID}"`,
			`if [ "${got}" != "${AIARCH_SPEC_HASH}" ]; then`,
			`steps.spec.outputs.model`,
			`--tools '${{ steps.spec.outputs.builtin }}'`,
			`edit-scope --spec`,
			`run-checks --gate --spec`,
			`record-check-run --spec`,
			`name: check-results-${{ inputs.activity_id }}-${{ github.run_id }}-${{ github.run_attempt }}`,
			// One run id and artifact per attempt; no empty commit on a re-record.
			`run_id="gh-${GITHUB_RUN_ID}-${GITHUB_RUN_ATTEMPT}"`,
			`--artifact "check-results-${AIARCH_ACTIVITY_ID}-${GITHUB_RUN_ID}-${GITHUB_RUN_ATTEMPT}"`,
			`git diff --cached --quiet || git -c`,
			// A missing spec field fails rather than reading as "null".
			`jq -er .model.id`, `jq -er '.tools.builtin | join(",")'`,
			// The edit-scope CLI takes commit SHAs only: main is pinned before the
			// agent, from full history, and passed through env; --no-main when absent.
			"fetch-depth: 0",
			`git fetch --no-tags --unshallow origin`,
			`main_sha="$(git rev-parse --verify "refs/remotes/origin/main^{commit}")"`,
			`echo "main_sha=${main_sha}" >> "$GITHUB_OUTPUT"`,
			// Ruling R12: runs on one branch queue, never cancel; bounded.
			"cancel-in-progress: false", "timeout-minutes: 90", "timeout-minutes: 25", "timeout-minutes: 45",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: missing %q", name, want)
			}
		}
		// The pinned base and main reach the edit-scope gate. In the design workflow
		// they stay in the job; in construct they cross to the gate job as the
		// construct job's spec-step outputs (sealed before the agent ran), and the
		// gate judges the verified candidate rather than whatever origin holds.
		scope := []string{
			"AIARCH_MAIN_SHA: ${{ steps.spec.outputs.main_sha }}",
			`--base "${AIARCH_BASE}" --head "$(git rev-parse FETCH_HEAD)" --main "${AIARCH_MAIN_SHA}"`,
			`--base "${AIARCH_BASE}" --head "$(git rev-parse FETCH_HEAD)" --no-main`,
		}
		if name == "aiarch-construct.yml.tmpl" {
			scope = []string{
				"main_sha: ${{ steps.spec.outputs.main_sha }}", "base: ${{ steps.spec.outputs.base }}",
				"MAIN_SHA: ${{ needs.construct.outputs.main_sha }}", "BASE: ${{ needs.construct.outputs.base }}",
				`printf 'AIARCH_MAIN_SHA=%s\n' "${MAIN_SHA}"`, `printf 'AIARCH_BASE=%s\n' "${BASE}"`,
				`--base "${AIARCH_BASE}" --head "${AIARCH_CANDIDATE}" --main "${AIARCH_MAIN_SHA}"`,
				`--base "${AIARCH_BASE}" --head "${AIARCH_CANDIDATE}" --no-main`,
			}
		}
		for _, want := range scope {
			if !strings.Contains(body, want) {
				t.Errorf("%s: missing %q", name, want)
			}
		}
		gones := []string{"Fail on a red scenario run"}
		if name == "aiarch-construct.yml.tmpl" {
			// The design workflow keeps the deny path for ANSWER jobs only (R30,
			// pinned by workflow_answer_test.go).
			gones = append(gones, "--disallowedTools", "step-tools --command", "steps.steptools")
		}
		for _, gone := range gones {
			if strings.Contains(body, gone) {
				t.Errorf("%s: still has %q", name, gone)
			}
		}
		if !strings.Contains(body, "group: aiarch-construct-${{ inputs.activity_id }}") &&
			!strings.Contains(body, "group: aiarch-design-${{ inputs.target_branch }}") {
			t.Errorf("%s: the concurrency group must be keyed on the branch the runs push to", name)
		}
		if strings.Contains(body, "group: aiarch-cp-") {
			t.Errorf("%s: the concurrency group must not be keyed on the per-run dedup token", name)
		}
		// Order: the spec is resolved before the agent; every gate follows it.
		agent := strings.Index(body, "uses: anthropics/claude-code-action@v1")
		if at := strings.Index(body, "name: Resolve the task spec"); at < 0 || at > agent {
			t.Errorf("%s: the task spec must be resolved before the agent step", name)
		}
		if at := strings.Index(body, `echo "main_sha=${main_sha}"`); at < 0 || at > agent {
			t.Errorf("%s: main must be pinned before the agent step can move any ref", name)
		}
		if at := strings.Index(body, "name: Keep check output out of commits"); at < 0 || at > agent {
			t.Errorf("%s: check output must be excluded from commits before the agent step (R28)", name)
		}
		at := agent
		for _, step := range []string{
			"name: Gate the edit scope", "name: Run the checks", "name: Upload check results",
			"name: Record the check run", "name: Fail on a red check",
		} {
			i := strings.Index(body, step)
			if i < at {
				t.Errorf("%s: %q is missing or out of order (agent, edit scope, checks, upload, record, fail)", name, step)
				continue
			}
			at = i
		}
	}
}

// TestWorkflowJobsDeclareTimeout pins that every job in both templates bounds its
// own runtime: a job without timeout-minutes inherits GitHub's 360-minute default.
func TestWorkflowJobsDeclareTimeout(t *testing.T) {
	jobKey := regexp.MustCompile(`^  ([A-Za-z0-9_-]+):\s*$`)
	for _, name := range []string{"aiarch-design.yml.tmpl", "aiarch-construct.yml.tmpl"} {
		raw, err := assetsFS.ReadFile("assets/workflows/" + name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		inJobs, job, jobs := false, "", map[string]bool{}
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, "jobs:") {
				inJobs = true
				continue
			}
			if !inJobs {
				continue
			}
			if line != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "#") {
				break // next top-level key
			}
			if m := jobKey.FindStringSubmatch(line); m != nil {
				job = m[1]
				jobs[job] = false
			} else if job != "" && strings.HasPrefix(line, "    timeout-minutes:") {
				jobs[job] = true
			}
		}
		if len(jobs) == 0 {
			t.Fatalf("%s: found no jobs", name)
		}
		for j, ok := range jobs {
			if !ok {
				t.Errorf("%s: job %q declares no timeout-minutes", name, j)
			}
		}
	}
}

// TestWorkflowTemplatesUploadTheExecutionLog pins the cloud half of typed failure causes (FPC plan
// 6, Task 6.4): the server tells a run that never reached the model from one the agent failed by the
// agent's own transcript, so the construct workflow gives the agent step an id and uploads the file
// claude-code-action wrote, whatever the agent's outcome, under the name the server looks for.
func TestWorkflowTemplatesUploadTheExecutionLog(t *testing.T) {
	body, err := assetsFS.ReadFile("assets/workflows/aiarch-construct.yml.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	agent := regexp.MustCompile(`(?m)^      - name: Run construction step \(claude-code-action\)\n        id: agent\n`)
	if !agent.MatchString(s) {
		t.Error("the claude-code-action step must carry `id: agent`, so its execution_file output can be read")
	}
	_, after, ok := strings.Cut(s, "      - name: Upload the agent's execution log\n")
	if !ok {
		t.Fatal("the construct workflow has no `Upload the agent's execution log` step")
	}
	step, _, _ := strings.Cut(after, "\n      - name:")
	for _, want := range []string{
		"if: ${{ always() && steps.agent.outputs.execution_file != '' }}",
		"uses: actions/upload-artifact@v4",
		"name: execution-log-${{ inputs.activity_id }}-${{ github.run_id }}-${{ github.run_attempt }}",
		"path: ${{ steps.agent.outputs.execution_file }}",
		"retention-days: 90",
	} {
		if !strings.Contains(step, want) {
			t.Errorf("the upload step lacks %q:\n%s", want, step)
		}
	}
	// It runs after the agent and before the gates, so the log is kept even when a gate is red.
	if strings.Index(s, "Upload the agent's execution log") < strings.Index(s, "id: agent") ||
		strings.Index(s, "Upload the agent's execution log") > strings.Index(s, "Gate the edit scope") {
		t.Error("the upload step must sit between the agent step and the gates")
	}
}

// ghWorkflow is the slice of a GitHub Actions workflow the gate-job tests read, decoded
// from the RENDERED template (the scaffold's [[ ]] actions are gone by then, so the
// document is plain YAML).
type ghWorkflow struct {
	Jobs map[string]ghJob `yaml:"jobs"`
}

type ghJob struct {
	Needs          any               `yaml:"needs"`
	Permissions    map[string]string `yaml:"permissions"`
	If             string            `yaml:"if"`
	RunsOn         string            `yaml:"runs-on"`
	TimeoutMinutes int               `yaml:"timeout-minutes"`
	Outputs        map[string]string `yaml:"outputs"`
	Steps          []ghStep          `yaml:"steps"`
}

type ghStep struct {
	Name string            `yaml:"name"`
	ID   string            `yaml:"id"`
	If   string            `yaml:"if"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	With map[string]any    `yaml:"with"`
	Env  map[string]string `yaml:"env"`
}

// parsedConstructWorkflow decodes the rendered construct workflow as YAML.
func parsedConstructWorkflow(t *testing.T) ghWorkflow {
	t.Helper()
	var wf ghWorkflow
	if err := yaml.Unmarshal([]byte(renderedConstructWorkflow(t)), &wf); err != nil {
		t.Fatalf("the rendered construct workflow is not YAML: %v", err)
	}
	return wf
}

// scriptLines are a run: body's lines that are not shell comments.
func scriptLines(run string) []string {
	var out []string
	for l := range strings.SplitSeq(run, "\n") {
		if s := strings.TrimSpace(l); s != "" && !strings.HasPrefix(s, "#") {
			out = append(out, l)
		}
	}
	return out
}

// runs reports whether a step's script (comments aside) contains s.
func (s ghStep) runs(sub string) bool {
	return strings.Contains(strings.Join(scriptLines(s.Run), "\n"), sub)
}

// stepIndex is the index of the first step of job whose script contains sub, or -1.
func stepIndex(job ghJob, sub string) int {
	for i, s := range job.Steps {
		if s.runs(sub) {
			return i
		}
	}
	return -1
}

// TestConstructGateRunsOnSeparateJob (ruling R27 closed, earmark E3): the gates that judge
// the agent run in their own job, on a fresh runner, which takes only the pushed candidate
// commit. Nothing the agent's runner wrote (spec.json, the job env, the checkout, the
// installed binary) reaches them: the gate job checks the candidate out itself, re-resolves
// the spec and re-installs the pinned binary and the toolchains.
func TestConstructGateRunsOnSeparateJob(t *testing.T) {
	wf := parsedConstructWorkflow(t)
	construct, ok := wf.Jobs["construct"]
	if !ok {
		t.Fatal("the construct workflow has no `construct` job")
	}
	gate, ok := wf.Jobs["gate"]
	if !ok {
		t.Fatal("the construct workflow has no `gate` job: the gates still run on the agent's runner (R27)")
	}

	// needs: construct, and it runs even when construct failed or timed out: a required
	// check whose job is SKIPPED counts as passing.
	switch n := gate.Needs.(type) {
	case string:
		if n != "construct" {
			t.Errorf("gate.needs = %q, want construct", n)
		}
	case []any:
		if len(n) != 1 || n[0] != "construct" {
			t.Errorf("gate.needs = %v, want construct", n)
		}
	default:
		t.Errorf("gate.needs = %v, want construct", gate.Needs)
	}
	if !strings.Contains(gate.If, "!cancelled()") {
		t.Errorf("gate.if = %q: it must run whenever the run was not cancelled (a skipped gate reads as green)", gate.If)
	}
	// It runs the candidate's code, so it holds no grant beyond pushing the record.
	if !reflect.DeepEqual(gate.Permissions, map[string]string{"contents": "write"}) {
		t.Errorf("gate.permissions = %v, want only contents: write", gate.Permissions)
	}
	if gate.RunsOn != "ubuntu-24.04" {
		t.Errorf("gate.runs-on = %q, want ubuntu-24.04", gate.RunsOn)
	}
	if gate.TimeoutMinutes <= 0 || construct.TimeoutMinutes <= 0 {
		t.Errorf("both jobs must bound themselves: construct %d, gate %d", construct.TimeoutMinutes, gate.TimeoutMinutes)
	}
	checkConstructHandsOver(t, construct)
	checkGateOwnsItsInputs(t, gate)
	checkGateReadsOnlyTheHandOver(t, construct, gate)

	// The R27 posture comment is gone: the boundary it earmarked now exists.
	tmpl, err := assetsFS.ReadFile("assets/workflows/aiarch-construct.yml.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"POSTURE (ruling R27)", "DRIFT GUARDRAILS", "(earmarked)"} {
		if strings.Contains(string(tmpl), gone) {
			t.Errorf("the template still carries the R27 posture comment (%q)", gone)
		}
	}
}

// checkConstructHandsOver: no gate runs on the agent's runner, which hands the gate job the
// candidate it pushed after the agent.
func checkConstructHandsOver(t *testing.T, construct ghJob) {
	t.Helper()
	for _, s := range construct.Steps {
		for _, verb := range []string{"edit-scope", "run-checks", "record-check-run"} {
			if s.runs(verb) {
				t.Errorf("construct step %q runs %s: the gates belong to the gate job", s.Name, verb)
			}
		}
	}

	// The construct job hands over the candidate: it pushes the published commit to the
	// candidate ref after the agent, and exposes candidate_sha and agent_ran.
	for _, out := range []string{"candidate_sha", "agent_ran"} {
		if !strings.Contains(construct.Outputs[out], "steps.") {
			t.Errorf("construct.outputs.%s = %q, want a step output", out, construct.Outputs[out])
		}
	}
	agent, push := -1, stepIndex(construct, "refs/aiarch/candidate/${AIARCH_ACTIVITY_ID}/${GITHUB_RUN_ID}")
	for i, s := range construct.Steps {
		if s.ID == "agent" {
			agent = i
		}
	}
	if agent < 0 || push < agent {
		t.Errorf("the construct job must push the candidate ref after the agent step (agent %d, push %d)", agent, push)
	}
}

// checkGateOwnsItsInputs: the gate job checks out the candidate itself and installs its own
// binary and spec, and runs nothing from the candidate tree before the edit scope.
func checkGateOwnsItsInputs(t *testing.T, gate ghJob) {
	t.Helper()
	checkout := -1
	for i, s := range gate.Steps {
		if strings.HasPrefix(s.Uses, "actions/checkout@") {
			if s.Uses != "actions/checkout@v4" {
				t.Errorf("gate checkout uses %q, want actions/checkout@v4", s.Uses)
			}
			if ref, _ := s.With["ref"].(string); ref != "${{ needs.construct.outputs.candidate_sha }}" {
				t.Errorf("gate checkout ref = %q, want the candidate sha", ref)
			}
			checkout = i
			break
		}
	}
	if checkout < 0 {
		t.Fatal("the gate job has no checkout of its own")
	}
	install := stepIndex(gate, `go install github.com/mixofreality-studio/archistrator/server/cmd/aiarch-state-mcp@"${AIARCH_STATE_MCP_PIN}"`)
	if install < 0 {
		t.Error("the gate job must install the pinned aiarch-state-mcp itself")
	} else if pin := gate.Steps[install].Env["AIARCH_STATE_MCP_PIN"]; pin != "0123456789abcdef0123456789abcdef01234567" {
		t.Errorf("the gate's binary pin = %q, want the rendered pin", pin)
	}
	spec := stepIndex(gate, `task-spec --activity "${AIARCH_ACTIVITY_ID}" --task "${AIARCH_TASK_ID}"`)
	if spec < 0 || spec < install {
		t.Errorf("the gate job must re-resolve the spec with its own binary (task-spec at %d, install at %d)", spec, install)
	}
	if spec >= 0 && !gate.Steps[spec].runs(`if [ "${got}" != "${AIARCH_SPEC_HASH}" ]; then`) {
		t.Error("the gate's spec must be held to the dispatched hash")
	}
	// The check run's record is the last record-check-run (the red record of a run with no
	// candidate comes before the gates it stands in for).
	scope, checks, record := stepIndex(gate, "edit-scope --spec"), stepIndex(gate, "run-checks --gate --spec"), -1
	for i, s := range gate.Steps {
		if s.runs("record-check-run --spec") {
			record = i
		}
	}
	if scope < spec || checks < scope || record < checks {
		t.Errorf("the gate job must run the spec, edit scope, checks and record in order (spec %d, scope %d, checks %d, record %d)", spec, scope, checks, record)
	}
	// Nothing from the candidate tree runs before the edit scope is judged: its npm
	// dependencies install after it, and the job never runs the agent-side generators.
	if npm := stepIndex(gate, "npm ci"); npm >= 0 && npm < scope {
		t.Errorf("the gate installs the candidate's npm dependencies (step %d) before the edit scope gate (step %d)", npm, scope)
	}
	for _, gone := range []string{"make gen-tests", "gen-models", "seat-assets", ".generate"} {
		if i := stepIndex(gate, gone); i >= 0 {
			t.Errorf("gate step %q runs %q: the gate judges what was pushed, it generates nothing", gate.Steps[i].Name, gone)
		}
	}
	// The spec, the env and every other file of the agent's runner stay there. The one
	// thing the gate may download is the agent's execution log, for reporting.
	for _, s := range gate.Steps {
		if strings.HasPrefix(s.Uses, "actions/download-artifact@") {
			if name, _ := s.With["name"].(string); !strings.HasPrefix(name, "execution-log-") {
				t.Errorf("gate step %q downloads %q from the construct job: only the execution log may cross", s.Name, name)
			}
		}
		if strings.Contains(s.Uses, "claude-code-action") {
			t.Errorf("gate step %q runs the agent", s.Name)
		}
	}
}

// checkGateReadsOnlyTheHandOver: the gate reads the construct job's declared hand-over and
// nothing else; base and main_sha are the pre-agent spec-step values.
func checkGateReadsOnlyTheHandOver(t *testing.T, construct, gate ghJob) {
	t.Helper()
	// The gate reads only the construct job's declared hand-over, never another output.
	allowed := map[string]bool{"candidate_sha": true, "agent_ran": true, "base": true, "main_sha": true}
	raw, err := yaml.Marshal(gate)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`needs\.construct\.outputs\.([A-Za-z0-9_-]+)`).FindAllStringSubmatch(string(raw), -1) {
		if !allowed[m[1]] {
			t.Errorf("the gate reads needs.construct.outputs.%s: only candidate_sha, agent_ran and the pre-agent base and main_sha may cross", m[1])
		}
	}
	for out := range construct.Outputs {
		if !allowed[out] {
			t.Errorf("construct.outputs.%s: the construct job exposes only the candidate, agent_ran and the pre-agent base and main_sha", out)
		}
	}
	// base and main_sha were computed before the agent ran, from the spec step.
	for out, want := range map[string]string{"base": "${{ steps.spec.outputs.base }}", "main_sha": "${{ steps.spec.outputs.main_sha }}"} {
		if got := construct.Outputs[out]; got != want {
			t.Errorf("construct.outputs.%s = %q, want %q (the pre-agent value)", out, got, want)
		}
	}
}

// TestConstructGateRecordsRedWhenAgentProducedNothing: a gate job with no candidate to judge
// (the agent never ran, or nothing was pushed) never ends without a CheckRun, which would
// read as "nothing failed". It records a red run with cause agent-produced-nothing on the
// activity branch, one failed result per spec check, and fails the job.
func TestConstructGateRecordsRedWhenAgentProducedNothing(t *testing.T) {
	wf := parsedConstructWorkflow(t)
	gate, ok := wf.Jobs["gate"]
	if !ok {
		t.Fatal("the construct workflow has no `gate` job")
	}
	var red ghStep
	for _, s := range gate.Steps {
		if strings.Contains(s.If, "needs.construct.outputs.agent_ran != 'true'") &&
			strings.Contains(s.If, "needs.construct.outputs.candidate_sha == ''") {
			red = s
			break
		}
	}
	if red.Name == "" {
		t.Fatal("no gate step is guarded on agent_ran != 'true' || candidate_sha == ''")
	}
	for _, want := range []string{"record-check-run --spec", "agent-produced-nothing"} {
		if !red.runs(want) {
			t.Errorf("step %q does not run %q", red.Name, want)
		}
	}
	lines := scriptLines(red.Run)
	if len(lines) == 0 || strings.TrimSpace(lines[len(lines)-1]) != "exit 1" {
		t.Errorf("step %q must end with `exit 1`", red.Name)
	}
	if !strings.HasPrefix(red.If, "${{ always() &&") {
		t.Errorf("step %q must run after a failed step too: if = %q", red.Name, red.If)
	}
	// The record's artifact is uploaded for this run too.
	uploaded := false
	for _, s := range gate.Steps {
		if strings.HasPrefix(s.Uses, "actions/upload-artifact@") && strings.Contains(s.If, "steps."+red.ID+".outcome") && red.ID != "" {
			uploaded = true
		}
	}
	if !uploaded {
		t.Errorf("the check-results upload must also run after step %q (id %q)", red.Name, red.ID)
	}

	requireJQ(t)
	const spec = `{"activity":"C-orders","task":"integration","hash":"` + gateHash + `",` +
		`"checks":[{"id":"build","kind":"command"},{"id":"scn/a","kind":"scenario","source":{"contract":"Orders"}}]}`
	run := func(t *testing.T, branchExists bool, agentRan, candidate string) (remote, work, log, tmp string, err error) {
		t.Helper()
		remote, work = bareWithBranch(t, "main")
		if branchExists {
			commitOn(t, remote, "activity/C-orders", "main", "earlier.txt")
		}
		tmp = t.TempDir()
		if err := os.WriteFile(filepath.Join(tmp, "spec.json"), []byte(spec), 0o644); err != nil {
			t.Fatal(err)
		}
		bin := filepath.Join(tmp, "aiarch-state-mcp")
		// The fake recorder holds the results to the spec (as the real one does) and
		// appends its argv to the state document, so the commit shows what it recorded.
		writeExecutable(t, bin, `[ "$1" = record-check-run ] || exit 2
results=""; prev=""
for a in "$@"; do [ "${prev}" = --results ] && results="${a}"; prev="${a}"; done
jq -e 'length == 2 and all(.[]; .status == "fail")' "${results}" > /dev/null || { echo "bad results"; cat "${results}"; exit 1; }
cp "${results}" "$RUNNER_TEMP/recorded.json"
echo "$*" >> .aiarch/state/project.json
`)
		env := map[string]string{
			"MCP_BIN": bin, "RUNNER_TEMP": tmp, "GITHUB_RUN_ID": "7", "GITHUB_RUN_ATTEMPT": "1",
			"AIARCH_ACTIVITY_ID": "C-orders", "AIARCH_REVISION": "C-orders:integration:1", "AIARCH_SPEC_HASH": gateHash,
		}
		for k, v := range red.Env {
			switch {
			case strings.Contains(v, "outputs.agent_ran"):
				env[k] = agentRan
			case strings.Contains(v, "outputs.candidate_sha"):
				env[k] = candidate
			case strings.Contains(v, "steps.spec.outputs.at"):
				env[k] = git(t, work, "rev-parse", "HEAD")
			case strings.Contains(v, "steps.spec.outputs.kind"):
				env[k] = "dispatch"
			case strings.Contains(v, "steps.statemcp.outputs.bin"):
				env[k] = bin
			case strings.Contains(v, "steps.seal.outputs.sha256"):
				env[k] = fileSHA256(t, bin)
			}
		}
		log, err = runStepScript(t, red.Run, work, env)
		return remote, work, log, tmp, err
	}
	for label, c := range map[string]struct {
		branch              bool
		agentRan, candidate string
	}{
		"agent never ran, no branch":   {false, "false", ""},
		"agent ran, nothing pushed":    {false, "true", ""},
		"agent never ran, branch kept": {true, "", ""},
	} {
		t.Run(label, func(t *testing.T) {
			t.Parallel()
			remote, work, log, tmp, err := run(t, c.branch, c.agentRan, c.candidate)
			if err == nil {
				t.Fatalf("the step must fail the job:\n%s", log)
			}
			if !strings.Contains(log, "::error::") || !strings.Contains(log, "agent-produced-nothing") {
				t.Errorf("the failure must name the cause agent-produced-nothing:\n%s", log)
			}
			recorded, rerr := os.ReadFile(filepath.Join(tmp, "recorded.json"))
			if rerr != nil {
				t.Fatalf("record-check-run never ran:\n%s", log)
			}
			if !strings.Contains(string(recorded), `"checkId": "scn/a"`) && !strings.Contains(string(recorded), `"checkId":"scn/a"`) {
				t.Errorf("every spec check needs a result:\n%s", recorded)
			}
			// APP CONTRACT: every result's outputRef is exactly the cause marker, and the
			// marker file's first line names the cause. The app reads this from results.json
			// to tell "the agent produced nothing" from a red gate.
			var results []map[string]any
			if err := json.Unmarshal(recorded, &results); err != nil || len(results) != 2 {
				t.Fatalf("results.json = %s (%v)", recorded, err)
			}
			for _, r := range results {
				if r["outputRef"] != "check-results/agent-produced-nothing.log" || r["status"] != "fail" {
					t.Errorf("result %v: want status fail and outputRef check-results/agent-produced-nothing.log", r)
				}
			}
			if marker, merr := os.ReadFile(filepath.Join(work, "check-results", "agent-produced-nothing.log")); merr != nil ||
				!strings.HasPrefix(string(marker), "cause: agent-produced-nothing\n") {
				t.Errorf("the marker file must start with `cause: agent-produced-nothing`: %q (%v)", marker, merr)
			}
			subjects := git(t, remote, "log", "--format=%s", "activity/C-orders")
			if !strings.HasPrefix(subjects, "checks: record run gh-7-1\n") {
				t.Errorf("the red run must be recorded on the activity branch; log:\n%s", subjects)
			}
			if c.branch && !strings.Contains(subjects, "earlier.txt") {
				t.Errorf("the record must land on the existing branch tip; log:\n%s", subjects)
			}
			state := git(t, remote, "show", "activity/C-orders:.aiarch/state/project.json")
			for _, want := range []string{"--run-id gh-7-1", "--artifact check-results-C-orders-7-1", "--revision C-orders:integration:1"} {
				if !strings.Contains(state, want) {
					t.Errorf("record-check-run was not called with %q:\n%s", want, state)
				}
			}
		})
	}
}
