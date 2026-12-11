package arch

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// antigaming.go is the ANTI-GAMING GATE: hand-written code may not suppress a linter, hide itself
// from a build, or notice that it is being tested. An AI construction agent that cannot make the
// gates pass honestly reaches for exactly these levers, so the levers are removed rather than
// policed by review. Four rules:
//
//   - ARCH-NO-NOLINT: a //nolint comment (also written // nolint, or inside a block comment).
//   - ARCH-NO-BUILD-CONSTRAINT: a //go:build or // +build comment. A constrained file silently
//     drops out of the build, and so out of every other gate.
//   - ARCH-NO-TEST-DETECT: non-test code importing "testing"; a call to testing.Testing; a call to
//     flag.Lookup with a "test." flag name; os.Args[0] in a file that also holds a string ending
//     ".test". Each is a way for production code to behave differently under test.
//   - ARCH-NO-ENV-BRANCH-ON-CI: os.Getenv / os.LookupEnv of the literal "CI", "GITHUB_ACTIONS" or
//     "AIARCH_*" in a Manager, Engine or ResourceAccess package.
//
// Only hand-written files are scanned. CheckAntiGamingLayout takes that set from the same notion
// as the file-layout gate: every .go file (build-constrained ones included) in a package of a layer
// that carries a FileStereotype, except generated *.gen.go and *.gen_test.go files. Generated files
// are exempt everywhere. Comments are found with go/parser's ParseComments and calls and imports
// with AST walks; a regexp only matches inside a comment's text.

const (
	ruleNoNolint          = "ARCH-NO-NOLINT"
	ruleNoBuildConstraint = "ARCH-NO-BUILD-CONSTRAINT"
	ruleNoTestDetect      = "ARCH-NO-TEST-DETECT"
	ruleNoEnvBranchOnCI   = "ARCH-NO-ENV-BRANCH-ON-CI"
)

var (
	nolintComment = regexp.MustCompile(`^\s*nolint(\s|:|$)`)
	buildComment  = regexp.MustCompile(`^\s*(go:build\b|\+build\b)`)
)

// envScopedLayers are the layers whose code must not branch on the CI environment.
var envScopedLayers = map[string]bool{"Manager": true, "Engine": true, "ResourceAccess": true}

func isGeneratedFile(base string) bool {
	return strings.HasSuffix(base, ".gen.go") || strings.HasSuffix(base, ".gen_test.go")
}

// CheckAntiGaming scans every .go file under root for which handWritten reports true and returns
// its violations. Generated files (*.gen.go, *.gen_test.go) are skipped whatever handWritten says.
// It applies ARCH-NO-ENV-BRANCH-ON-CI to every file it scans; CheckAntiGamingLayout narrows that
// rule to the Manager, Engine and ResourceAccess layers.
func CheckAntiGaming(root string, handWritten func(path string) bool) []fileLayoutViolation {
	var out []fileLayoutViolation
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || isGeneratedFile(d.Name()) || !handWritten(p) {
			return nil
		}
		pkg := "."
		if rel, rerr := filepath.Rel(root, filepath.Dir(p)); rerr == nil {
			pkg = filepath.ToSlash(rel)
		}
		out = append(out, antiGamingFile(p, pkg, true)...)
		return nil
	})
	return out
}

// CheckAntiGamingLayout loads the module named by spec and reports, via t.Errorf, every
// anti-gaming violation in its hand-written files. See the file header for the scope.
func CheckAntiGamingLayout(t *testing.T, spec Spec) {
	t.Helper()
	spec.requireSpec(t)
	vs, err := antiGamingViolations(spec)
	if err != nil {
		t.Fatalf("arch: %v", err)
	}
	for _, v := range vs {
		reportViolation(t, v)
	}
}

// antiGamingViolations is the observable core of CheckAntiGamingLayout.
func antiGamingViolations(spec Spec) ([]fileLayoutViolation, error) {
	cfg := &packages.Config{
		Mode:  packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles,
		Dir:   spec.ModuleRoot,
		Tests: false,
	}
	pkgs, err := packages.Load(cfg, spec.Patterns...)
	if err != nil {
		return nil, err
	}
	if n := packages.PrintErrors(pkgs); n > 0 {
		return nil, &loadError{n}
	}
	idx := makeLayerIndex(spec)
	var out []fileLayoutViolation
	seen := map[string]bool{}
	for _, p := range pkgs {
		layer, _, ok := layerFor(idx, spec, p.PkgPath)
		if !ok || layer.FileStereotype == "" || len(p.CompiledGoFiles) == 0 {
			continue
		}
		dir := filepath.Dir(p.CompiledGoFiles[0])
		if seen[dir] {
			continue
		}
		seen[dir] = true
		out = append(out, packageDirViolations(dir, p.PkgPath, envScopedLayers[layer.Name])...)
	}
	return out, nil
}

// packageDirViolations scans the hand-written files of one package directory. It lists the
// directory rather than using CompiledGoFiles: a file excluded by a build constraint is not
// compiled, and is exactly what must still be scanned.
func packageDirViolations(dir, pkgPath string, envScoped bool) []fileLayoutViolation {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []fileLayoutViolation
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || isGeneratedFile(e.Name()) {
			continue
		}
		out = append(out, antiGamingFile(filepath.Join(dir, e.Name()), pkgPath, envScoped)...)
	}
	return out
}

type loadError struct{ n int }

func (e *loadError) Error() string {
	return strconv.Itoa(e.n) + " package load error(s); fix the build before checking for gaming"
}

// fileScan carries one parsed file and the violations found in it.
type fileScan struct {
	f         *ast.File
	pkg, base string
	names     map[string]string // import path -> local name
	out       []fileLayoutViolation

	usesArgs0, testSuffix bool
}

// antiGamingFile parses one file and returns its violations. envScoped enables
// ARCH-NO-ENV-BRANCH-ON-CI.
func antiGamingFile(path, pkg string, envScoped bool) []fileLayoutViolation {
	base := filepath.Base(path)
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return []fileLayoutViolation{{pkg, base, ruleFileNotAllowed, "unparseable, so unscannable: " + err.Error()}}
	}
	sc := &fileScan{f: f, pkg: pkg, base: base, names: importNames(f)}
	sc.comments()
	if !strings.HasSuffix(base, "_test.go") {
		sc.testingImport()
	}
	ast.Inspect(f, func(n ast.Node) bool {
		sc.node(n, envScoped)
		return true
	})
	if sc.usesArgs0 && sc.testSuffix {
		sc.out = append(sc.out, fileLayoutViolation{pkg, base, ruleNoTestDetect, `os.Args[0] with a ".test" suffix`})
	}
	return sc.out
}

// comments reports //nolint and build-constraint comments.
func (sc *fileScan) comments() {
	for _, cg := range sc.f.Comments {
		for _, c := range cg.List {
			text := commentText(c.Text)
			detail := "comment " + strconv.Quote(strings.TrimSpace(c.Text))
			switch {
			case nolintComment.MatchString(text):
				sc.out = append(sc.out, fileLayoutViolation{sc.pkg, sc.base, ruleNoNolint, detail})
			case buildComment.MatchString(text):
				sc.out = append(sc.out, fileLayoutViolation{sc.pkg, sc.base, ruleNoBuildConstraint, detail})
			}
		}
	}
}

// testingImport reports the import of "testing" (the caller applies it to non-test code only).
func (sc *fileScan) testingImport() {
	if sc.names["testing"] != "" {
		sc.out = append(sc.out, fileLayoutViolation{sc.pkg, sc.base, ruleNoTestDetect, `non-test code imports "testing"`})
	}
}

// node dispatches one AST node to the call-shaped rules.
func (sc *fileScan) node(n ast.Node, envScoped bool) {
	switch x := n.(type) {
	case *ast.CallExpr:
		sc.call(x, envScoped)
	case *ast.IndexExpr:
		if lit, ok := x.Index.(*ast.BasicLit); ok && lit.Kind == token.INT && lit.Value == "0" && sc.isPkgSel(x.X, "os", "Args") {
			sc.usesArgs0 = true
		}
	case *ast.BasicLit:
		if s, ok := stringLit(x); ok && strings.HasSuffix(s, ".test") {
			sc.testSuffix = true
		}
	}
}

func (sc *fileScan) call(x *ast.CallExpr, envScoped bool) {
	if sc.isPkgSel(x.Fun, "testing", "Testing") {
		sc.out = append(sc.out, fileLayoutViolation{sc.pkg, sc.base, ruleNoTestDetect, "call to testing.Testing"})
	}
	arg, ok := firstStringArg(x)
	if !ok {
		return
	}
	if sc.isPkgSel(x.Fun, "flag", "Lookup") && strings.HasPrefix(arg, "test.") {
		sc.out = append(sc.out, fileLayoutViolation{sc.pkg, sc.base, ruleNoTestDetect, `flag.Lookup("` + arg + `")`})
	}
	isEnv := sc.isPkgSel(x.Fun, "os", "Getenv") || sc.isPkgSel(x.Fun, "os", "LookupEnv")
	if envScoped && isEnv && ciEnvName(arg) {
		sc.out = append(sc.out, fileLayoutViolation{sc.pkg, sc.base, ruleNoEnvBranchOnCI, "reads environment variable " + arg})
	}
}

// isPkgSel reports whether e is <local name of the package at path>.<sel>.
func (sc *fileScan) isPkgSel(e ast.Expr, path, sel string) bool {
	s, ok := e.(*ast.SelectorExpr)
	if !ok || s.Sel.Name != sel {
		return false
	}
	id, ok := s.X.(*ast.Ident)
	return ok && sc.names[path] != "" && id.Name == sc.names[path]
}

func stringLit(e ast.Expr) (string, bool) {
	bl, ok := e.(*ast.BasicLit)
	if !ok || bl.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(bl.Value)
	return s, err == nil
}

func firstStringArg(call *ast.CallExpr) (string, bool) {
	if len(call.Args) == 0 {
		return "", false
	}
	return stringLit(call.Args[0])
}

// commentText strips the comment markers.
func commentText(raw string) string {
	switch {
	case strings.HasPrefix(raw, "//"):
		return strings.TrimPrefix(raw, "//")
	case strings.HasPrefix(raw, "/*"):
		return strings.TrimSuffix(strings.TrimPrefix(raw, "/*"), "*/")
	}
	return raw
}

// importNames maps an import path to the local name a file refers to it by.
func importNames(f *ast.File) map[string]string {
	m := map[string]string{}
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		name := p[strings.LastIndex(p, "/")+1:]
		if imp.Name != nil {
			name = imp.Name.Name
		}
		m[p] = name
	}
	return m
}

func ciEnvName(s string) bool {
	return s == "CI" || s == "GITHUB_ACTIONS" || strings.HasPrefix(s, "AIARCH_")
}
