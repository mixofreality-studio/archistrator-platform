package scenariohost

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// dirtyCommit writes a commit (a leak.txt on an empty tree, child of main) into the bare repo and
// returns its hash: the test's own handle dirtying the repository, no host seeding primitive.
func dirtyCommit(t *testing.T, dir string) string {
	t.Helper()
	run := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Stdin = strings.NewReader(stdin)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	blob := run("x", "hash-object", "-w", "--stdin")
	tree := run("100644 blob "+blob+"\tleak.txt\n", "mktree")
	return run("", "commit-tree", tree, "-p", "main", "-m", "dirty")
}

// A scenario starts from the seed repository: what the one before it committed, on main or on
// another branch, is gone.
func TestRunScenario_ResetsGitReposToSeed(t *testing.T) {
	h := Start(t)
	h.RunScenario(t, probeComponent, "reset-dirty-P1", func(t *testing.T) {
		if out, err := exec.Command("git", "-C", h.Repo.Dir, "update-ref", "refs/heads/main", dirtyCommit(t, h.Repo.Dir)).CombinedOutput(); err != nil {
			t.Fatalf("advance main: %v: %s", err, out)
		}
		if out, err := exec.Command("git", "-C", h.Repo.Dir, "branch", "side", "main").CombinedOutput(); err != nil {
			t.Fatalf("branch side: %v: %s", err, out)
		}
	})
	h.RunScenario(t, probeComponent, "reset-clean-P1", func(t *testing.T) {
		out, err := exec.Command("git", "-C", h.Repo.Dir, "ls-tree", "-r", "--name-only", "main").CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != "" {
			t.Fatalf("main tree after reset = %q, %v; want empty", out, err)
		}
		branches, err := exec.Command("git", "-C", h.Repo.Dir, "branch", "--format=%(refname:short)").CombinedOutput()
		if err != nil || strings.TrimSpace(string(branches)) != "main" {
			t.Fatalf("branches after reset = %q, %v; want only main", branches, err)
		}
	})
}
