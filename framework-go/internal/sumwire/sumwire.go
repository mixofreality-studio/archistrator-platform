// Package sumwire is the one codec of the house sum envelope {"kind": <variant>, "model": {...}} and the
// one strict decoder every sum's model goes through: methodcheck's UI dialect and testplan's fills, forms
// and discharges alike. A leaf: it imports nothing of the platform, so both can import it.
package sumwire

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"strings"
)

// MarshalEnvelope writes the house sum envelope {"kind": <kind>, "model": <model>}.
func MarshalEnvelope[K ~string](kind K, model any) ([]byte, error) {
	m, err := json.Marshal(model)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Kind  string          `json:"kind"`
		Model json.RawMessage `json:"model"`
	}{string(kind), m})
}

// OpenEnvelope splits {"kind","model"}, strictly (StrictDecode): no other key, no key in another case, a
// non-empty kind and a model that is present and not null.
func OpenEnvelope(raw []byte) (kind string, model json.RawMessage, err error) {
	var e struct {
		Kind  string          `json:"kind"`
		Model json.RawMessage `json:"model"`
	}
	if err := StrictDecode(raw, &e); err != nil {
		return "", nil, fmt.Errorf("want a {\"kind\", \"model\"} envelope: %w", err)
	}
	if e.Kind == "" {
		return "", nil, errors.New("envelope has no kind")
	}
	if len(e.Model) == 0 || string(e.Model) == "null" {
		return "", nil, fmt.Errorf("envelope of kind %q has no model", e.Kind)
	}
	return e.Kind, e.Model, nil
}

// StrictDecode decodes raw into v refusing any field v does not declare (matched by exact case: Go's
// decoder alone would take "Kind" for "kind"), any object key written twice (at any depth: a repeated key
// would silently keep the last), and trailing data of any kind.
func StrictDecode(raw []byte, v any) error {
	if err := refuseDuplicateKeys(raw); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("trailing data after the value")
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return err
	}
	return exactKeys(generic, reflect.TypeOf(v))
}

var unmarshalerType = reflect.TypeFor[json.Unmarshaler]()

// exactKeys refuses, in every object that decodes into a struct of type t, a key that is not exactly the
// case of one of the struct's json names (jsonFields). Open values (a json.RawMessage, an interface, a type
// with its own UnmarshalJSON) are not walked: they are the caller's to decode, and stay case-sensitive.
func exactKeys(val any, t reflect.Type) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if reflect.PointerTo(t).Implements(unmarshalerType) || t.Kind() == reflect.Interface {
		return nil
	}
	switch v := val.(type) {
	case map[string]any:
		return exactObjectKeys(v, t)
	case []any:
		return exactElements(v, t)
	}
	return nil
}

func exactElements(elems []any, t reflect.Type) error {
	if t.Kind() != reflect.Slice && t.Kind() != reflect.Array {
		return nil
	}
	for _, e := range elems {
		if err := exactKeys(e, t.Elem()); err != nil {
			return err
		}
	}
	return nil
}

func exactObjectKeys(obj map[string]any, t reflect.Type) error {
	switch t.Kind() {
	case reflect.Map:
		for _, e := range obj {
			if err := exactKeys(e, t.Elem()); err != nil {
				return err
			}
		}
	case reflect.Struct:
		return exactStructKeys(obj, jsonFields(t))
	default:
	}
	return nil
}

func exactStructKeys(obj map[string]any, fields map[string]reflect.Type) error {
	for k, e := range obj {
		ft, ok := fields[k]
		if !ok {
			return fmt.Errorf("json: unknown field %q (keys are case-sensitive)", k)
		}
		if err := exactKeys(e, ft); err != nil {
			return err
		}
	}
	return nil
}

// jsonFields is the struct's fields by exact json name, as encoding/json names them: a field tagged
// exactly "-" has no key, a tag "-," names the key "-", an unexported field has no key, and an untagged
// embedded struct's fields are the struct's own (flattened, its own fields shadowing what it embeds). A
// field it cannot name as encoding/json does (two embedded structs promoting one name at one depth, which
// encoding/json drops) panics: a wire type is never written that way.
func jsonFields(t reflect.Type) map[string]reflect.Type {
	fields := map[string]reflect.Type{}
	var promoted []map[string]reflect.Type
	for i := range t.NumField() {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if embedded, ok := untaggedEmbeddedStruct(f, name); ok {
			promoted = append(promoted, jsonFields(embedded))
			continue
		}
		if f.IsExported() {
			fields[cmp.Or(name, f.Name)] = f.Type
		}
	}
	return promote(t, fields, promoted)
}

// promote is own with every promoted field added that no own field shadows; a name two embedded structs
// promote panics (see jsonFields).
func promote(t reflect.Type, own map[string]reflect.Type, promoted []map[string]reflect.Type) map[string]reflect.Type {
	out := maps.Clone(own)
	for _, inner := range promoted {
		for name, ft := range inner {
			if _, shadowed := own[name]; shadowed {
				continue
			}
			if _, twice := out[name]; twice {
				panic(fmt.Sprintf("sumwire: %s promotes the json field %q from two embedded structs", t, name))
			}
			out[name] = ft
		}
	}
	return out
}

// untaggedEmbeddedStruct: f is an embedded struct (or pointer to one) with no json name, whose fields
// encoding/json promotes into the outer object.
func untaggedEmbeddedStruct(f reflect.StructField, name string) (reflect.Type, bool) {
	if !f.Anonymous || name != "" {
		return nil, false
	}
	t := f.Type
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t, t.Kind() == reflect.Struct
}

// refuseDuplicateKeys walks the tokens of raw and refuses an object that writes a key twice.
func refuseDuplicateKeys(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := scanValue(dec); err != nil {
		var dup duplicateKeyError
		if errors.As(err, &dup) {
			return err
		}
		return nil // malformed JSON is the real decoder's error to report
	}
	return nil
}

type duplicateKeyError string

func (e duplicateKeyError) Error() string { return fmt.Sprintf("json: duplicate key %q", string(e)) }

func scanValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	d, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	if d == '{' {
		err = scanObject(dec)
	} else {
		err = scanArray(dec)
	}
	if err != nil {
		return err
	}
	_, err = dec.Token() // the closing delimiter
	return err
}

func scanObject(dec *json.Decoder) error {
	seen := map[string]bool{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return err
		}
		key, _ := kt.(string)
		if seen[key] {
			return duplicateKeyError(key)
		}
		seen[key] = true
		if err := scanValue(dec); err != nil {
			return err
		}
	}
	return nil
}

func scanArray(dec *json.Decoder) error {
	for dec.More() {
		if err := scanValue(dec); err != nil {
			return err
		}
	}
	return nil
}
