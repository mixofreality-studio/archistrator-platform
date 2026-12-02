// Command gen-scaffold-mod writes assets/scaffold/go.mod.tmpl and go.sum.tmpl: the tidied
// form of the module every project is born with, from the pins in scaffold.go. Run it from
// method-assets at release, once the pinned platform tags resolve:
//
//	go run ./cmd/gen-scaffold-mod
//
// It renders the real scaffold's gate test into a throwaway module, starts go.mod from the
// pins and the tool list, and lets `go mod tidy` decide everything else. Nothing here
// enumerates indirect requires, so the result cannot be subtly untidy.
//
// With -check it writes nothing: it refuses the COMMITTED go.mod.tmpl when any platform pin
// in it is below the newest tag of its module in this checkout, or its own tag is absent.
// Run it at tag time, before tagging method-assets; release-gate.yml runs it on every pushed
// method-assets tag. ISS-040: app-generator v0.35.0..v0.37.0 were tagged while the committed
// scaffold still pinned v0.34.0, and nothing at tag time noticed.
//
//	go run ./cmd/gen-scaffold-mod -check
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	methodassets "github.com/mixofreality-studio/archistrator-platform/method-assets"
)

const probeModule = "example.com/aiarch-scaffold-probe"

func main() {
	check := flag.Bool("check", false, "refuse the committed scaffold go.mod.tmpl if any platform pin is stale; write nothing")
	flag.Parse()
	var err error
	if *check {
		err = checkSeated("assets/scaffold")
	} else {
		err = run("assets/scaffold")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "gen-scaffold-mod:", err)
		os.Exit(1)
	}
}

// checkSeated applies the stale-pin refusal to the committed go.mod.tmpl under dest.
func checkSeated(dest string) error {
	b, err := os.ReadFile(filepath.Join(dest, "go.mod.tmpl")) // #nosec G304 -- dest is this tool's own constant
	if err != nil {
		return err
	}
	return checkPinsCurrent(string(b))
}

func run(dest string) error {
	mod, sum, err := tidiedModule()
	if err != nil {
		return err
	}
	if !strings.Contains(string(mod), "module "+probeModule+"\n") {
		return fmt.Errorf("tidied go.mod lost its module line:\n%s", mod)
	}
	if err := checkPinsCurrent(string(mod)); err != nil {
		return err
	}
	tmpl := strings.Replace(string(mod), "module "+probeModule+"\n", "module [[.ModulePath]]\n", 1)
	if err := os.WriteFile(filepath.Join(dest, "go.mod.tmpl"), []byte(tmpl), 0o600); err != nil { // #nosec G703 -- dest is this tool's own constant
		return err
	}
	return os.WriteFile(filepath.Join(dest, "go.sum.tmpl"), sum, 0o600) // #nosec G703 -- dest is this tool's own constant
}

// tidiedModule tidies the starting go.mod beside the seated gate in a temp dir and returns the
// resulting go.mod and go.sum.
func tidiedModule() (mod, sum []byte, err error) {
	files, err := methodassets.ScaffoldFiles(methodassets.ScaffoldData{ModulePath: probeModule})
	if err != nil {
		return nil, nil, err
	}
	dir, err := os.MkdirTemp("", "gen-scaffold-mod")
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	for _, seat := range []string{methodassets.ArchGatePath, methodassets.DepsPinPath} {
		dest := filepath.Join(dir, seat)
		if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
			return nil, nil, err
		}
		if err := os.WriteFile(dest, files[seat], 0o600); err != nil { // #nosec G703 -- under our own temp dir
			return nil, nil, err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(startingMod()), 0o600); err != nil {
		return nil, nil, err
	}
	cmd := exec.Command("go", "mod", "tidy")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOFLAGS=-mod=mod")
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, nil, fmt.Errorf("go mod tidy: %w\n%s", err, out)
	}
	if mod, err = os.ReadFile(filepath.Join(dir, "go.mod")); err != nil { // #nosec G304 -- our own temp dir
		return nil, nil, err
	}
	sum, err = os.ReadFile(filepath.Join(dir, "go.sum")) // #nosec G304 -- our own temp dir
	return mod, sum, err
}

// startingMod is what tidy starts from: the module, the pins and the tools.
func startingMod() string {
	var b strings.Builder
	fmt.Fprintf(&b, "module %s\n\ngo %s\n\nrequire (\n", probeModule, methodassets.GoVersion)
	reqs := methodassets.ScaffoldRequires()
	paths := make([]string, 0, len(reqs))
	for p := range reqs {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		fmt.Fprintf(&b, "\t%s %s\n", p, reqs[p])
	}
	b.WriteString(")\n\ntool (\n")
	for _, t := range methodassets.ScaffoldTools() {
		fmt.Fprintf(&b, "\t%s\n", t)
	}
	b.WriteString(")\n")
	return b.String()
}

// checkPinsCurrent refuses a scaffold that pins any platform module below its newest
// release tag, or that it cannot check (ISS-035-1). Tags come from `git tag --list` in the
// repo this runs in; a failed or tagless read is a refusal, never a pass.
func checkPinsCurrent(mod string) error {
	out, err := exec.Command("git", "tag", "--list").Output()
	if err != nil {
		return fmt.Errorf("cannot read repo tags to check pins (refusing to write an unchecked scaffold): %w", err)
	}
	return pinsCurrent(mod, strings.Fields(string(out)))
}

// pinsCurrent is checkPinsCurrent over a given tag list: nil only when every platform pin in
// mod is at its module's newest release tag. An empty tag list is a refusal, never a pass.
func pinsCurrent(mod string, tags []string) error {
	if len(tags) == 0 {
		return fmt.Errorf("no tags in this checkout (shallow or tagless?); refusing an unchecked scaffold")
	}
	stale := StalePins(PlatformPins(mod), tags)
	if len(stale) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("refusing a stale scaffold (ISS-035-1, ISS-040); bump scaffold.go and re-run gen-scaffold-mod:")
	for _, s := range stale {
		b.WriteString("\n  " + s.String())
	}
	return errors.New(b.String())
}
