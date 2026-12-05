package conformance

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The database is never seeded (the test-plan redesign): tests are black box and reach state only
// through real contract calls. No Go, TypeScript, Markdown or template file of the platform may
// carry a seed construct. The pattern is built by concatenation so this file matches none of it,
// and the walk skips no file by path except fixtures under testdata/, .git and node_modules.
func TestNoSeedCode(t *testing.T) {
	pattern := regexp.MustCompile("(?i)" + strings.Join([]string{
		"seed" + "Resource", "Resource" + "Seed", "seed" + "Postgres", "seed" + "GitHub", "seed" + "GitRepo",
	}, "|"))
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	var hits []string
	scanned := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "testdata", ".git", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		switch filepath.Ext(path) {
		case ".go", ".ts", ".md", ".tmpl":
		default:
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanned++
		rel, _ := filepath.Rel(root, path)
		for i, line := range strings.Split(string(b), "\n") {
			if pattern.MatchString(line) {
				hits = append(hits, rel+":"+strconv.Itoa(i+1))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned == 0 {
		t.Fatal("the walk scanned no file")
	}
	for _, h := range hits {
		t.Errorf("seed construct at %s", h)
	}
}
