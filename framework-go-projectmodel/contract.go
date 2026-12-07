package projectmodel

import (
	"encoding/json"
	"fmt"
	"go/token"
	"maps"
	"slices"
	"strings"
)

// Contract is one parsed .serviceContracts entry: the self-describing metadata
// plus the embedded contract document (title/$defs/interface). Unknown fields
// are ignored and absent fields default — every old document parses under
// every newer projectmodel (spec: Schema ownership & evolution).
type Contract struct {
	Key       string // the serviceContracts map key (camelCase component key)
	Component string // self-describing component field (== Key today)
	Layer     string // "Manager" | "Engine" | "ResourceAccess" | "Client" | "Utility"
	GoPackage string // e.g. "internal/manager/billing"; empty ⇒ no Go emission target
	Infra     []string
	Stub      bool
	Deps      []Dep
	// ErrorKinds is the contract's error model's mapping onto the platform's error kinds
	// (framework-go/errorcode): each code of the contract's own (an error $def's kind, e.g. a Manager's
	// "Refused") to the kind it reaches the wire as ("Unauthorized"). A code that is itself a platform
	// kind needs no entry. The generated fault seam reads it, so an arranged failure with the contract's
	// code reaches a caller as the component's own would.
	ErrorKinds map[string]string
	// ErrorModel points at the contract's error model: the $def its failures carry and the property
	// whose enum is the failure's code. Nil when the contract declares none.
	ErrorModel *ErrorModel
	Doc        *Doc
}

// ErrorModel is a contract's explicit pointer to its error model: Def names the $def an operation's
// error carries, Discriminator the property of it whose string enum is the set of codes the contract
// fails with. A pointer rather than a naming convention, because a contract's error model is one of
// its $defs and nothing in a $def's shape says it is the one: the contract says so itself, once, and
// every reader (the CONTRACT-ERROR-KIND rule, the codes a test plan's failNext may name, the generated
// fault seams) reads this one field. One pointer, not a list: a contract's operations fail with one
// error shape.
type ErrorModel struct {
	Def           string `json:"def"`
	Discriminator string `json:"discriminator"`
}

// maxRefHops bounds a $ref chain, so a cycle is an error rather than a hang.
const maxRefHops = 16

// Codes resolves the error model against the contract's $defs: the string enum of Def's
// Discriminator property, through any $ref to another $def on the way (the def itself, or the
// property), sorted and without repeats. An error says which link does not resolve.
func (em ErrorModel) Codes(defs map[string]json.RawMessage) ([]string, error) {
	if em.Def == "" || em.Discriminator == "" {
		return nil, fmt.Errorf("errorModel needs both def and discriminator, has def %q and discriminator %q", em.Def, em.Discriminator)
	}
	def, err := resolveDef(defs, defs[em.Def], em.Def)
	if err != nil {
		return nil, err
	}
	var obj struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(def, &obj); err != nil {
		return nil, fmt.Errorf("errorModel def %s is not an object schema: %w", em.Def, err)
	}
	prop, ok := obj.Properties[em.Discriminator]
	if !ok {
		return nil, fmt.Errorf("errorModel def %s has no property %q", em.Def, em.Discriminator)
	}
	prop, err = resolveDef(defs, prop, em.Def+"."+em.Discriminator)
	if err != nil {
		return nil, err
	}
	return enumCodes(prop, em.Def+"."+em.Discriminator)
}

// enumCodes is the non-empty string enum of schema, sorted and without repeats; what names it for an
// error.
func enumCodes(schema json.RawMessage, what string) ([]string, error) {
	var enum struct {
		Enum []any `json:"enum"`
	}
	if err := json.Unmarshal(schema, &enum); err != nil || len(enum.Enum) == 0 {
		return nil, fmt.Errorf("errorModel %s is no enum", what)
	}
	var codes []string
	for _, v := range enum.Enum {
		code, ok := v.(string)
		if !ok || code == "" {
			return nil, fmt.Errorf("errorModel %s's enum holds %v, which is no non-empty string", what, v)
		}
		if !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	slices.Sort(codes)
	return codes, nil
}

// resolveDef follows schema's "$ref": "#/$defs/<Name>" links through defs to the schema they end at.
// what names the schema for an error.
func resolveDef(defs map[string]json.RawMessage, schema json.RawMessage, what string) (json.RawMessage, error) {
	for range maxRefHops {
		if len(schema) == 0 {
			return nil, fmt.Errorf("errorModel %s names no $def of the contract", what)
		}
		var node struct {
			Ref string `json:"$ref"`
		}
		if err := json.Unmarshal(schema, &node); err != nil || node.Ref == "" {
			return schema, nil
		}
		name, ok := strings.CutPrefix(node.Ref, "#/$defs/")
		if !ok {
			return nil, fmt.Errorf("errorModel %s refers to %q, which is no #/$defs/ entry of the contract", what, node.Ref)
		}
		next, ok := defs[name]
		if !ok {
			return nil, fmt.Errorf("errorModel %s refers to $defs %s, which the contract does not declare", what, name)
		}
		schema, what = next, name
	}
	return nil, fmt.Errorf("errorModel %s: a $ref chain longer than %d", what, maxRefHops)
}

// ErrorCodes is the codes of the contract's error model (ErrorModel.Codes over its $defs); nil when it
// declares none.
func (c *Contract) ErrorCodes() ([]string, error) {
	if c.ErrorModel == nil {
		return nil, nil
	}
	var defs map[string]json.RawMessage
	if c.Doc != nil {
		defs = c.Doc.Defs
	}
	return c.ErrorModel.Codes(defs)
}

// Dep is one DI constructor dependency. Exactly one of Component / GoType is
// set: a COMPONENT dep references another serviceContracts entry; a PLAIN dep
// carries a verbatim Go type (+ optional import).
type Dep struct {
	Name      string `json:"name"`
	Component string `json:"component,omitempty"`
	GoType    string `json:"goType,omitempty"`
	GoImport  string `json:"goImport,omitempty"`
	// Setting names the deployment setting that supplies this plain dependency's value: cfg.<Field>
	// in the production composition, the setting's default in a scenario. It must be of a type
	// compatible with GoType (duration <-> time.Duration, string, bool, int).
	Setting string `json:"setting,omitempty"`
}

// ParseContract parses one serviceContracts entry. The raw entry doubles as
// the contract document Parse consumes (title/$defs/interface).
func ParseContract(key string, raw json.RawMessage) (*Contract, error) {
	var meta struct {
		Component string   `json:"component"`
		Layer     string   `json:"layer"`
		GoPackage string   `json:"goPackage"`
		Infra     []string `json:"infra"`
		Stub      bool     `json:"stub"`
		Deps      []Dep    `json:"deps"`
		// ErrorKinds: see Contract.ErrorKinds.
		ErrorKinds map[string]string `json:"errorKinds"`
		// ErrorModel: see Contract.ErrorModel.
		ErrorModel *ErrorModel `json:"errorModel"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, fmt.Errorf("contract %s: metadata: %w", key, err)
	}
	doc, err := Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("contract %s: %w", key, err)
	}
	return &Contract{
		Key: key, Component: meta.Component, Layer: meta.Layer,
		GoPackage: meta.GoPackage, Infra: meta.Infra, Stub: meta.Stub,
		Deps: meta.Deps, ErrorKinds: meta.ErrorKinds, ErrorModel: meta.ErrorModel, Doc: doc,
	}, nil
}

// The fields each contract object may carry. ParseContract ignores anything else so an old reader
// parses a newer document; ValidateContract refuses it, because a field no schema defines is a
// misspelling (goPackge) or a guess that no generator will ever read.
var (
	contractFields   = fieldSet("component", "layer", "goPackage", "infra", "stub", "deps", "title", "$id", "$schema", "$defs", "interface", "notes", "railAuthority", "ownedPaths", "errorKinds", "errorModel")
	errorModelFields = fieldSet("def", "discriminator")
	interfaceFields  = fieldSet("name", "layer", "operations")
	operationFields  = fieldSet("name", "params", "result", "error", "readOnly", "blocking", "ui")
	paramFields      = fieldSet("name", "pointer", "schema")
	depFields        = fieldSet("name", "component", "goType", "goImport", "setting")
)

func fieldSet(names ...string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[n] = true
	}
	return out
}

// ValidateContract reports every loadability problem in one serviceContracts entry at once: an
// undecodable document, fields the schema does not define, an unknown layer, zero operations, an
// operation a Go-emitting contract cannot export, and a built Manager/Engine/ResourceAccess
// contract with no goPackage. A contract that emits no Go (a Client or Utility with no goPackage,
// or a stub) may name its operations as it likes: they are not Go identifiers.
func ValidateContract(key string, raw json.RawMessage) Problems {
	base := "serviceContracts." + key
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return Problems{problem(base, CodeDecode, "contract %s: %v", key, err)}
	}
	probs := unknownFields(base, top, contractFields)
	var meta struct {
		Layer     string            `json:"layer"`
		GoPackage string            `json:"goPackage"`
		Stub      bool              `json:"stub"`
		Deps      []json.RawMessage `json:"deps"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return append(probs, problem(base, CodeDecode, "contract %s: metadata: %v", key, err))
	}
	if !knownLayers[meta.Layer] {
		probs = append(probs, problem(base+".layer", CodeLayerUnknown, "contract %s: unknown layer %q", key, meta.Layer))
	}
	if !meta.Stub && meta.GoPackage == "" && isJoinableLayer(meta.Layer) {
		probs = append(probs, problem(base+".goPackage", CodeGoPackageMissing, "contract %s (%s) is built and has no goPackage, so no generator has a package to emit into", key, meta.Layer))
	}
	probs = append(probs, nestedFieldProblems(base, top, meta.Deps)...)
	emitsGo := !meta.Stub && (meta.GoPackage != "" || isJoinableLayer(meta.Layer))
	return append(probs, interfaceProblems(base+".interface", key, top["interface"], emitsGo)...)
}

// nestedFieldProblems is the unknown fields of a contract's nested objects besides its interface: each
// dependency and the errorModel pointer.
func nestedFieldProblems(base string, top map[string]json.RawMessage, deps []json.RawMessage) Problems {
	var probs Problems
	for i, d := range deps {
		probs = append(probs, objectFields(fmt.Sprintf("%s.deps[%d]", base, i), d, depFields)...)
	}
	if em, ok := top["errorModel"]; ok {
		probs = append(probs, objectFields(base+".errorModel", em, errorModelFields)...)
	}
	return probs
}

// interfaceProblems checks a contract's interface descriptor: its fields, that it names itself
// and has at least one operation, and each operation.
func interfaceProblems(path, key string, raw json.RawMessage, emitsGo bool) Problems {
	if len(raw) == 0 || string(raw) == "null" {
		return Problems{problem(path, CodeDecode, "contract %s: document has no interface descriptor", key)}
	}
	var iface map[string]json.RawMessage
	if err := json.Unmarshal(raw, &iface); err != nil {
		return Problems{problem(path, CodeDecode, "contract %s: interface: %v", key, err)}
	}
	probs := unknownFields(path, iface, interfaceFields)
	var name string
	_ = json.Unmarshal(iface["name"], &name)
	if name == "" {
		probs = append(probs, problem(path+".name", CodeDecode, "contract %s: document has no interface descriptor", key))
	}
	var ops []json.RawMessage
	if rawOps := iface["operations"]; len(rawOps) != 0 && string(rawOps) != "null" {
		if err := json.Unmarshal(rawOps, &ops); err != nil {
			return append(probs, problem(path+".operations", CodeDecode, "contract %s: operations: %v", key, err))
		}
	}
	if len(ops) == 0 {
		return append(probs, problem(path+".operations", CodeOpsEmpty, "contract %s has no operations: a contract with nothing to call generates nothing", key))
	}
	for i, op := range ops {
		probs = append(probs, operationProblems(fmt.Sprintf("%s.operations[%d]", path, i), op, emitsGo)...)
	}
	return probs
}

// operationProblems checks one operation: its fields, its params' fields, and (when the contract
// emits Go) that its name is an exported Go identifier.
func operationProblems(path string, raw json.RawMessage, emitsGo bool) Problems {
	var op map[string]json.RawMessage
	if err := json.Unmarshal(raw, &op); err != nil {
		return Problems{problem(path, CodeDecode, "operation: %v", err)}
	}
	probs := unknownFields(path, op, operationFields)
	var name string
	_ = json.Unmarshal(op["name"], &name)
	if emitsGo && !token.IsExported(name) {
		probs = append(probs, problem(path+".name", CodeOpUnexported, "operation %q is not an exported Go name (it must start with an upper-case letter): the generated interface method would be invisible to its callers", name))
	}
	var params []json.RawMessage
	if err := json.Unmarshal(op["params"], &params); err == nil {
		for i, p := range params {
			probs = append(probs, objectFields(fmt.Sprintf("%s.params[%d]", path, i), p, paramFields)...)
		}
	}
	return probs
}

// objectFields reports the fields of one JSON object that are not in allowed.
func objectFields(path string, raw json.RawMessage, allowed map[string]bool) Problems {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil // a wrongly typed element is the typed decode's to refuse, not a field problem
	}
	return unknownFields(path, obj, allowed)
}

// unknownFields reports each key of obj that is not in allowed, in key order.
func unknownFields(path string, obj map[string]json.RawMessage, allowed map[string]bool) Problems {
	var probs Problems
	for _, k := range slices.Sorted(maps.Keys(obj)) {
		if !allowed[k] {
			probs = append(probs, problem(path+"."+k, CodeFieldUnknown, "unknown field %q", k))
		}
	}
	return probs
}
