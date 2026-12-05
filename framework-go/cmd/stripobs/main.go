// Command stripobs removes observed values from the activity diagrams of project documents
// (objectNode nodes, and the inState and anchor fields), rewiring the edges through each deleted
// node. Activity diagrams carry sequencing only.
//
// Usage:
//
//	stripobs [-w] <file>...
//
// It prints, per file, what it changed and the paths that lost their only outcome (the
// UC-PATH-OUTCOME findings on the stripped document). With -w the stripped document is written
// back in place; without it nothing is written. A document with a malformed guard (an objectNode
// whose out-edge is guarded) is refused and never rewritten; the exit status is then 1.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan/migrate"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// say writes one formatted line; a failed write to the terminal is not actionable.
func say(w io.Writer, format string, a ...any) {
	_, _ = fmt.Fprintf(w, format+"\n", a...)
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("stripobs", flag.ContinueOnError)
	fs.SetOutput(stderr)
	write := fs.Bool("w", false, "rewrite each file in place")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		say(stderr, "usage: stripobs [-w] <file>...")
		return 2
	}
	status := 0
	for _, path := range fs.Args() {
		if err := one(filepath.Clean(path), *write, stdout); err != nil {
			say(stderr, "%s: %v", path, err)
			status = 1
		}
	}
	return status
}

func one(path string, write bool, out io.Writer) error {
	raw, err := os.ReadFile(path) //nolint:gosec // path is the operator's own command-line argument
	if err != nil {
		return err
	}
	stripped, rep, err := migrate.StripObservations(raw)
	say(out, "%s", path)
	if err != nil {
		for _, n := range rep.MalformedGuards {
			say(out, "  MALFORMED guarded out-edge: %s / %s", n.UseCase, n.Node)
		}
		for _, n := range rep.Dangling {
			say(out, "  MALFORMED no in-edge or no out-edge: %s / %s", n.UseCase, n.Node)
		}
		return err
	}
	say(out, "  objectNodes deleted: %d", len(rep.ObjectNodes))
	for _, n := range rep.ObjectNodes {
		say(out, "    %s / %s", n.UseCase, n.Node)
	}
	say(out, "  inState/anchor fields deleted: %d", rep.Fields)
	if err := reportLostOutcomes(out, stripped); err != nil {
		return err
	}
	if !write {
		return nil
	}
	if err := writeAtomic(path, stripped); err != nil {
		return err
	}
	say(out, "  rewritten")
	return nil
}

// writeAtomic replaces path with data: a temp file in the same directory, renamed over it, with
// the existing file's mode.
func writeAtomic(path string, data []byte) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".stripobs-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr, os.Chmod(name, info.Mode().Perm())); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// reportLostOutcomes lists the UC-PATH-OUTCOME findings of the stripped document: the paths that
// lost their only outcome (an objectNode) and now need a sendSignal to the actor.
func reportLostOutcomes(out io.Writer, stripped []byte) error {
	say(out, "  paths that lost their only outcome:")
	findings, err := methodcheck.ValidateProjectJSON(stripped, methodcheck.ValidateOptions{})
	if err != nil {
		return fmt.Errorf("methodcheck refused the stripped document, not written: %w", err)
	}
	lost := 0
	for _, f := range findings {
		if f.RuleID != "UC-PATH-OUTCOME" {
			continue
		}
		lost++
		where := ""
		if f.Location != nil {
			where = f.Location.UseCase + " / " + f.Location.Scenario
		}
		say(out, "    %s: %s", where, f.Message)
	}
	if lost == 0 {
		say(out, "    none")
	}
	return nil
}
