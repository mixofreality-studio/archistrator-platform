// Package arch is a go/packages-based architecture-rules checker for Method
// systems. A consuming module runs Check from an ordinary go test, supplying a
// Spec that maps its directories to Method layers. The checker enforces, in one
// pass: (0) EVERY loaded internal package classifies into exactly one declared
// layer — there is no "other" bucket, so a rogue package (e.g. a "domain" dir)
// invented to sidestep the layer model fails the build; (1) downward-only layer
// imports (no up, no sideways); (2) Temporal is imported only by the designated
// layer; (3) each classified package exposes an exported interface matching its
// layer's suffix; (4) every method of those interfaces returns error as its
// last result; (5) — when an allowlist is supplied — every non-stdlib
// production import resolves to a sanctioned dependency prefix.
//
// The checker is deliberately closed: there are no per-call opt-outs for the
// structural rules. The only knobs are the Spec's layer set and (optional)
// dependency allowlist, both of which live in the consuming module's test where
// any change is visible in review. There is no whitelist that quietly exempts a
// package from layering, naming, or sideways rules — that absence is the point.
//
// The ONE exception to "every loaded package is classified and fully checked" is
// STRUCTURAL, not a per-call opt-out: a package recognized as a GENERATED
// TEST-DOUBLE (see isGeneratedTestDouble) is test-support, not a Method component,
// and is skipped before classification — exactly like the empty-syntax skip below.
// Both skips are recognized from properties of the code itself (no production
// files; entirely generated + named "fake"), so neither can be named into
// existence by a Spec field the way TemporalExemptPackages names a package — there
// is still no whitelist that exempts a *business* package from layering, naming,
// or sideways rules.
package arch

import (
	"fmt"
	"go/types"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Layer is one horizontal Method layer, ordered top→bottom in Spec.Layers.
//
// Sideways imports (a package importing a sibling in its own layer) are ALWAYS
// forbidden — Method components never call peers in their own layer — so there
// is no per-layer toggle for it.
type Layer struct {
	Name        string         // "Manager", "Engine", "ResourceAccess"
	DirPrefix   string         // path under ModulePrefix, NO trailing slash, e.g. "manager"
	IfaceSuffix *regexp.Regexp // exported-interface name pattern; nil = skip naming + return checks

	// FileStereotype is the layer's file-layout stereotype ("manager", "engine",
	// "access", "client"). When non-empty, CheckFileLayout enforces the closed
	// hand-file set on every leaf package of this layer: <leaf><stereotype>.go,
	// per-workflow files (Manager layer only), <stereotype>_test.go, *.gen.go.
	// Empty disables file-layout enforcement for the layer.
	FileStereotype string
}

// Spec parameterizes Check for one consuming module.
type Spec struct {
	ModuleRoot    string   // dir to run packages.Load from (the module root)
	ModulePrefix  string   // import-path prefix for internal packages, with trailing slash
	Patterns      []string // load patterns, e.g. []string{"./internal/..."}
	Layers        []Layer  // ordered top→bottom
	TemporalLayer string   // Layer.Name permitted to import go.temporal.io/*

	// TemporalExemptPackages is the explicit, minimal allowlist of NON-Manager
	// packages sanctioned to import go.temporal.io/* — the single architecturally
	// unavoidable exception to "Temporal lives only in the Manager layer". The one
	// member today is the ResourceAccess that fronts the durable-execution
	// substrate ITSELF (durableExecutionAccess): the RA whose fronted Resource IS
	// Temporal, so its concrete adapter must speak the Temporal control-plane SDK,
	// exactly as the Postgres RA's adapter speaks pgx and the Git RA's adapter
	// speaks go-git. Entries are matched by import-path SUFFIX (e.g.
	// "resourceaccess/durableexecution"), so the consuming module names the
	// package in its own test where the exemption is visible in review.
	//
	// The exemption is DELIBERATELY NARROW: it relaxes ONLY the Temporal-isolation
	// rule for a listed package. That package is still fully subject to every other
	// rule — classification (Rule 0), downward-only / no-sideways imports (Rule 1),
	// interface naming + error returns (Rules 3/4), and the dependency allowlist
	// (Rule 5). So a listed RA may import the Temporal SDK in its concrete adapter,
	// but it CANNOT import a business layer, expose a non-Access port, or pull in an
	// unsanctioned dependency. The contract surface staying Temporal-free (the port
	// interface + value types carry zero Temporal lexeme) is the component
	// contract's own promise, enforced by its design + review; the allowlist here
	// grants the import, it does not certify opacity. Leave nil/empty (the default)
	// and the rule stays strict for every package — existing consumers unaffected.
	TemporalExemptPackages []string

	// AllowedImportPrefixes is the dependency allowlist for the consuming
	// module's PRODUCTION code (Check loads with Tests:false, so test-only
	// imports are never scanned). When non-empty, every non-stdlib import of
	// every loaded package must be matched — as a string prefix — by one of
	// these entries, else it is reported as a disallowed dependency. The
	// module's own internal packages must be covered too (typically by the org
	// prefix). Leave nil/empty to DISABLE the allowlist (the default; existing
	// consumers are unaffected). This is how a Method system pins itself to a
	// fixed, operator-curated infrastructure menu — an unsanctioned driver
	// (e.g. a MongoDB client) fails the build.
	AllowedImportPrefixes []string

	// loadErr is why MethodSpec could not derive the module prefix; every Check*
	// entry fails on it rather than checking nothing.
	loadErr error
}

// requireSpec fails the test when the spec could not be built from the module.
func (s Spec) requireSpec(t *testing.T) {
	t.Helper()
	if s.loadErr != nil {
		t.Fatalf("arch: %v", s.loadErr)
	}
}

// MethodSpec returns the standard Method layer configuration: Client (entry
// point, no interface requirement) over Manager (façade, no interface
// requirement) over Engine (Engine$) over ResourceAccess (Access$) over the
// Utility bar (utility/, no interface requirement), with Temporal permitted only
// in Manager. Sideways imports are always forbidden (Method components never call
// peers in their own layer), so the ONLY permitted internal packages are client/,
// manager/, engine/, resourceaccess/ and utility/ (plus their component
// sub-packages). Anything else — a "domain", "shared", "common", or generic
// "util" dir invented to dodge the layer model — is unclassified and fails
// Check's classification rule.
//
// The Utility bar is modelled as the BOTTOM-most layer so the Utility-bar
// exception to closed layering ([[the-method-layers]]) falls out of the existing
// downward-import rule: any layer importing a utility/ package is a legal
// downward edge, while a utility/ package importing a business-layer package
// (manager/engine/resourceaccess/client) is an upward import and is rejected — a
// Utility is cross-cutting infrastructure and must not depend on the business
// layers. Utilities expose concern-named ports (e.g. Security), not Engine$/
// Access$ ports, so the Utility layer carries no IfaceSuffix. A Utility imports
// no Temporal (it is not the TemporalLayer), so a utility/ package that pulls in
// go.temporal.io still fails the Temporal-isolation rule.
//
// The module prefix is DERIVED from <moduleRoot>/go.mod (`<module>/internal/`), so no
// consumer can hand it a prefix that matches nothing and turn every layer rule into a
// silent pass (the seated gate did exactly that). An unreadable go.mod fails every
// Check* call loudly. The dependency allowlist starts at the framework's menu
// (DefaultAllowedImportPrefixes); a consumer appends only its own extras.
func MethodSpec(moduleRoot string) Spec {
	module, err := ModulePathOf(moduleRoot)
	prefix, allowed := "", DefaultAllowedImportPrefixes("")
	if err == nil {
		prefix, allowed = module+"/internal/", DefaultAllowedImportPrefixes(module)
	}
	return Spec{
		ModuleRoot:            moduleRoot,
		ModulePrefix:          prefix,
		AllowedImportPrefixes: allowed,
		loadErr:               err,
		Patterns:              []string{"./internal/..."},
		Layers: []Layer{
			{Name: "Client", DirPrefix: "client", IfaceSuffix: nil, FileStereotype: "client"},
			{Name: "Manager", DirPrefix: "manager", IfaceSuffix: nil, FileStereotype: "manager"},
			{Name: "Engine", DirPrefix: "engine", IfaceSuffix: regexp.MustCompile(`Engine$`), FileStereotype: "engine"},
			{Name: "ResourceAccess", DirPrefix: "resourceaccess", IfaceSuffix: regexp.MustCompile(`Access$`), FileStereotype: "access"},
			{Name: "Utility", DirPrefix: "utility", IfaceSuffix: nil, FileStereotype: ""},
		},
		TemporalLayer: "Manager",
	}
}

// Check loads the module and reports every architecture violation via t.Errorf.
func Check(t *testing.T, spec Spec) {
	t.Helper()
	spec.requireSpec(t)
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedImports | packages.NeedTypes |
			packages.NeedTypesInfo | packages.NeedSyntax | packages.NeedCompiledGoFiles,
		Dir:   spec.ModuleRoot,
		Tests: false,
	}
	pkgs, err := packages.Load(cfg, spec.Patterns...)
	if err != nil {
		t.Fatalf("arch: packages.Load: %v", err)
	}
	if n := packages.PrintErrors(pkgs); n > 0 {
		t.Fatalf("arch: %d package load error(s); fix the build before checking architecture", n)
	}
	// Guard against a vacuously-passing test: if the patterns matched nothing
	// (e.g. someone narrowed Patterns to a path that no longer exists), there is
	// no architecture to check and the test would silently pass. Fail loudly.
	if len(pkgs) == 0 {
		t.Fatalf("arch: patterns %v matched no packages; the architecture test would pass vacuously — fix the load patterns", spec.Patterns)
	}

	// Rule 5: dependency allowlist (opt-in). Scanned across ALL loaded packages
	// independently of layer classification, so an unclassified internal package
	// cannot smuggle in an unsanctioned dependency.
	if len(spec.AllowedImportPrefixes) > 0 {
		checkAllowlist(t, pkgs, spec.AllowedImportPrefixes)
	}

	layerIndex := makeLayerIndex(spec)
	permitted := makePermitted(spec)
	for _, pkg := range pkgs {
		checkPackage(t, pkg, spec, layerIndex, permitted)
	}
}

func makeLayerIndex(spec Spec) func(string) (int, bool) {
	return func(pkgPath string) (int, bool) {
		rel := strings.TrimPrefix(pkgPath, spec.ModulePrefix)
		if rel == pkgPath {
			return 0, false
		}
		for i, l := range spec.Layers {
			if rel == l.DirPrefix || strings.HasPrefix(rel, l.DirPrefix+"/") {
				return i, true
			}
		}
		return 0, false
	}
}

func makePermitted(spec Spec) string {
	dirs := make([]string, len(spec.Layers))
	for i, l := range spec.Layers {
		dirs[i] = l.DirPrefix + "/"
	}
	return strings.Join(dirs, ", ")
}

// layerFor resolves pkgPath's classified Layer, plus its index in spec.Layers,
// via layerIndex's prefix classification. It is the single place that turns an
// index into a Layer value, shared by Check's structural rules (checkPackage)
// and CheckFileLayout's file rules (fileLayoutViolations) so neither
// reimplements the ModulePrefix/DirPrefix matching housed in makeLayerIndex.
func layerFor(layerIndex func(string) (int, bool), spec Spec, pkgPath string) (layer Layer, idx int, ok bool) {
	idx, ok = layerIndex(pkgPath)
	if !ok {
		return Layer{}, 0, false
	}
	return spec.Layers[idx], idx, true
}

func checkPackage(t *testing.T, pkg *packages.Package, spec Spec, layerIndex func(string) (int, bool), permitted string) {
	t.Helper()
	// A directory that contributes no production Go files (e.g. one holding
	// only an external _test.go package) compiles to nothing and cannot smuggle
	// logic — Check loads with Tests:false, so test code is never importable by
	// production. Skip it; a rogue package hiding real code still has parsed
	// syntax and is caught below.
	if len(pkg.Syntax) == 0 {
		return
	}
	// A GENERATED TEST-DOUBLE package (see isGeneratedTestDouble) is test-support,
	// not a Method component — skip it before layer classification, exactly like
	// the empty-syntax skip above. This is what lets a Fake<Iface> double import
	// its own contract package (necessarily a same-layer edge, since the double
	// lives beside the contract it fakes) without tripping the sideways-import
	// rule, and frees it from the interface-naming rule a struct-only double could
	// never satisfy.
	if isGeneratedTestDouble(pkg) || isGeneratedScenarioCompose(pkg, spec) {
		return
	}
	layer, pkgIdx, ok := layerFor(layerIndex, spec, pkg.PkgPath)
	if !ok {
		// Rule 0: every loaded internal package MUST classify into a declared
		// layer. There is no "unclassified" escape — a rogue package invented
		// to sit outside the layer model (a "domain", "shared", or "common"
		// dir) lands here and fails the build. Method has only Clients /
		// Managers / Engines / ResourceAccess / Resources / Utilities; shared
		// typed models belong to the ResourceAccess that fronts them.
		reportViolation(t, fileLayoutViolation{pkg.PkgPath, "", ruleLayerUnclassified,
			fmt.Sprintf("the package is not part of any Method layer — it sits outside the layer model; the only permitted internal package roots are: %s", permitted)})
		return
	}
	checkPackageImports(t, pkg, spec, pkgIdx, layer, layerIndex)
	checkPackageInterfaces(t, pkg, layer)
}

// isGeneratedTestDouble reports whether pkg is a GENERATED TEST-DOUBLE package: a
// STRUCTURAL category recognized from the code itself — mirroring the
// len(pkg.Syntax)==0 skip in checkPackage — never a name-based per-call opt-out
// (which Spec deliberately forbids; see the package doc). A package qualifies iff
// BOTH:
//
//  1. its import-path leaf segment is exactly "fake" (the path ends "/fake"), AND
//  2. every one of its compiled Go files is generated (basename matches
//     "*.gen.go").
//
// Requiring ALL files generated — not just the "fake" leaf name — is what keeps a
// HAND-WRITTEN package that happens to be named "fake" from ever qualifying: add
// one hand file and the package falls straight back under full layer/import/naming
// enforcement (see TestCheck_HandwrittenFakeLeafStillFails). A qualifying package
// carries no business logic of its own: it exists purely to hold a Fake<Iface>
// struct that names its contract's types, so it must import the contract package —
// an edge that, sitting beside the contract in the same layer, is always a
// sideways import — and it exposes no {Name}Access/{Name}Engine-shaped port for
// the interface-naming rule to hold it to.
func isGeneratedTestDouble(pkg *packages.Package) bool {
	if !strings.HasSuffix(pkg.PkgPath, "/fake") {
		return false
	}
	if len(pkg.CompiledGoFiles) == 0 {
		return false
	}
	for _, f := range pkg.CompiledGoFiles {
		if !strings.HasSuffix(filepath.Base(f), ".gen.go") {
			return false
		}
	}
	return true
}

// ScenarioComposeDir is the module-relative directory (under internal/) of the
// generated scenariocompose package: the test-subject constructors
// composegen emits. It is TEST SUPPORT, not a Method component - it builds
// every layer's component from the real substrates a scenario test boots, so
// it necessarily imports across all layers and sits outside them.
const ScenarioComposeDir = "scenariocompose"

// isGeneratedScenarioCompose reports whether pkg is the generated
// scenariocompose package: STRUCTURAL, like isGeneratedTestDouble - it is
// internal/scenariocompose directly under the module prefix AND every one of
// its compiled Go files is generated (basename "*.gen.go"). Add one hand file
// and it falls straight back under full layer classification (Rule 0), so a
// hand-written package cannot hide behind the name.
func isGeneratedScenarioCompose(pkg *packages.Package, spec Spec) bool {
	if spec.ModulePrefix == "" || pkg.PkgPath != spec.ModulePrefix+ScenarioComposeDir {
		return false
	}
	if len(pkg.CompiledGoFiles) == 0 {
		return false
	}
	for _, f := range pkg.CompiledGoFiles {
		if !strings.HasSuffix(filepath.Base(f), ".gen.go") {
			return false
		}
	}
	return true
}

func checkPackageImports(t *testing.T, pkg *packages.Package, spec Spec, pkgIdx int, layer Layer, layerIndex func(string) (int, bool)) {
	t.Helper()
	// Rule 1 & 2: import edges.
	importPaths := make([]string, 0, len(pkg.Imports))
	for ip := range pkg.Imports {
		importPaths = append(importPaths, ip)
	}
	sort.Strings(importPaths)
	isExempt := temporalExempt(pkg.PkgPath, spec.TemporalExemptPackages)
	for _, ip := range importPaths {
		checkImport(t, ip, pkg.PkgPath, spec, pkgIdx, layer, isExempt, layerIndex)
	}
}

func checkImport(t *testing.T, ip, pkgPath string, spec Spec, pkgIdx int, layer Layer, isExempt bool, layerIndex func(string) (int, bool)) {
	t.Helper()
	if strings.Contains(ip, "go.temporal.io") {
		if layer.Name != spec.TemporalLayer && !isExempt {
			reportViolation(t, fileLayoutViolation{pkgPath, ip, ruleTemporalLayer,
				fmt.Sprintf("the %s layer imports Temporal; only the %s layer may (or a package explicitly listed in Spec.TemporalExemptPackages)", layer.Name, spec.TemporalLayer)})
		}
		return
	}
	j, ok := layerIndex(ip)
	if !ok {
		return
	}
	switch {
	case j < pkgIdx:
		reportViolation(t, fileLayoutViolation{pkgPath, ip, ruleUpwardImport,
			fmt.Sprintf("a %s package imports a %s package — upward import forbidden", layer.Name, spec.Layers[j].Name)})
	case j == pkgIdx:
		reportViolation(t, fileLayoutViolation{pkgPath, ip, ruleSidewaysImport,
			fmt.Sprintf("imports a sibling in the same %s layer — sideways import forbidden; Method components do not call peers in their own layer", layer.Name)})
	}
}

func checkPackageInterfaces(t *testing.T, pkg *packages.Package, layer Layer) {
	t.Helper()
	if layer.IfaceSuffix == nil {
		return
	}
	ifaces := exportedInterfaces(pkg)
	matched := false
	for name, iface := range ifaces {
		if !layer.IfaceSuffix.MatchString(name) {
			continue
		}
		matched = true
		checkInterfaceMethodReturns(t, pkg, name, iface)
	}
	if !matched {
		reportViolation(t, fileLayoutViolation{pkg.PkgPath, "", ruleIfaceMissing,
			fmt.Sprintf("the %s package exposes no exported interface matching %q", layer.Name, layer.IfaceSuffix.String())})
	}
}

func checkInterfaceMethodReturns(t *testing.T, pkg *packages.Package, name string, iface *types.Interface) {
	t.Helper()
	for m := range iface.Methods() {
		sig := m.Type().(*types.Signature)
		res := sig.Results()
		if res.Len() == 0 || res.At(res.Len()-1).Type().String() != "error" {
			reportViolation(t, fileLayoutViolation{pkg.PkgPath, name + "." + m.Name(), ruleIfaceErrorResult,
				"the method's last result is not error"})
		}
	}
}

// checkAllowlist reports every non-stdlib production import that no allowed
// prefix covers. Stdlib imports (first path segment carries no dot) are always
// permitted; the allowlist governs only third-party / cross-module dependencies.
func checkAllowlist(t *testing.T, pkgs []*packages.Package, allowed []string) {
	t.Helper()
	for _, pkg := range pkgs {
		checkPackageAllowlist(t, pkg, allowed)
	}
}

func checkPackageAllowlist(t *testing.T, pkg *packages.Package, allowed []string) {
	t.Helper()
	importPaths := make([]string, 0, len(pkg.Imports))
	for ip := range pkg.Imports {
		importPaths = append(importPaths, ip)
	}
	sort.Strings(importPaths)
	for _, ip := range importPaths {
		if isStdlibImport(ip) {
			continue
		}
		if !isAllowedImport(ip, allowed) {
			reportViolation(t, fileLayoutViolation{pkg.PkgPath, ip, ruleDisallowedDep,
				"disallowed dependency (not on the sanctioned allowlist; an aiarch operator must add it before it may be used)"})
		}
	}
}

func isAllowedImport(ip string, allowed []string) bool {
	for _, prefix := range allowed {
		if strings.HasPrefix(ip, prefix) {
			return true
		}
	}
	return false
}

// temporalExempt reports whether pkgPath is on the Temporal-isolation allowlist,
// matched by import-path suffix. An entry of "resourceaccess/durableexecution"
// matches ".../internal/resourceaccess/durableexecution" but NOT a sibling — the
// match is anchored on a path boundary so a prefix like "durableexecutionx" or a
// substring elsewhere in the path cannot accidentally exempt a package.
func temporalExempt(pkgPath string, exempt []string) bool {
	for _, e := range exempt {
		if e == "" {
			continue
		}
		if pkgPath == e || strings.HasSuffix(pkgPath, "/"+e) {
			return true
		}
	}
	return false
}

// isStdlibImport reports whether an import path is part of the Go standard
// library. The convention (shared with goimports/golang.org/x/tools) is that a
// stdlib path's first segment contains no dot — "context", "net/http",
// "encoding/json" — whereas a third-party path's first segment is a host like
// "github.com" or "go.temporal.io".
func isStdlibImport(importPath string) bool {
	first := importPath
	if before, _, ok := strings.Cut(importPath, "/"); ok {
		first = before
	}
	return !strings.Contains(first, ".")
}

func exportedInterfaces(pkg *packages.Package) map[string]*types.Interface {
	out := map[string]*types.Interface{}
	if pkg.Types == nil {
		return out
	}
	scope := pkg.Types.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if !obj.Exported() {
			continue
		}
		tn, ok := obj.(*types.TypeName)
		if !ok {
			continue
		}
		if iface, ok := tn.Type().Underlying().(*types.Interface); ok {
			out[name] = iface
		}
	}
	return out
}
