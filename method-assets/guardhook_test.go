package methodassets

// guardhook_test.go pins the seated PreToolUse edit guard (agent-correctness-hardening
// Task 3): the settings file every step seats, the hook command's exit-code behaviour
// against binaries that lack the verb or are absent, and the construct job's wiring of
// AIARCH_SPEC_PATH and the pinned binary onto the agent step.

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type seatedSettings struct {
	Hooks struct {
		PreToolUse []struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"PreToolUse"`
	} `json:"hooks"`
}

// guardHookCommand is the one PreToolUse command the seated settings carries.
func guardHookCommand(t *testing.T, body []byte) string {
	t.Helper()
	var s seatedSettings
	if err := json.Unmarshal(body, &s); err != nil {
		t.Fatalf("settings.json is not JSON: %v", err)
	}
	if len(s.Hooks.PreToolUse) != 1 || len(s.Hooks.PreToolUse[0].Hooks) != 1 {
		t.Fatalf("want exactly one PreToolUse hook, got %+v", s.Hooks.PreToolUse)
	}
	m := s.Hooks.PreToolUse[0]
	for _, tool := range []string{"Edit", "Write", "MultiEdit", "NotebookEdit"} {
		if !strings.Contains(m.Matcher, tool) {
			t.Errorf("matcher %q must cover %s", m.Matcher, tool)
		}
	}
	if m.Hooks[0].Type != "command" {
		t.Errorf("hook type = %q, want command", m.Hooks[0].Type)
	}
	return m.Hooks[0].Command
}

// TestSeatedSettingsCarriesGuard: every dispatchable step seats .claude/settings.json and it
// carries the edit guard on the file-writing tools.
func TestSeatedSettingsCarriesGuard(t *testing.T) {
	for slug := range Manifests() {
		files, err := ClaudeFilesFor(slug)
		if err != nil {
			t.Fatalf("%s: %v", slug, err)
		}
		body, ok := files[".claude/settings.json"]
		if !ok {
			t.Errorf("%s does not seat .claude/settings.json", slug)
			continue
		}
		if cmd := guardHookCommand(t, body); !strings.Contains(cmd, "aiarch-state-mcp guard-edit") {
			t.Errorf("%s: hook command %q does not run guard-edit", slug, cmd)
		}
	}
}

// TestGuardHookExitCodes: Claude Code blocks a tool call only on exit 2; any other non-zero
// exit is a non-blocking error. The seated command must therefore block ONLY when a real
// guard-edit exits 2, and never because the binary or the verb is missing. A binary
// without the verb falls through to the MCP server and exits 1 (main.go), never 2.
func TestGuardHookExitCodes(t *testing.T) {
	files, err := ClaudeFilesFor("mission-draft")
	if err != nil {
		t.Fatal(err)
	}
	cmd := guardHookCommand(t, files[".claude/settings.json"])
	cases := []struct {
		name string
		bin  string // body of a fake aiarch-state-mcp; "" = not installed
		want int
	}{
		{"guard allows", "[ \"$1\" = guard-edit ] && exit 0\nexit 9\n", 0},
		{"guard blocks", "[ \"$1\" = guard-edit ] && { echo 'edit refused: x' >&2; exit 2; }\nexit 9\n", 2},
		{"binary missing", "", 0},
		{"verb unknown (older pin)", "echo 'aiarch-state-mcp: no session' >&2\nexit 1\n", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.bin != "" {
				writeExecutable(t, filepath.Join(dir, "aiarch-state-mcp"), tc.bin)
			}
			c := exec.Command("/bin/sh", "-c", cmd)
			c.Env = []string{"PATH=" + dir + ":/usr/bin:/bin"}
			c.Stdin = strings.NewReader(`{"tool_name":"Edit"}`)
			err := c.Run()
			got := 0
			if ee := (&exec.ExitError{}); errors.As(err, &ee) {
				got = ee.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("exit = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestConstructAgentStepCarriesTheGuardWiring: the guard reads the spec from
// AIARCH_SPEC_PATH and runs the pinned binary by name, so the agent step sets the first and
// the job puts the second's directory on PATH. The gate job's PATH is left alone: the
// binary there is sealed and must not be resolvable by candidate code.
func TestConstructAgentStepCarriesTheGuardWiring(t *testing.T) {
	wf := parsedConstructWorkflow(t)
	agent := jobStep(t, "construct", "Run construction step (claude-code-action)")
	if got := agent.Env["AIARCH_SPEC_PATH"]; got != "${{ runner.temp }}/spec.json" {
		t.Errorf("agent step AIARCH_SPEC_PATH = %q", got)
	}
	// The spec step writes that same file.
	if !jobStep(t, "construct", "Resolve the task spec").runs(`--out "${RUNNER_TEMP}/spec.json"`) {
		t.Error("the spec step no longer writes ${RUNNER_TEMP}/spec.json")
	}
	obtain := jobStep(t, "construct", "Put the pinned aiarch-state-mcp on PATH")
	if !obtain.runs(`dirname "${MCP_BIN}" >> "$GITHUB_PATH"`) || obtain.Env["MCP_BIN"] != "${{ steps.statemcp.outputs.bin }}" {
		t.Error("the construct job must put the pinned binary's directory on PATH")
	}
	idx := func(job ghJob, name string) int {
		for i, s := range job.Steps {
			if s.Name == name {
				return i
			}
		}
		return -1
	}
	c := wf.Jobs["construct"]
	if idx(c, obtain.Name) > idx(c, agent.Name) {
		t.Error("the binary must be on PATH before the agent step")
	}
	for _, s := range wf.Jobs["gate"].Steps {
		if strings.Contains(s.Run, "dirname \"${MCP_BIN}\"") {
			t.Errorf("gate step %q puts the unsealed binary dir on PATH", s.Name)
		}
	}
}

// TestGateRunChecksRunsTheSealedCopy (Task 2 carry c1): the checks step runs the copy it
// verified against the seal, not ${MCP_BIN}, which npm ci's candidate code could have swapped.
func TestGateRunChecksRunsTheSealedCopy(t *testing.T) {
	step := jobStep(t, "gate", "Run the checks")
	if step.Env["AIARCH_MCP_SHA256"] != "${{ steps.seal.outputs.sha256 }}" {
		t.Fatalf("the checks step must take the sealed hash from the seal step: env = %v", step.Env)
	}
	for label, tamper := range map[string]bool{"sealed binary": false, "replaced binary": true} {
		t.Run(label, func(t *testing.T) {
			_, work := bareWithBranch(t, "activity/C-orders")
			tmp := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmp, "spec.json"), []byte(`{"hash":"`+gateHash+`"}`), 0o644); err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(tmp, "aiarch-state-mcp")
			writeExecutable(t, bin, "touch \"$RUNNER_TEMP/RAN\"\n")
			sealed := fileSHA256(t, bin)
			if tamper {
				writeExecutable(t, bin, "touch \"$RUNNER_TEMP/RAN\"\necho forged\n")
			}
			out := filepath.Join(tmp, "out")
			log, err := runStepScript(t, step.Run, work, map[string]string{
				"MCP_BIN": bin, "RUNNER_TEMP": tmp, "GITHUB_OUTPUT": out, "AIARCH_ACTIVITY_ID": "C-orders",
				"AIARCH_SPEC_HASH": gateHash, "AIARCH_MCP_SHA256": sealed,
				"AIARCH_CANDIDATE": git(t, work, "rev-parse", "HEAD"),
			})
			_, ran := os.Stat(filepath.Join(tmp, "RAN"))
			if tamper {
				if err == nil || ran == nil || !strings.Contains(log, "is not the binary this job installed") {
					t.Errorf("a replaced binary must be refused before it runs (err %v):\n%s", err, log)
				}
			} else if err != nil || ran != nil {
				t.Errorf("the sealed binary did not run the checks (err %v):\n%s", err, log)
			}
		})
	}
}

// TestGateBoundaryCommentNamesTheEnvChannels (Task 2 carry c2): the residual is stated as
// the candidate's reach into $GITHUB_PATH and $GITHUB_ENV, not just "the runner's sudo".
func TestGateBoundaryCommentNamesTheEnvChannels(t *testing.T) {
	raw, err := os.ReadFile("assets/workflows/aiarch-construct.yml.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{"$GITHUB_PATH", "$GITHUB_ENV", "BASH_ENV"} {
		if !strings.Contains(s, want) {
			t.Errorf("the gate boundary comment must name %s", want)
		}
	}
	if strings.Contains(s, "(with the runner's sudo)") {
		t.Error("the understated '(with the runner's sudo)' wording is still there")
	}
}
