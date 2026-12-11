package methodassets

// workflow_gates_test.go runs the task-spec steps of both seated workflows under
// bash, the way the runner does, against a fake aiarch-state-mcp and real git
// repositories: the spec step refuses a drifted hash and any model or tool list
// that is not a plain value, the checks step fails clearly when the agent never
// pushed, and the record step survives a branch that moved under it.

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// gateWorkflows are the two workflows that run the task spec, with the branch
// each one publishes to and the env that names it.
func gateWorkflows(t *testing.T) map[string]struct {
	steps  []workflowStep
	branch string
	env    map[string]string
} {
	t.Helper()
	return map[string]struct {
		steps  []workflowStep
		branch string
		env    map[string]string
	}{
		"construct": {parseSteps(t, renderedConstructWorkflow(t)), "activity/C-orders", map[string]string{}},
		"design":    {parseSteps(t, renderedDesignWorkflow(t)), "aiarch-design/shop/0", map[string]string{"TARGET_BRANCH": "aiarch-design/shop/0"}},
	}
}

func writeExecutable(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/bash\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func readOutputs(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		return map[string]string{}
	}
	out := map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			out[k] = v
		}
	}
	return out
}

const gateHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestTaskSpecStep_RefusesDriftAndUnplainValues(t *testing.T) {
	requireJQ(t)
	for name, wf := range gateWorkflows(t) {
		spec := stepNamed(t, wf.steps, "Resolve the task spec")
		run := func(t *testing.T, specJSON, printedHash, task string) (map[string]string, string, error) {
			t.Helper()
			_, work := bareWithBranch(t, "main")
			tmp := t.TempDir()
			outs, out, err := runSpecStep(t, spec, work, tmp, specJSON, printedHash, task)
			assertNothingExecuted(t, work, tmp)
			return outs, out, err
		}
		t.Run(name+"/plain spec passes", func(t *testing.T) {
			t.Parallel()
			outs, log, err := run(t, `{"identity":{"kind":"dispatch"},"model":{"id":"opus"},"tools":{"builtin":["Bash","Read","Skill"]}}`, gateHash, "integration")
			if err != nil {
				t.Fatalf("a matching, plain spec was refused: %v\n%s", err, log)
			}
			if outs["model"] != "opus" || outs["builtin"] != "Bash,Read,Skill" {
				t.Errorf("outputs = %v", outs)
			}
			if !fullSHA.MatchString(outs["main_sha"]) {
				t.Errorf("the spec step must pin origin's main as a full SHA before the agent: %v", outs)
			}
			if name == "construct" && outs["base"] != outs["main_sha"] {
				t.Errorf("with no activity branch the base is the checked-out main, as a full SHA: %v", outs)
			}
			if name == "construct" && (outs["integration"] != "true" || outs["base"] == "") {
				t.Errorf("the construct spec step must output the base and the integration flag: %v", outs)
			}
		})
		if name == "construct" {
			// A job task (the acceptance milestone's run) has no agent: its spec carries no model
			// and no tool list, and the step emits kind=job instead of refusing for their absence.
			t.Run(name+"/job spec passes with no model", func(t *testing.T) {
				t.Parallel()
				outs, log, err := run(t, `{"identity":{"kind":"job"},"checks":[]}`, gateHash, "integration")
				if err != nil {
					t.Fatalf("a job spec has no model or tool list and must pass: %v\n%s", err, log)
				}
				if outs["kind"] != "job" || outs["model"] != "" || outs["builtin"] != "" || outs["integration"] != "true" {
					t.Errorf("outputs = %v", outs)
				}
			})
			t.Run(name+"/unknown kind refused", func(t *testing.T) {
				t.Parallel()
				if _, _, err := run(t, `{"identity":{"kind":"evil\n--x"},"model":{"id":"opus"},"tools":{"builtin":[]}}`, gateHash, "integration"); err == nil {
					t.Error("a task kind that is not dispatch, review or job must be refused")
				}
			})
		}
		t.Run(name+"/empty allowlist passes", func(t *testing.T) {
			t.Parallel()
			outs, log, err := run(t, `{"identity":{"kind":"dispatch"},"model":{"id":"sonnet"},"tools":{"builtin":[]}}`, gateHash, "construction")
			if err != nil {
				t.Fatalf("an empty built-in allowlist means none and must pass: %v\n%s", err, log)
			}
			if b, ok := outs["builtin"]; !ok || b != "" {
				t.Errorf("builtin output = %q (present %v), want empty", b, ok)
			}
			if name == "construct" && outs["integration"] != "false" {
				t.Errorf("a non-integration task must not seed scenario tests: %v", outs)
			}
		})
		for label, c := range map[string]struct{ spec, hash string }{
			"drifted hash":         {`{"identity":{"kind":"dispatch"},"model":{"id":"opus"},"tools":{"builtin":["Read"]}}`, strings.Repeat("f", 64)},
			"missing model":        {`{"tools":{"builtin":["Read"]}}`, gateHash},
			"json null model":      {`{"identity":{"kind":"dispatch"},"model":{"id":null},"tools":{"builtin":["Read"]}}`, gateHash},
			"literal null model":   {`{"identity":{"kind":"dispatch"},"model":{"id":"null"},"tools":{"builtin":["Read"]}}`, gateHash},
			"newline model":        {`{"identity":{"kind":"dispatch"},"model":{"id":"opus\n--evil"},"tools":{"builtin":["Read"]}}`, gateHash},
			"spaced model":         {`{"identity":{"kind":"dispatch"},"model":{"id":"opus --x"},"tools":{"builtin":["Read"]}}`, gateHash},
			"missing builtin":      {`{"identity":{"kind":"dispatch"},"model":{"id":"opus"},"tools":{}}`, gateHash},
			"newline builtin":      {`{"identity":{"kind":"dispatch"},"model":{"id":"opus"},"tools":{"builtin":["Read\nx=1"]}}`, gateHash},
			"quoted builtin":       {`{"identity":{"kind":"dispatch"},"model":{"id":"opus"},"tools":{"builtin":["Read' --x '"]}}`, gateHash},
			"literal null tools":   {`{"identity":{"kind":"dispatch"},"model":{"id":"opus"},"tools":{"builtin":["null"]}}`, gateHash},
			"substitution builtin": {`{"identity":{"kind":"dispatch"},"model":{"id":"opus"},"tools":{"builtin":["$(touch PWNED)"]}}`, gateHash},
		} {
			t.Run(name+"/"+label, func(t *testing.T) {
				t.Parallel()
				outs, log, err := run(t, c.spec, c.hash, "integration")
				if err == nil {
					t.Fatalf("the spec step accepted a %s:\n%s", label, log)
				}
				if _, ok := outs["model"]; ok {
					t.Errorf("a refused spec must write no model output: %v", outs)
				}
			})
		}
	}
}

var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// fakeStateMCP is a stand-in aiarch-state-mcp. task-spec writes $SPEC_FIXTURE
// and prints $PRINTED_HASH. edit-scope holds the caller to the CLI's contract
// (full SHAs for --base, --head and --main; exactly one of --main and --no-main;
// anything else exits 2, as the real binary does), proves merge-base(main, head)
// resolves in this repository, and records its argv in $RUNNER_TEMP/edit-scope.args.
const fakeStateMCP = `sha() { [[ "$1" =~ ^[0-9a-f]{40}$ ]]; }
cmd="$1"; shift
case "${cmd}" in
task-spec)
  while [ $# -gt 0 ]; do [ "$1" = --out ] && out="$2"; shift; done
  cp "$SPEC_FIXTURE" "$out"
  printf '%s\n' "$PRINTED_HASH"
  ;;
edit-scope)
  printf '%s\n' "$*" > "$RUNNER_TEMP/edit-scope.args"
  base="" head="" main="" nomain=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --spec) shift ;;
      --base) base="$2"; shift ;;
      --head) head="$2"; shift ;;
      --main) main="$2"; shift ;;
      --no-main) nomain=1 ;;
      *) echo "edit-scope: unknown argument $1"; exit 2 ;;
    esac
    shift
  done
  sha "${base}" || { echo "edit-scope: --base ${base} is not a commit SHA"; exit 2; }
  sha "${head}" || { echo "edit-scope: --head ${head} is not a commit SHA"; exit 2; }
  git cat-file -e "${base}^{commit}" || { echo "edit-scope: no base commit"; exit 2; }
  if [ -n "${main}" ]; then
    [ "${nomain}" = 0 ] || { echo "edit-scope: --main and --no-main"; exit 2; }
    sha "${main}" || { echo "edit-scope: --main ${main} is not a commit SHA"; exit 2; }
    git merge-base "${main}" "${head}" > "$RUNNER_TEMP/merge-base" || { echo "edit-scope: merge-base(main, head) does not resolve"; exit 2; }
  elif [ "${nomain}" = 0 ]; then
    echo "edit-scope: one of --main and --no-main is required"; exit 2
  fi
  ;;
esac
`

// runSpecStep runs the "Resolve the task spec" step in work, with the fake
// binary serving specJSON and printing printedHash.
func runSpecStep(t *testing.T, spec workflowStep, work, tmp, specJSON, printedHash, task string) (map[string]string, string, error) {
	t.Helper()
	fixture := filepath.Join(tmp, "fixture.json")
	if err := os.WriteFile(fixture, []byte(specJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(tmp, "aiarch-state-mcp")
	writeExecutable(t, bin, fakeStateMCP)
	outFile := filepath.Join(tmp, "output")
	env := map[string]string{
		"MCP_BIN": bin, "RUNNER_TEMP": tmp, "GITHUB_OUTPUT": outFile, "SPEC_FIXTURE": fixture,
		"PRINTED_HASH": printedHash, "AIARCH_ACTIVITY_ID": "C-orders", "AIARCH_TASK_ID": task,
		"AIARCH_SPEC_HASH": gateHash,
	}
	out, err := runStepScript(t, spec.run, work, env)
	return readOutputs(t, outFile), out, err
}

// plainSpec carries the dispatched hash, as task-spec writes it: the gates
// re-check it against AIARCH_SPEC_HASH before they read the spec.
const plainSpec = `{"identity":{"kind":"dispatch"},"model":{"id":"opus"},"tools":{"builtin":["Read"]},"hash":"` + gateHash + `"}`

// writeGateSpec writes the spec.json the gates read into tmp, carrying hash.
func writeGateSpec(t *testing.T, tmp, hash string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(tmp, "spec.json"), []byte(`{"hash":"`+hash+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

// commitOn commits one file on branch in a fresh clone of remote and pushes it.
func commitOn(t *testing.T, remote, branch, from, file string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "c")
	git(t, filepath.Dir(dir), "clone", "-q", remote, dir)
	git(t, dir, "checkout", "-q", "-B", branch, "origin/"+from)
	if err := os.WriteFile(filepath.Join(dir, file), []byte(file+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", file)
	git(t, dir, "push", "-q", "origin", "HEAD:refs/heads/"+branch)
	return git(t, dir, "rev-parse", "HEAD")
}

// TestTaskSpecStep_PinsMainBeforeTheAgent: the spec step writes origin's main
// as a full SHA (and the construct base as a full SHA), deepening a shallow
// checkout so the gate's merge-base resolves; it writes main_sha empty when
// origin has no main, and fails when origin cannot be read at all.
func TestTaskSpecStep_PinsMainBeforeTheAgent(t *testing.T) {
	requireJQ(t)
	for name, wf := range gateWorkflows(t) {
		spec := stepNamed(t, wf.steps, "Resolve the task spec")
		t.Run(name+"/no main on origin", func(t *testing.T) {
			t.Parallel()
			_, work := bareWithBranch(t, "trunk")
			outs, log, err := runSpecStep(t, spec, work, t.TempDir(), plainSpec, gateHash, "construction")
			if err != nil {
				t.Fatalf("a repo without main must still resolve the spec: %v\n%s", err, log)
			}
			if m, ok := outs["main_sha"]; !ok || m != "" {
				t.Errorf("main_sha = %q (present %v), want present and empty", m, ok)
			}
			if name == "construct" && outs["base"] != git(t, work, "rev-parse", "HEAD") {
				t.Errorf("base = %q, want the checked-out HEAD as a full SHA", outs["base"])
			}
		})
		t.Run(name+"/unreadable origin", func(t *testing.T) {
			t.Parallel()
			_, work := bareWithBranch(t, "main")
			git(t, work, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
			outs, log, err := runSpecStep(t, spec, work, t.TempDir(), plainSpec, gateHash, "construction")
			if err == nil {
				t.Fatalf("an unreadable origin must fail the step, not read as 'no main':\n%s", log)
			}
			if _, ok := outs["main_sha"]; ok {
				t.Errorf("a failed read must write no main_sha: %v", outs)
			}
		})
		t.Run(name+"/shallow checkout is deepened", func(t *testing.T) {
			t.Parallel()
			remote, _ := bareWithBranch(t, "main")
			commitOn(t, remote, "main", "main", "m2.txt")
			work := filepath.Join(t.TempDir(), "work")
			git(t, filepath.Dir(work), "clone", "-q", "--depth", "1", "file://"+remote, work)
			outs, log, err := runSpecStep(t, spec, work, t.TempDir(), plainSpec, gateHash, "construction")
			if err != nil {
				t.Fatalf("spec step on a shallow checkout: %v\n%s", err, log)
			}
			if got := git(t, work, "rev-parse", "--is-shallow-repository"); got != "false" {
				t.Errorf("the spec step must leave full history behind it (is-shallow = %s)", got)
			}
			if want := git(t, remote, "rev-parse", "main"); outs["main_sha"] != want {
				t.Errorf("main_sha = %q, want origin's main %s", outs["main_sha"], want)
			}
		})
	}
}

// TestEditScopeGate_PassesShasAndMain runs the spec step and then the gate on a
// shallow checkout, with the agent's commit pushed in between and main advanced
// past the branch point: the gate passes --base, --head and --main as full SHAs
// and merge-base(main, head) resolves. With no main on origin it passes --no-main.
func TestEditScopeGate_PassesShasAndMain(t *testing.T) {
	requireJQ(t)
	for name, wf := range gateWorkflows(t) {
		spec := stepNamed(t, wf.steps, "Resolve the task spec")
		gate := stepNamed(t, wf.steps, "Gate the edit scope")
		// The construct gate job judges the verified candidate (AIARCH_CANDIDATE, which its
		// own checkout fetched); the design gate fetches the branch itself.
		gateEnv := func(tmp, base, mainSHA, head string) map[string]string {
			e := map[string]string{
				"MCP_BIN": filepath.Join(tmp, "aiarch-state-mcp"), "RUNNER_TEMP": tmp, "AIARCH_ACTIVITY_ID": "C-orders",
				"AIARCH_BASE": base, "AIARCH_MAIN_SHA": mainSHA, "AIARCH_SPEC_HASH": gateHash,
			}
			if name == "construct" {
				e["AIARCH_CANDIDATE"] = head
			}
			for k, v := range wf.env {
				e[k] = v
			}
			return e
		}
		t.Run(name+"/main", func(t *testing.T) {
			t.Parallel()
			remote, _ := bareWithBranch(t, "main")
			forked := commitOn(t, remote, wf.branch, "main", "branch1.txt")
			mainTip := commitOn(t, remote, "main", "main", "m2.txt")
			work := filepath.Join(t.TempDir(), "work")
			git(t, filepath.Dir(work), "clone", "-q", "--depth", "1", "file://"+remote, work)
			tmp := t.TempDir()
			outs, log, err := runSpecStep(t, spec, work, tmp, plainSpec, gateHash, "construction")
			if err != nil {
				t.Fatalf("spec step: %v\n%s", err, log)
			}
			if outs["main_sha"] != mainTip {
				t.Fatalf("main_sha = %q, want %s", outs["main_sha"], mainTip)
			}
			base := outs["base"]
			if name == "construct" && base != forked {
				t.Errorf("construct base = %q, want the activity branch tip %s", base, forked)
			}
			if name == "design" {
				base = git(t, work, "rev-parse", "HEAD")
			}
			head := commitOn(t, remote, wf.branch, wf.branch, "agent.txt") // the agent publishes
			if name == "construct" {
				git(t, work, "fetch", "-q", "origin", wf.branch) // the gate job's checkout of the candidate
			}
			if log, err := runStepScript(t, gate.run, work, gateEnv(tmp, base, outs["main_sha"], head)); err != nil {
				t.Fatalf("the gate broke the edit-scope contract: %v\n%s", err, log)
			}
			args, _ := os.ReadFile(filepath.Join(tmp, "edit-scope.args"))
			for _, want := range []string{"--base " + base, "--head " + head, "--main " + mainTip} {
				if !strings.Contains(string(args), want) {
					t.Errorf("edit-scope argv lacks %q: %s", want, args)
				}
			}
			if strings.Contains(string(args), "--no-main") {
				t.Errorf("with a main the gate must not pass --no-main: %s", args)
			}
			if mb, _ := os.ReadFile(filepath.Join(tmp, "merge-base")); strings.TrimSpace(string(mb)) == "" {
				t.Error("merge-base(main, head) did not resolve in the gate's checkout")
			}
		})
		t.Run(name+"/no main", func(t *testing.T) {
			t.Parallel()
			remote, work := bareWithBranch(t, "trunk")
			base := git(t, work, "rev-parse", "HEAD")
			head := commitOn(t, remote, wf.branch, "trunk", "agent.txt")
			if name == "construct" {
				git(t, work, "fetch", "-q", "origin", wf.branch)
			}
			tmp := t.TempDir()
			writeExecutable(t, filepath.Join(tmp, "aiarch-state-mcp"), fakeStateMCP)
			writeGateSpec(t, tmp, gateHash)
			if log, err := runStepScript(t, gate.run, work, gateEnv(tmp, base, "", head)); err != nil {
				t.Fatalf("the gate broke the edit-scope contract without a main: %v\n%s", err, log)
			}
			args, _ := os.ReadFile(filepath.Join(tmp, "edit-scope.args"))
			if !strings.Contains(string(args), "--no-main") || strings.Contains(string(args), "--main ") {
				t.Errorf("with no main the gate must pass --no-main and no --main: %s", args)
			}
		})
	}
}

// bareWithBranch makes a bare remote holding branch with one state commit, and a
// working clone of it on that branch.
func bareWithBranch(t *testing.T, branch string) (remote, work string) {
	t.Helper()
	root := t.TempDir()
	remote, seed, work := filepath.Join(root, "remote.git"), filepath.Join(root, "seed"), filepath.Join(root, "work")
	git(t, root, "init", "-q", "--bare", remote)
	git(t, root, "clone", "-q", remote, seed)
	if err := os.MkdirAll(filepath.Join(seed, ".aiarch", "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed, ".aiarch", "state", "project.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, seed, "add", ".")
	git(t, seed, "commit", "-q", "-m", "seed")
	git(t, seed, "push", "-q", "origin", "HEAD:refs/heads/"+branch)
	git(t, root, "clone", "-q", "--branch", branch, remote, work)
	return remote, work
}

// TestChecksStep_FailsClearlyWhenTheAgentNeverPushed: the design workflow's checks step
// fails clearly on a branch nobody pushed. The construct workflow's gate job never reaches
// its checks without a verified candidate; it records that case red instead
// (TestConstructGateRecordsRedWhenAgentProducedNothing, TestGateVerifyCandidate_*).
func TestChecksStep_FailsClearlyWhenTheAgentNeverPushed(t *testing.T) {
	for name, wf := range gateWorkflows(t) {
		if name == "construct" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			checks := stepNamed(t, wf.steps, "Run the checks")
			_, work := bareWithBranch(t, "main-only")
			tmp := t.TempDir()
			bin := filepath.Join(tmp, "aiarch-state-mcp")
			writeExecutable(t, bin, "touch \"$RUNNER_TEMP/RAN\"\n")
			outFile := filepath.Join(tmp, "output")
			env := map[string]string{"MCP_BIN": bin, "RUNNER_TEMP": tmp, "GITHUB_OUTPUT": outFile, "AIARCH_ACTIVITY_ID": "C-orders"}
			for k, v := range wf.env {
				env[k] = v
			}
			log, err := runStepScript(t, checks.run, work, env)
			if err == nil {
				t.Fatalf("the checks step passed on a branch nobody pushed:\n%s", log)
			}
			if outs := readOutputs(t, outFile); outs["rc"] != "1" {
				t.Errorf("rc = %q, want 1 (the fail-on-red step reads it)", outs["rc"])
			}
			if !strings.Contains(log, "::error::"+wf.branch+" was never pushed") {
				t.Errorf("the failure must say the branch was never pushed:\n%s", log)
			}
			if _, err := os.Stat(filepath.Join(tmp, "RAN")); err == nil {
				t.Error("no check may run on a branch nobody pushed")
			}
		})
	}
}

func TestRecordStep_RetriesOnceOnAMovedBranch(t *testing.T) {
	for name, wf := range gateWorkflows(t) {
		record := stepNamed(t, wf.steps, "Record the check run")
		env := func(tmp, bin string) map[string]string {
			e := map[string]string{
				"MCP_BIN": bin, "RUNNER_TEMP": tmp, "GITHUB_RUN_ID": "7", "GITHUB_RUN_ATTEMPT": "2",
				"AIARCH_ACTIVITY_ID": "C-orders", "AIARCH_REVISION": "C-orders:integration:1",
				"AIARCH_SPEC_HASH": gateHash,
				// The construct gate records only with the binary it sealed before candidate code ran.
				"AIARCH_MCP_SHA256": fileSHA256(t, bin),
			}
			for k, v := range wf.env {
				e[k] = v
			}
			return e
		}
		t.Run(name+"/moved branch", func(t *testing.T) {
			remote, work := bareWithBranch(t, wf.branch)
			// Another writer advances the branch after this job checked it out.
			other := filepath.Join(t.TempDir(), "other")
			git(t, filepath.Dir(other), "clone", "-q", "--branch", wf.branch, remote, other)
			if err := os.WriteFile(filepath.Join(other, "elsewhere.txt"), []byte("x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			git(t, other, "add", ".")
			git(t, other, "commit", "-q", "-m", "moved")
			git(t, other, "push", "-q", "origin", "HEAD:"+wf.branch)

			tmp := t.TempDir()
			writeGateSpec(t, tmp, gateHash)
			bin := filepath.Join(tmp, "aiarch-state-mcp")
			writeExecutable(t, bin, "echo \"$*\" >> .aiarch/state/project.json\n")
			log, err := runStepScript(t, record.run, work, env(tmp, bin))
			if err != nil {
				t.Fatalf("the record step did not survive a moved branch: %v\n%s", err, log)
			}
			if !strings.Contains(log, "::warning::the record push was rejected") {
				t.Errorf("the retry must be announced:\n%s", log)
			}
			subjects := git(t, remote, "log", "--format=%s", wf.branch)
			if !strings.HasPrefix(subjects, "checks: record run gh-7-2\nmoved\n") {
				t.Errorf("the record must land once, on the moved tip; branch log:\n%s", subjects)
			}
			state := git(t, remote, "show", wf.branch+":.aiarch/state/project.json")
			for _, want := range []string{"--run-id gh-7-2", "--artifact check-results-C-orders-7-2", "--revision C-orders:integration:1"} {
				if !strings.Contains(state, want) {
					t.Errorf("record-check-run was not called with %q:\n%s", want, state)
				}
			}
		})
		t.Run(name+"/nothing to record", func(t *testing.T) {
			remote, work := bareWithBranch(t, wf.branch)
			tmp := t.TempDir()
			writeGateSpec(t, tmp, gateHash)
			bin := filepath.Join(tmp, "aiarch-state-mcp")
			writeExecutable(t, bin, "exit 0\n")
			before := git(t, remote, "rev-parse", wf.branch)
			if log, err := runStepScript(t, record.run, work, env(tmp, bin)); err != nil {
				t.Fatalf("an unchanged state must not fail the record (no empty commit): %v\n%s", err, log)
			}
			if after := git(t, remote, "rev-parse", wf.branch); after != before {
				t.Errorf("an unchanged state must push no commit: %s -> %s", before, after)
			}
		})
	}
}

// TestExcludeStep_IgnoresCheckOutputIdempotently (ruling R28): before the agent,
// both workflows add /test-results/ and /check-results/ to .git/info/exclude,
// each exactly once however often the step runs, without disturbing what the
// file already held (even with no trailing newline).
func TestExcludeStep_IgnoresCheckOutputIdempotently(t *testing.T) {
	for name, wf := range gateWorkflows(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			step := stepNamed(t, wf.steps, "Keep check output out of commits")
			work := t.TempDir()
			git(t, work, "init", "-q")
			exclude := filepath.Join(work, ".git", "info", "exclude")
			if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(exclude, []byte("# existing\n/keep-me"), 0o644); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if log, err := runStepScript(t, step.run, work, map[string]string{}); err != nil {
					t.Fatalf("exclude step: %v\n%s", err, log)
				}
			}
			raw, _ := os.ReadFile(exclude)
			want := "# existing\n/keep-me\n/test-results/\n/check-results/\n"
			if name == "construct" {
				// Only construction runs the scenario host, whose database lands at the module root.
				want += ".temporal/\n"
			}
			if string(raw) != want {
				t.Errorf("exclude = %q, want %q", raw, want)
			}
			for _, p := range []string{"test-results/c/results.json", "check-results/results.json"} {
				full := filepath.Join(work, p)
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte("{}"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			git(t, work, "add", "-A")
			if staged := git(t, work, "diff", "--cached", "--name-only"); staged != "" {
				t.Errorf("git add -A staged check output: %s", staged)
			}
		})
	}
}

// TestGates_RefuseASpecThatIsNotTheDispatchedOne (ruling R57 M1): every gate that
// reads spec.json first holds its hash to the dispatched AIARCH_SPEC_HASH, so a
// spec rewritten after the spec step (the binary refuses one whose content does
// not hash to its own field) or a missing one fails the gate before it runs.
func TestGates_RefuseASpecThatIsNotTheDispatchedOne(t *testing.T) {
	requireJQ(t)
	for name, wf := range gateWorkflows(t) {
		for _, step := range []string{"Gate the edit scope", "Run the checks", "Record the check run"} {
			for label, hash := range map[string]string{"rewritten": strings.Repeat("e", 64), "missing": ""} {
				t.Run(name+"/"+step+"/"+label, func(t *testing.T) {
					t.Parallel()
					s := stepNamed(t, wf.steps, step)
					remote, work := bareWithBranch(t, "main")
					commitOn(t, remote, wf.branch, "main", "agent.txt") // the agent published
					tmp := t.TempDir()
					if hash != "" {
						writeGateSpec(t, tmp, hash)
					}
					bin := filepath.Join(tmp, "aiarch-state-mcp")
					writeExecutable(t, bin, "touch \"$RUNNER_TEMP/RAN\"\n")
					env := map[string]string{
						"MCP_BIN": bin, "RUNNER_TEMP": tmp, "GITHUB_OUTPUT": filepath.Join(tmp, "output"),
						"AIARCH_ACTIVITY_ID": "C-orders", "AIARCH_SPEC_HASH": gateHash,
						"AIARCH_BASE": git(t, work, "rev-parse", "HEAD"), "AIARCH_MAIN_SHA": "",
						"GITHUB_RUN_ID": "7", "GITHUB_RUN_ATTEMPT": "1",
					}
					for k, v := range wf.env {
						env[k] = v
					}
					log, err := runStepScript(t, s.run, work, env)
					if err == nil {
						t.Fatalf("the gate ran on a %s spec:\n%s", label, log)
					}
					if !strings.Contains(log, "no longer carries the dispatched spec hash") {
						t.Errorf("the refusal must name the spec hash:\n%s", log)
					}
					if _, err := os.Stat(filepath.Join(tmp, "RAN")); err == nil {
						t.Error("the gate's binary ran on a spec that is not the dispatched one")
					}
				})
			}
		}
	}
}

// TestGeneratorsStep_RunsWhatTheSpecNames: the job runs the task's generators in the module dir,
// in order, and refuses anything that is not a go tool run.
func TestGeneratorsStep_RunsWhatTheSpecNames(t *testing.T) {
	wf := gateWorkflows(t)["construct"]
	step := stepNamed(t, wf.steps, "Run the task's generators")
	run := func(t *testing.T, spec string) (string, string, error) {
		t.Helper()
		work, tmp, bin := t.TempDir(), t.TempDir(), t.TempDir()
		for rel, body := range map[string]string{".aiarch/state/project.json": `{"moduleDir":"mod"}`, "mod/keep": ""} {
			full := filepath.Join(work, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(tmp, "spec.json"), []byte(spec), 0o644); err != nil {
			t.Fatal(err)
		}
		calls := filepath.Join(tmp, "calls")
		fake := "#!/bin/sh\necho \"$(basename \"$PWD\") go $*\" >> " + calls + "\n"
		if err := os.WriteFile(filepath.Join(bin, "go"), []byte(fake), 0o755); err != nil {
			t.Fatal(err)
		}
		log, err := runStepScript(t, step.run, work, map[string]string{"RUNNER_TEMP": tmp, "PATH": bin + ":" + os.Getenv("PATH")})
		got, _ := os.ReadFile(calls)
		return string(got), log, err
	}
	got, log, err := run(t, `{"generate":[{"title":"a","argv":["go","tool","appgen","temporal","-root","."]},{"title":"b","argv":["go","tool","webgen","generate","-C","../my web"]}]}`)
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
	if want := "mod go tool appgen temporal -root .\nmod go tool webgen generate -C ../my web\n"; got != want {
		t.Errorf("calls = %q, want %q", got, want)
	}
	if got, log, err := run(t, `{}`); err != nil || got != "" {
		t.Errorf("a task with no generators must run nothing: %v %q\n%s", err, got, log)
	}
	if got, _, err := run(t, `{"generate":[{"title":"x","argv":["sh","-c","true"]}]}`); err == nil || got != "" {
		t.Errorf("a non go-tool generator must be refused: %v %q", err, got)
	}
}

// jobStep is the step of job (YAML-decoded from the rendered construct workflow) with name.
func jobStep(t *testing.T, job, name string) ghStep {
	t.Helper()
	j, ok := parsedConstructWorkflow(t).Jobs[job]
	if !ok {
		t.Fatalf("the construct workflow has no %q job", job)
	}
	for _, s := range j.Steps {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("the %s job has no step %q", job, name)
	return ghStep{}
}

// TestConstructPublishesTheCandidate: after the agent, the construct job pins the published
// activity-branch tip under refs/aiarch/candidate/<activity>/<run_id> and hands its SHA and
// whether the agent ran to the gate job; a branch nobody pushed hands over no candidate.
func TestConstructPublishesTheCandidate(t *testing.T) {
	step := jobStep(t, "construct", "Publish the candidate for the gate job")
	if step.Env["AGENT_OUTCOME"] != "${{ steps.agent.outcome }}" {
		t.Errorf("agent_ran must come from the agent step's outcome: env = %v", step.Env)
	}
	run := func(t *testing.T, pushed bool, outcome string) (remote string, outs map[string]string, log string, err error) {
		t.Helper()
		remote, work := bareWithBranch(t, "main")
		if pushed {
			commitOn(t, remote, "activity/C-orders", "main", "agent.txt")
		}
		tmp := t.TempDir()
		outFile := filepath.Join(tmp, "output")
		log, err = runStepScript(t, step.Run, work, map[string]string{
			"AGENT_OUTCOME": outcome, "AIARCH_ACTIVITY_ID": "C-orders", "GITHUB_RUN_ID": "7", "GITHUB_OUTPUT": outFile,
		})
		return remote, readOutputs(t, outFile), log, err
	}
	t.Run("published", func(t *testing.T) {
		t.Parallel()
		remote, outs, log, err := run(t, true, "failure")
		if err != nil {
			t.Fatalf("%v\n%s", err, log)
		}
		tip := git(t, remote, "rev-parse", "activity/C-orders")
		if outs["candidate_sha"] != tip || outs["agent_ran"] != "true" {
			t.Errorf("outputs = %v, want candidate_sha %s and agent_ran true (a failed agent step still ran)", outs, tip)
		}
		if ref := git(t, remote, "rev-parse", "refs/aiarch/candidate/C-orders/7"); ref != tip {
			t.Errorf("refs/aiarch/candidate/C-orders/7 = %s, want %s", ref, tip)
		}
	})
	t.Run("never pushed", func(t *testing.T) {
		t.Parallel()
		_, outs, log, err := run(t, false, "success")
		if err != nil {
			t.Fatalf("%v\n%s", err, log)
		}
		if c, ok := outs["candidate_sha"]; !ok || c != "" {
			t.Errorf("candidate_sha = %q (present %v), want present and empty", c, ok)
		}
	})
	for _, outcome := range []string{"skipped", "cancelled", ""} {
		t.Run("agent "+outcome, func(t *testing.T) {
			t.Parallel()
			_, outs, log, err := run(t, true, outcome)
			if err != nil {
				t.Fatalf("%v\n%s", err, log)
			}
			if outs["agent_ran"] != "false" {
				t.Errorf("agent_ran = %q for outcome %q, want false", outs["agent_ran"], outcome)
			}
		})
	}
}

// TestGateValidatesItsInputs: the gate job holds the dispatch ids and the construct job's
// pre-agent SHAs to their shapes before any use, and hands them on through the job env.
func TestGateValidatesItsInputs(t *testing.T) {
	step := jobStep(t, "gate", "Validate the gate's inputs")
	if first := parsedConstructWorkflow(t).Jobs["gate"].Steps[0].Name; first != step.Name {
		t.Fatalf("the gate job's first step is %q; it must validate its inputs", first)
	}
	sha := strings.Repeat("a", 40)
	good := map[string]string{
		"ACTIVITY_ID": "C-orders", "TASK_ID": "integration", "SPEC_HASH": gateHash,
		"REVISION": "C-orders:integration:1", "BASE": sha, "MAIN_SHA": "",
	}
	run := func(t *testing.T, over map[string]string) (string, string, error) {
		t.Helper()
		ghEnv := filepath.Join(t.TempDir(), "github_env")
		env := map[string]string{"GITHUB_ENV": ghEnv}
		for k, v := range good {
			env[k] = v
		}
		for k, v := range over {
			env[k] = v
		}
		log, err := runStepScript(t, step.Run, t.TempDir(), env)
		written, _ := os.ReadFile(ghEnv)
		return string(written), log, err
	}
	written, log, err := run(t, nil)
	if err != nil {
		t.Fatalf("valid inputs were refused: %v\n%s", err, log)
	}
	for _, want := range []string{"AIARCH_ACTIVITY_ID=C-orders\n", "AIARCH_BASE=" + sha + "\n", "AIARCH_MAIN_SHA=\n", "AIARCH_SPEC_HASH=" + gateHash + "\n"} {
		if !strings.Contains(written, want) {
			t.Errorf("GITHUB_ENV lacks %q:\n%s", want, written)
		}
	}
	if _, log, err := run(t, map[string]string{"BASE": "", "MAIN_SHA": ""}); err != nil {
		t.Errorf("a construct job that stopped before its spec step hands over no SHAs, and that is valid: %v\n%s", err, log)
	}
	for label, over := range map[string]map[string]string{
		"ref name as base":  {"BASE": "main"},
		"newline in base":   {"BASE": sha + "\nAIARCH_SPEC_HASH=x"},
		"short main":        {"MAIN_SHA": "abc123"},
		"hostile activity":  {"ACTIVITY_ID": "C-orders\nAIARCH_BASE=x"},
		"activity with ..":  {"ACTIVITY_ID": "a/../b"},
		"spec hash not hex": {"SPEC_HASH": strings.Repeat("z", 64)},
	} {
		t.Run(label, func(t *testing.T) {
			written, log, err := run(t, over)
			if err == nil {
				t.Fatalf("the gate accepted a %s:\n%s", label, log)
			}
			if written != "" {
				t.Errorf("a refused input must write nothing to the job env:\n%s", written)
			}
		})
	}
}

// TestGateSpecStep_ResolvesThePreAgentState: the gate job resolves the spec with its own
// binary from the state the server hashed (the pre-agent base), never from the candidate
// the agent wrote, and refuses a drifted hash. With no base (the construct job stopped
// before its spec step, so no agent ran) it reads the activity branch, else the dispatch commit.
func TestGateSpecStep_ResolvesThePreAgentState(t *testing.T) {
	requireJQ(t)
	step := jobStep(t, "gate", "Re-resolve the task spec on this runner")
	// The fake task-spec records the state it was handed and writes a spec of kind dispatch.
	fake := `[ "$1" = task-spec ] || exit 2
root="" out=""
while [ $# -gt 0 ]; do case "$1" in --root) root="$2"; shift ;; --out) out="$2"; shift ;; esac; shift; done
cp "${root}/.aiarch/state/project.json" "$RUNNER_TEMP/seen.json"
printf '{"identity":{"kind":"dispatch"},"hash":"%s"}\n' "$PRINTED_HASH" > "${out}"
printf '%s\n' "$PRINTED_HASH"
`
	setState := func(t *testing.T, dir, v string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, ".aiarch", "state", "project.json"), []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
		git(t, dir, "commit", "-q", "-am", "state "+v)
	}
	run := func(t *testing.T, work, base, printed string) (map[string]string, string, string, error) {
		t.Helper()
		tmp := t.TempDir()
		bin := filepath.Join(tmp, "aiarch-state-mcp")
		writeExecutable(t, bin, fake)
		outFile := filepath.Join(tmp, "output")
		log, err := runStepScript(t, step.Run, work, map[string]string{
			"MCP_BIN": bin, "RUNNER_TEMP": tmp, "GITHUB_OUTPUT": outFile, "PRINTED_HASH": printed,
			"AIARCH_ACTIVITY_ID": "C-orders", "AIARCH_TASK_ID": "integration", "AIARCH_SPEC_HASH": gateHash,
			"AIARCH_BASE": base, "AIARCH_MAIN_SHA": "", "GITHUB_SHA": git(t, work, "rev-parse", "HEAD"),
		})
		seen, _ := os.ReadFile(filepath.Join(tmp, "seen.json"))
		return readOutputs(t, outFile), string(seen), log, err
	}
	t.Run("base, not the candidate", func(t *testing.T) {
		t.Parallel()
		_, work := bareWithBranch(t, "main")
		setState(t, work, `"base"`)
		base := git(t, work, "rev-parse", "HEAD")
		setState(t, work, `"agent"`) // the candidate this job checked out
		outs, seen, log, err := run(t, work, base, gateHash)
		if err != nil {
			t.Fatalf("%v\n%s", err, log)
		}
		if seen != `"base"` {
			t.Errorf("task-spec read %q, want the pre-agent base's state", seen)
		}
		if outs["kind"] != "dispatch" || outs["at"] != base {
			t.Errorf("outputs = %v, want kind dispatch at %s", outs, base)
		}
	})
	t.Run("drifted", func(t *testing.T) {
		t.Parallel()
		_, work := bareWithBranch(t, "main")
		outs, _, log, err := run(t, work, git(t, work, "rev-parse", "HEAD"), strings.Repeat("f", 64))
		if err == nil || !strings.Contains(log, "task spec drifted") {
			t.Fatalf("a drifted spec must fail the gate: %v\n%s", err, log)
		}
		if _, ok := outs["kind"]; ok {
			t.Errorf("a drifted spec must write no kind: %v", outs)
		}
	})
	t.Run("no base: the activity branch", func(t *testing.T) {
		t.Parallel()
		remote, work := bareWithBranch(t, "main")
		tip := commitOn(t, remote, "activity/C-orders", "main", "earlier.txt")
		outs, _, log, err := run(t, work, "", gateHash)
		if err != nil {
			t.Fatalf("%v\n%s", err, log)
		}
		if outs["at"] != tip {
			t.Errorf("at = %q, want the activity branch tip %s", outs["at"], tip)
		}
	})
	t.Run("no base, no branch: the dispatch commit", func(t *testing.T) {
		t.Parallel()
		_, work := bareWithBranch(t, "main")
		outs, _, log, err := run(t, work, "", gateHash)
		if err != nil {
			t.Fatalf("%v\n%s", err, log)
		}
		if outs["at"] != git(t, work, "rev-parse", "HEAD") {
			t.Errorf("at = %q, want the dispatch commit", outs["at"])
		}
	})
}

// TestGateVerifyCandidate_HoldsThePointerToOrigin: the candidate SHA the construct job wrote
// after the agent is a pointer, not evidence. The gate judges it only when it is a full SHA,
// the commit the gate checked out, and the tip of origin's activity branch.
func TestGateVerifyCandidate_HoldsThePointerToOrigin(t *testing.T) {
	step := jobStep(t, "gate", "Verify the candidate")
	for _, want := range []string{
		"steps.spec.outcome == 'success'", "needs.construct.outputs.candidate_sha != ''",
		"needs.construct.outputs.agent_ran == 'true'", "steps.spec.outputs.kind == 'job'",
	} {
		if !strings.Contains(step.If, want) {
			t.Errorf("the verify step's if lacks %q: %s", want, step.If)
		}
	}
	run := func(t *testing.T, candidate func(remote, work, tip string) string) (string, string, error) {
		t.Helper()
		remote, work := bareWithBranch(t, "main")
		tip := commitOn(t, remote, "activity/C-orders", "main", "agent.txt")
		git(t, work, "fetch", "-q", "origin", "activity/C-orders")
		git(t, work, "checkout", "-q", "--detach", tip) // actions/checkout of the candidate
		ghEnv := filepath.Join(t.TempDir(), "github_env")
		log, err := runStepScript(t, step.Run, work, map[string]string{
			"CANDIDATE": candidate(remote, work, tip), "AIARCH_ACTIVITY_ID": "C-orders", "GITHUB_ENV": ghEnv,
		})
		written, _ := os.ReadFile(ghEnv)
		return string(written), log, err
	}
	// The agent's runner named, and the checkout fetched, a commit that is not what origin's
	// branch holds (an older commit of it): only the tip check refuses this one.
	t.Run("checked out, but not the branch tip", func(t *testing.T) {
		t.Parallel()
		remote, work := bareWithBranch(t, "main")
		older := commitOn(t, remote, "activity/C-orders", "main", "agent.txt")
		commitOn(t, remote, "activity/C-orders", "activity/C-orders", "later.txt")
		git(t, work, "fetch", "-q", "origin", "activity/C-orders")
		git(t, work, "checkout", "-q", "--detach", older)
		ghEnv := filepath.Join(t.TempDir(), "github_env")
		log, err := runStepScript(t, step.Run, work, map[string]string{
			"CANDIDATE": older, "AIARCH_ACTIVITY_ID": "C-orders", "GITHUB_ENV": ghEnv,
		})
		if err == nil || !strings.Contains(log, "is not the tip of origin's activity/C-orders") {
			t.Fatalf("the gate accepted a candidate that is not the published tip: %v\n%s", err, log)
		}
		if written, _ := os.ReadFile(ghEnv); len(written) != 0 {
			t.Errorf("a refused candidate must reach no later step: %q", written)
		}
	})
	t.Run("the published tip", func(t *testing.T) {
		t.Parallel()
		var want string
		written, log, err := run(t, func(_, _, tip string) string { want = tip; return tip })
		if err != nil {
			t.Fatalf("%v\n%s", err, log)
		}
		if written != "AIARCH_CANDIDATE="+want+"\n" {
			t.Errorf("GITHUB_ENV = %q", written)
		}
	})
	for label, pick := range map[string]func(remote, work, tip string) string{
		"not the branch tip": func(remote, _, _ string) string { return git(t, remote, "rev-parse", "main") },
		"a ref name":         func(_, _, _ string) string { return "activity/C-orders" },
		"newline injected":   func(_, _, tip string) string { return tip + "\nAIARCH_CANDIDATE=x" },
		"short sha":          func(_, _, tip string) string { return tip[:12] },
	} {
		t.Run(label, func(t *testing.T) {
			t.Parallel()
			written, log, err := run(t, pick)
			if err == nil {
				t.Fatalf("the gate accepted a candidate that is %s:\n%s", label, log)
			}
			if written != "" {
				t.Errorf("a refused candidate must reach no later step: %q", written)
			}
		})
	}
}

// TestGateProvisionsLikeConstruct: the gate job installs the same toolchains, by the same plan,
// as the construct job did before the agent, so the gate's checks find the tools the agent's
// run_checks found. Each install runs only once the candidate is verified.
func TestGateProvisionsLikeConstruct(t *testing.T) {
	for _, name := range []string{
		"Plan the check toolchains", "Set up Node (for the spec's npm checks)", "Install the check dirs' npm dependencies",
		"Install golangci-lint (for the spec's lint check)", "Install the Playwright browser (for the spec's web scenario checks)",
		"Set up Go (for the aiarch-state MCP server)", "Obtain the aiarch-state MCP server",
	} {
		c, g := jobStep(t, "construct", name), jobStep(t, "gate", name)
		if c.Run != g.Run || c.Uses != g.Uses || !reflect.DeepEqual(c.Env, g.Env) {
			t.Errorf("the gate's %q differs from the construct job's", name)
		}
		if strings.HasPrefix(name, "Plan") || strings.HasPrefix(name, "Install") || strings.HasPrefix(name, "Set up Node") {
			if !strings.Contains(g.If, "steps.candidate.outcome == 'success'") {
				t.Errorf("the gate's %q must wait for a verified candidate: if = %q", name, g.If)
			}
		}
	}
}

// fileSHA256 is the hex sha256 of the file at path.
func fileSHA256(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// TestGateRestoresNoCache: nothing any runner produced reaches the gate job through a cache.
// setup-go restores GOMODCACHE/GOCACHE by default, and a cache the construct runner saved after
// the agent had a shell could plant the gate's own verbs (Go does not re-hash an extracted
// module dir). So the gate's setup-go sets cache: false, its setup-node names no cache, and no
// step uses actions/cache or any action outside the few the gate needs.
func TestGateRestoresNoCache(t *testing.T) {
	gate := parsedConstructWorkflow(t).Jobs["gate"]
	allowed := map[string]bool{
		"actions/checkout@v4": true, "actions/setup-go@v5": true, "actions/setup-node@v4": true, "actions/upload-artifact@v4": true,
	}
	sawGo := false
	for _, s := range gate.Steps {
		if s.Uses == "" {
			continue
		}
		if !allowed[s.Uses] {
			t.Errorf("gate step %q uses %q: only checkout, setup-go, setup-node and upload-artifact may run in the gate (no cache restore)", s.Name, s.Uses)
		}
		switch {
		case strings.HasPrefix(s.Uses, "actions/setup-go@"):
			sawGo = true
			// setup-go v5 caches by default: it must be turned off explicitly.
			if c, ok := s.With["cache"]; !ok || (c != false && c != "false") {
				t.Errorf("gate step %q: setup-go must set cache: false (its default restores a cache another runner saved); with = %v", s.Name, s.With)
			}
		case strings.HasPrefix(s.Uses, "actions/setup-node@"):
			// setup-node v4 caches only when `cache` names a package manager.
			for _, key := range []string{"cache", "cache-dependency-path", "package-manager-cache"} {
				if v, ok := s.With[key]; ok && v != false && v != "false" && v != "" {
					t.Errorf("gate step %q: setup-node must restore no cache (%s = %v)", s.Name, key, v)
				}
			}
		}
	}
	if !sawGo {
		t.Error("the gate job has no setup-go step")
	}
}

// gateTokenSteps are the gate steps that talk to origin, and so get this run's token, in env.
var gateTokenSteps = map[string]bool{
	"Re-resolve the task spec on this runner":              true,
	"Verify the candidate":                                 true,
	"Record a red run when there is no candidate to judge": true,
	"Record the check run":                                 true,
}

// TestGateKeepsTheTokenOffDisk: the candidate's code (npm ci, its tests) runs on the gate
// runner, so no write token sits in .git/config while it runs. The checkout persists no
// credential; the steps that must reach origin take the token from env and hand it to git as
// an env-only config entry, never writing it anywhere.
func TestGateKeepsTheTokenOffDisk(t *testing.T) {
	gate := parsedConstructWorkflow(t).Jobs["gate"]
	for _, s := range gate.Steps {
		if strings.HasPrefix(s.Uses, "actions/checkout@") {
			if p, ok := s.With["persist-credentials"]; !ok || (p != false && p != "false") {
				t.Errorf("the gate's checkout must set persist-credentials: false; with = %v", s.With)
			}
		}
		_, hasToken := s.Env["GH_TOKEN"]
		if hasToken != gateTokenSteps[s.Name] {
			t.Errorf("gate step %q: GH_TOKEN in env = %v, want %v", s.Name, hasToken, gateTokenSteps[s.Name])
		}
		if hasToken {
			if s.Env["GH_TOKEN"] != "${{ github.token }}" {
				t.Errorf("gate step %q: GH_TOKEN = %q", s.Name, s.Env["GH_TOKEN"])
			}
			if !s.runs(`GIT_CONFIG_VALUE_0="AUTHORIZATION: basic ${auth}"`) || !s.runs(`echo "::add-mask::${auth}"`) {
				t.Errorf("gate step %q must hand the token to git through env-only config, masked", s.Name)
			}
		}
		for _, bad := range []string{"remote set-url", "git config ", "credential", "persist-credentials"} {
			if s.runs(bad) {
				t.Errorf("gate step %q runs %q: the token must never be written to the clone", s.Name, bad)
			}
		}
	}

	// Behavioural: the record step pushes with a token in env and leaves no trace of it.
	record := jobStep(t, "gate", "Record the check run")
	remote, work := bareWithBranch(t, "activity/C-orders")
	tmp := t.TempDir()
	writeGateSpec(t, tmp, gateHash)
	bin := filepath.Join(tmp, "aiarch-state-mcp")
	writeExecutable(t, bin, "echo \"$*\" >> .aiarch/state/project.json\n")
	const token = "ghs_SECRETtoken123"
	log, err := runStepScript(t, record.Run, work, map[string]string{
		"MCP_BIN": bin, "RUNNER_TEMP": tmp, "GITHUB_RUN_ID": "7", "GITHUB_RUN_ATTEMPT": "1",
		"AIARCH_ACTIVITY_ID": "C-orders", "AIARCH_REVISION": "C-orders:integration:1", "AIARCH_SPEC_HASH": gateHash,
		"AIARCH_MCP_SHA256": fileSHA256(t, bin), "GH_TOKEN": token, "GITHUB_SERVER_URL": "https://github.com",
	})
	if err != nil {
		t.Fatalf("the record step failed with a token in env: %v\n%s", err, log)
	}
	if !strings.HasPrefix(git(t, remote, "log", "--format=%s", "activity/C-orders"), "checks: record run gh-7-1") {
		t.Error("the record did not land")
	}
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	if !strings.Contains(log, "::add-mask::"+encoded) {
		t.Errorf("the encoded token must be masked in the log:\n%s", log)
	}
	cfg, _ := os.ReadFile(filepath.Join(work, ".git", "config"))
	if strings.Contains(string(cfg), token) || strings.Contains(string(cfg), encoded) || strings.Contains(string(cfg), "extraheader") {
		t.Errorf("the token reached .git/config:\n%s", cfg)
	}
}

// TestGateRecordsWithTheSealedBinary: the gate hashes its freshly installed binary into a step
// output (which the runner seals; no later process can rewrite it) BEFORE any candidate code
// runs, and each record step refuses to record with a binary that no longer matches it.
func TestGateRecordsWithTheSealedBinary(t *testing.T) {
	gate := parsedConstructWorkflow(t).Jobs["gate"]
	seal, install, firstCandidate := -1, -1, -1
	for i, s := range gate.Steps {
		switch {
		case s.ID == "seal":
			seal = i
		case s.ID == "statemcp":
			install = i
		case firstCandidate < 0 && (s.ID == "tools" || s.runs("npm ci") || s.runs("run-checks")):
			firstCandidate = i
		}
	}
	if seal < 0 || seal < install || firstCandidate < 0 || seal > firstCandidate {
		t.Fatalf("the seal step must follow the install and precede any candidate code (install %d, seal %d, candidate %d)", install, seal, firstCandidate)
	}
	if !gate.Steps[seal].runs(`echo "sha256=${sum}" >> "$GITHUB_OUTPUT"`) {
		t.Error("the seal step must output the binary's sha256")
	}
	for _, name := range []string{"Record a red run when there is no candidate to judge", "Record the check run"} {
		step := jobStep(t, "gate", name)
		if step.Env["AIARCH_MCP_SHA256"] != "${{ steps.seal.outputs.sha256 }}" {
			t.Errorf("%q must take the sealed hash from the seal step's output: env = %v", name, step.Env)
		}
		for label, tamper := range map[string]bool{"sealed binary": false, "replaced binary": true} {
			t.Run(name+"/"+label, func(t *testing.T) {
				_, work := bareWithBranch(t, "activity/C-orders")
				tmp := t.TempDir()
				if err := os.WriteFile(filepath.Join(tmp, "spec.json"), []byte(`{"hash":"`+gateHash+`","checks":[{"id":"a","kind":"command"}]}`), 0o644); err != nil {
					t.Fatal(err)
				}
				bin := filepath.Join(tmp, "aiarch-state-mcp")
				writeExecutable(t, bin, "touch \"$RUNNER_TEMP/RAN\"\n")
				sealed := fileSHA256(t, bin)
				if tamper {
					writeExecutable(t, bin, "touch \"$RUNNER_TEMP/RAN\"\necho forged\n")
				}
				log, _ := runStepScript(t, step.Run, work, map[string]string{
					"MCP_BIN": bin, "RUNNER_TEMP": tmp, "GITHUB_RUN_ID": "7", "GITHUB_RUN_ATTEMPT": "1",
					"AIARCH_ACTIVITY_ID": "C-orders", "AIARCH_REVISION": "r", "AIARCH_SPEC_HASH": gateHash,
					"AIARCH_MCP_SHA256": sealed, "AGENT_RAN": "false", "CANDIDATE": "", "KIND": "dispatch",
					"SPEC_AT": git(t, work, "rev-parse", "HEAD"),
				})
				_, ran := os.Stat(filepath.Join(tmp, "RAN"))
				if tamper {
					if ran == nil {
						t.Errorf("a replaced binary recorded:\n%s", log)
					}
					if !strings.Contains(log, "is not the binary this job installed") {
						t.Errorf("the refusal must say the binary was replaced:\n%s", log)
					}
				} else if ran != nil {
					t.Errorf("the sealed binary did not record:\n%s", log)
				}
			})
		}
	}
}
