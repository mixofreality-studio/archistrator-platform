package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const withObject = `{"useCase":{"id":"uc","activity":{"nodes":[{"id":"a","kind":"action"},{"id":"o","kind":"objectNode","inState":"[s]"},{"id":"b","kind":"action"}],` +
	`"edges":[{"from":"a","to":"o","kind":"controlFlow","guard":""},{"from":"o","to":"b","kind":"controlFlow","guard":""}]}}}`

const guardedOut = `{"useCase":{"id":"uc","activity":{"nodes":[{"id":"a","kind":"action"},{"id":"o","kind":"objectNode"},{"id":"b","kind":"action"}],` +
	`"edges":[{"from":"a","to":"o","kind":"controlFlow","guard":""},{"from":"o","to":"b","kind":"guardedFlow","guard":"[x]"}]}}}`

func TestRun_RewritesWithDashW(t *testing.T) {
	p := filepath.Join(t.TempDir(), "doc.json")
	if err := os.WriteFile(p, []byte(withObject), 0o640); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{p}, &out, &errb); code != 0 {
		t.Fatalf("dry run exit %d: %s", code, errb.String())
	}
	if got, _ := os.ReadFile(p); string(got) != withObject {
		t.Fatal("a run without -w must not write")
	}
	if code := run([]string{"-w", p}, &out, &errb); code != 0 {
		t.Fatalf("-w exit %d: %s", code, errb.String())
	}
	got, _ := os.ReadFile(p)
	if strings.Contains(string(got), "objectNode") || !strings.Contains(string(got), `"to": "b"`) {
		t.Fatalf("not rewritten: %s", got)
	}
	if info, _ := os.Stat(p); info.Mode().Perm() != 0o640 {
		t.Fatalf("mode changed to %v", info.Mode().Perm())
	}
	if ents, _ := os.ReadDir(filepath.Dir(p)); len(ents) != 1 {
		t.Fatalf("temp file left behind: %v", ents)
	}
}

func TestRun_RefusedDocumentIsUntouched(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(p, []byte(guardedOut), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{"-w", p}, &out, &errb); code == 0 {
		t.Fatal("a refused document must exit non-zero")
	}
	if got, _ := os.ReadFile(p); string(got) != guardedOut {
		t.Fatalf("refused document was modified: %s", got)
	}
	if strings.Contains(out.String(), "deleted:") {
		t.Fatalf("counts printed for a refused document: %s", out.String())
	}
}
