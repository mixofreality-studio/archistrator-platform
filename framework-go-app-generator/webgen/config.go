package webgen

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	slashpath "path"
	"path/filepath"
	"regexp"
)

// ConfigFile is the conventional name of a webApp's webgen config, beside its
// package.json.
const ConfigFile = "webgen.json"

// Config is one webApp's generator input (webgen.json). Paths are relative to
// the directory holding the config, which is the webApp root every output path
// is written under.
type Config struct {
	// App names the app in generated titles ("<app> preview fixture").
	App string
	// Surface is the slot-5 UI surface the fixtures belong to (the client id,
	// e.g. "web-client"); fixtures live at <root>/<surface>/<screen>/<state>.json.
	// Only the preview shell reads it, so a config without the preview carries none:
	// the bootstrap config is the one every browser surface of a project shares, and
	// a per-surface stamp in it made two surfaces built in parallel conflict on it.
	Surface string
	// OAS is the server's generated OpenAPI document (httpgen).
	OAS string
	// MCPTools is the directory of the server's generated MCP tool tables.
	MCPTools string
	// FixturesEnv names the environment variable that points the preview build
	// and the fixture test at another fixture root (e.g. test-local fixtures).
	FixturesEnv string
	// Composition are the hand-declared composition routes, in config order.
	Composition []CompositionRoute
	// RestOnly names every op the server registers no MCP tool for, so it binds
	// `tool: null`: the composition routes, and any OAS op that is REST-only on
	// purpose. An op with no tool that is not named here fails generation, and
	// so does a name here that is not such an op (see CheckRestOnly).
	RestOnly []string
	// MCPOptional says the app may have no MCP tools, or not yet: an op with no tool then
	// simply binds `tool: null`, and no tool directory is required.
	MCPOptional bool
	// Preview says the app has the preview shell. Default true; a fresh project starts
	// without it, and webgen then generates only the transport.
	Preview bool
}

// The name limits keep every templated TypeScript line within the app's
// prettier printWidth (100) whatever the names are, so generated and scaffolded
// files are prettier-clean by construction: prettier re-wraps a line only when
// it crosses the width, and these names are the only variable-length parts.
var (
	appRE   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	kebabRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	envRE   = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,59}$`)
)

const maxSurface = 24

// LoadConfig reads a webgen.json.
func LoadConfig(file string) (Config, error) {
	src, err := os.ReadFile(file) // #nosec G304 -- the config path is the generator's own input
	if err != nil {
		return Config{}, fmt.Errorf("webgen: read config: %w", err)
	}
	return ParseConfig(src)
}

// ParseConfig reads webgen.json bytes. Composition route result schemas keep
// the key order the file wrote them in, because they are copied into
// fixtures.schema.json verbatim.
func ParseConfig(src []byte) (Config, error) {
	doc, err := ParseYAML(src) // JSON is YAML; the YAML reader keeps key order
	if err != nil {
		return Config{}, err
	}
	root := obj(doc)
	if root == nil {
		return Config{}, fmt.Errorf("webgen: config is not an object")
	}
	c := Config{
		App:         str(root, "app"),
		Surface:     str(root, "surface"),
		OAS:         str(root, "oas"),
		MCPTools:    str(root, "mcpTools"),
		FixturesEnv: str(root, "fixturesEnv"),
		MCPOptional: boolOr(root, "mcpOptional", false),
		Preview:     boolOr(root, "preview", true),
	}
	routes, err := compositionRoutes(obj(path(root, "composition")))
	if err != nil {
		return Config{}, err
	}
	c.Composition = routes
	restOnly, err := strList(root, "restOnly")
	if err != nil {
		return Config{}, err
	}
	c.RestOnly = restOnly
	return c, c.Validate()
}

// boolOr reads an optional boolean.
func boolOr(o *Object, key string, def bool) bool {
	v, ok := o.Get(key)
	if !ok {
		return def
	}
	b, ok := v.(bool)
	if !ok {
		return def
	}
	return b
}

// strList reads an optional array of strings.
func strList(o *Object, key string) ([]string, error) {
	v, ok := o.Get(key)
	if !ok {
		return nil, nil
	}
	items, ok := v.([]Value)
	if !ok {
		return nil, fmt.Errorf("webgen: config: %s must be an array of strings", key)
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		s, ok := item.(string)
		if !ok || s == "" {
			return nil, fmt.Errorf("webgen: config: %s must be an array of non-empty strings", key)
		}
		out = append(out, s)
	}
	return out, nil
}

// Validate checks the fields every generator relies on.
func (c Config) Validate() error {
	switch {
	case !appRE.MatchString(c.App):
		return fmt.Errorf("webgen: config: app %q must be 1-40 lower-case letters, digits or '-'", c.App)
	case (c.Preview || c.Surface != "") && !validSurface(c.Surface):
		return fmt.Errorf("webgen: config: surface %q must be kebab-case, at most %d characters (the preview shell needs one)", c.Surface, maxSurface)
	case c.OAS == "":
		return fmt.Errorf("webgen: config: oas is required")
	case c.MCPTools == "":
		return fmt.Errorf("webgen: config: mcpTools is required")
	case !envRE.MatchString(c.FixturesEnv):
		return fmt.Errorf("webgen: config: fixturesEnv %q must be an UPPER_SNAKE environment variable of at most 60 characters", c.FixturesEnv)
	}
	return nil
}

// validSurface reports whether s can name a surface: its file paths and the preview's
// fixture root are built from it.
func validSurface(s string) bool {
	return kebabRE.MatchString(s) && len(s) <= maxSurface
}

func compositionRoutes(o *Object) ([]CompositionRoute, error) {
	if o == nil {
		return nil, nil
	}
	var out []CompositionRoute
	for _, id := range o.Keys() {
		v, _ := o.Get(id)
		r := CompositionRoute{OpID: id, Method: str(obj(v), "method"), Path: str(obj(v), "path"), Hand: boolOr(obj(v), "hand", false)}
		r.Result, _ = obj(v).Get("result")
		if r.Method == "" || r.Path == "" || obj(r.Result) == nil {
			return nil, fmt.Errorf("webgen: config: composition route %q needs method, path and a result schema", id)
		}
		out = append(out, r)
	}
	return out, nil
}

func str(o *Object, key string) string {
	if o == nil {
		return ""
	}
	v, _ := o.Get(key)
	s, _ := v.(string)
	return s
}

// Inputs are the resolved generator inputs: the parsed OAS and the tool set.
type Inputs struct {
	Config Config
	OAS    Value
	Tools  map[string]bool
}

// LoadInputs reads the OAS and the tool tables a config names, resolving its
// paths against dir (the webApp root).
func LoadInputs(dir string, c Config) (Inputs, error) {
	src, err := os.ReadFile(filepath.Join(dir, c.OAS)) // #nosec G304 -- the OAS path is the generator's own input
	if err != nil {
		return Inputs{}, fmt.Errorf("webgen: read OAS: %w", err)
	}
	return inputsFrom(c, src, func() (map[string]bool, error) { return LoadMCPTools(filepath.Join(dir, c.MCPTools)) })
}

// LoadInputsFS is LoadInputs over a file system holding the repository: dir is the slash-separated
// webApp root inside fsys, and the config's paths resolve against it (a path above fsys's root is
// an error). The generator reads the clients' emission this way, from memory.
func LoadInputsFS(fsys fs.FS, dir string, c Config) (Inputs, error) {
	oas, err := rooted(dir, c.OAS)
	if err != nil {
		return Inputs{}, err
	}
	src, err := fs.ReadFile(fsys, oas)
	if err != nil {
		return Inputs{}, fmt.Errorf("webgen: read OAS: %w", err)
	}
	tools, err := rooted(dir, c.MCPTools)
	if err != nil {
		return Inputs{}, err
	}
	return inputsFrom(c, src, func() (map[string]bool, error) { return LoadMCPToolsFS(fsys, tools) })
}

// rooted resolves rel against dir as a slash path inside an fs.FS: the result may not leave it.
func rooted(dir, rel string) (string, error) {
	p := slashpath.Join(dir, rel)
	if !fs.ValidPath(p) {
		return "", fmt.Errorf("webgen: %q resolves to %q, outside the repository", rel, p)
	}
	return p, nil
}

// inputsFrom parses the OAS and reads the tool tables.
func inputsFrom(c Config, oas []byte, loadTools func() (map[string]bool, error)) (Inputs, error) {
	doc, err := ParseYAML(oas)
	if err != nil {
		return Inputs{}, err
	}
	tools, err := loadTools()
	if err != nil {
		if !c.MCPOptional && !noOperations(doc, err) {
			return Inputs{}, err
		}
		tools = map[string]bool{}
	}
	return Inputs{Config: c, OAS: doc, Tools: tools}, nil
}

// noOperations reports whether err is only the absence of MCP tool tables and the OAS declares
// no operation: a design whose browser surfaces front no exposed Manager yet has nothing for a
// tool to serve, so the empty tool set is the right one and the surface carries zero API
// operations. A malformed table, or tables missing while the OAS has operations, still fails.
func noOperations(oas Value, err error) bool {
	if !errors.Is(err, errNoTools) {
		return false
	}
	paths := obj(path(oas, "paths"))
	return paths == nil || len(paths.Keys()) == 0
}

// Bindings is every binding the OpsClient carries: the OAS ops and the
// composition routes, in OpId order. An op left without a tool must be declared
// REST-only (CheckRestOnly).
func (in Inputs) Bindings() ([]Binding, error) {
	derived, err := DeriveBindings(in.OAS, in.Tools)
	if err != nil {
		return nil, err
	}
	all, err := WithComposition(derived, in.Config.Composition)
	if err != nil {
		return nil, err
	}
	if in.Config.MCPOptional {
		return all, nil
	}
	return all, CheckRestOnly(all, in.Config.RestOnly)
}
