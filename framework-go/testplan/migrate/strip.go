// Package migrate holds one-shot document migrations for the test-plan redesign. They work on
// raw JSON so they can read documents that the current codec refuses.
package migrate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// NodeRef names one activity-diagram node by its use case and node id.
type NodeRef struct{ UseCase, Node string }

// StripReport is what StripObservations changed (or refused to change).
type StripReport struct {
	ObjectNodes     []NodeRef // deleted nodes
	Fields          int       // inState + anchor fields deleted from surviving nodes
	MalformedGuards []NodeRef // an objectNode with a guarded out-edge: refused, the document is not rewritten
}

// ordObj is a JSON object that remembers its key order.
type ordObj struct {
	keys []string
	vals map[string]any
}

func (o *ordObj) str(k string) string { s, _ := o.vals[k].(string); return s }

func (o *ordObj) put(k string, v any) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

// del removes key k and reports whether it was present.
func (o *ordObj) del(k string) bool {
	if _, ok := o.vals[k]; !ok {
		return false
	}
	delete(o.vals, k)
	for i, kk := range o.keys {
		if kk == k {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
	return true
}

func (o *ordObj) clone() *ordObj {
	c := &ordObj{keys: append([]string(nil), o.keys...), vals: make(map[string]any, len(o.vals))}
	for k, v := range o.vals {
		c.vals[k] = v
	}
	return c
}

func parseValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch tok {
	case json.Delim('{'):
		return parseObject(dec)
	case json.Delim('['):
		return parseArray(dec)
	}
	return tok, nil // string, json.Number, bool, nil
}

func parseObject(dec *json.Decoder) (*ordObj, error) {
	o := &ordObj{vals: map[string]any{}}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, err
		}
		k, _ := kt.(string)
		v, err := parseValue(dec)
		if err != nil {
			return nil, err
		}
		o.put(k, v)
	}
	_, err := dec.Token() // the closing brace
	return o, err
}

func parseArray(dec *json.Decoder) ([]any, error) {
	arr := []any{}
	for dec.More() {
		v, err := parseValue(dec)
		if err != nil {
			return nil, err
		}
		arr = append(arr, v)
	}
	_, err := dec.Token() // the closing bracket
	return arr, err
}

func writeValue(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case *ordObj:
		return writeObject(buf, x)
	case []any:
		return writeArray(buf, x)
	}
	var sb bytes.Buffer
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	buf.Write(bytes.TrimRight(sb.Bytes(), "\n"))
	return nil
}

func writeObject(buf *bytes.Buffer, o *ordObj) error {
	buf.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		if err := writeValue(buf, k); err != nil {
			return err
		}
		buf.WriteByte(':')
		if err := writeValue(buf, o.vals[k]); err != nil {
			return err
		}
	}
	buf.WriteByte('}')
	return nil
}

func writeArray(buf *bytes.Buffer, a []any) error {
	buf.WriteByte('[')
	for i, e := range a {
		if i > 0 {
			buf.WriteByte(',')
		}
		if err := writeValue(buf, e); err != nil {
			return err
		}
	}
	buf.WriteByte(']')
	return nil
}

// StripObservations works on raw JSON (it must read documents the new codec refuses). For each objectNode:
// every (in-edge, out-edge) pair becomes in→out keeping the in-edge's guard; edges touching the node are
// deleted. inState and anchor are deleted everywhere; notes stay. Idempotent.
//
// An activity diagram is any object carrying a "nodes" and an "edges" array; its use case is the id of
// the object that holds it under "activity". If any objectNode has a guarded out-edge the document is
// refused: the input is returned unchanged with an error and the node named in MalformedGuards.
func StripObservations(raw []byte) ([]byte, StripReport, error) {
	var rep StripReport
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	root, err := parseValue(dec)
	if err != nil {
		return nil, rep, fmt.Errorf("strip: decode: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, rep, errors.New("strip: trailing data after the JSON document")
	}
	walk(root, "", &rep)
	if len(rep.MalformedGuards) > 0 {
		return raw, rep, malformedError(rep.MalformedGuards)
	}
	var compact bytes.Buffer
	if err := writeValue(&compact, root); err != nil {
		return nil, rep, fmt.Errorf("strip: encode: %w", err)
	}
	var out bytes.Buffer
	if err := json.Indent(&out, compact.Bytes(), "", "  "); err != nil {
		return nil, rep, fmt.Errorf("strip: indent: %w", err)
	}
	return out.Bytes(), rep, nil
}

func malformedError(refs []NodeRef) error {
	names := make([]string, 0, len(refs))
	for _, m := range refs {
		names = append(names, m.UseCase+"/"+m.Node)
	}
	return fmt.Errorf("strip: objectNode with a guarded out-edge, document not rewritten: %s", strings.Join(names, ", "))
}

func walk(v any, uc string, rep *StripReport) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			walk(e, uc, rep)
		}
	case *ordObj:
		walkObject(x, uc, rep)
	}
}

func walkObject(o *ordObj, uc string, rep *StripReport) {
	if d, ok := diagramOf(o); ok {
		stripDiagram(uc, d, rep)
		return // diagram internals hold no nested diagrams
	}
	for _, k := range o.keys {
		cuc := uc
		if id := o.str("id"); k == "activity" && id != "" {
			cuc = id
		}
		walk(o.vals[k], cuc, rep)
	}
}

// diagram is an activity diagram object: it carries a nodes and an edges array.
type diagram struct {
	obj          *ordObj
	nodes, edges []any
}

func diagramOf(o *ordObj) (diagram, bool) {
	nodes, nok := o.vals["nodes"].([]any)
	edges, eok := o.vals["edges"].([]any)
	return diagram{o, nodes, edges}, nok && eok
}

func edgeKey(e *ordObj) string {
	return e.str("from") + "\x00" + e.str("to") + "\x00" + e.str("kind") + "\x00" + e.str("guard")
}

func isObjectNode(n any) (*ordObj, bool) {
	no, ok := n.(*ordObj)
	return no, ok && no.str("kind") == "objectNode"
}

func stripDiagram(uc string, d diagram, rep *StripReport) {
	var objIDs []string
	for _, n := range d.nodes {
		if no, ok := isObjectNode(n); ok {
			objIDs = append(objIDs, no.str("id"))
		}
	}
	bad := guardedOutEdges(uc, objIDs, d.edges)
	if len(bad) > 0 { // refuse before touching anything
		rep.MalformedGuards = append(rep.MalformedGuards, bad...)
		return
	}
	edges := d.edges
	for _, id := range objIDs {
		edges = rewire(id, edges)
	}
	d.obj.vals["edges"] = edges
	d.obj.vals["nodes"] = survivingNodes(uc, d.nodes, rep)
}

// guardedOutEdges names the object nodes that have a guarded out-edge.
func guardedOutEdges(uc string, objIDs []string, edges []any) []NodeRef {
	var bad []NodeRef
	for _, id := range objIDs {
		for _, e := range edges {
			if eo, ok := e.(*ordObj); ok && eo.str("from") == id && eo.str("guard") != "" {
				bad = append(bad, NodeRef{uc, id})
				break
			}
		}
	}
	return bad
}

// rewire removes node id from the edge list: each in-edge is replaced, in place, by one copy per
// out-edge pointing at the out-edge's target; the out-edges are dropped; an edge already present
// is not duplicated.
func rewire(id string, edges []any) []any {
	var outs []*ordObj
	seen := map[string]bool{}
	for _, e := range edges {
		eo, ok := e.(*ordObj)
		if !ok {
			continue
		}
		seen[edgeKey(eo)] = true
		if eo.str("from") == id && eo.str("to") != id {
			outs = append(outs, eo)
		}
	}
	next := []any{}
	for _, e := range edges {
		eo, ok := e.(*ordObj)
		switch {
		case !ok:
			next = append(next, e)
		case eo.str("from") == id: // out-edge, or a self-loop: deleted
		case eo.str("to") == id:
			next = append(next, rewired(eo, outs, seen)...)
		default:
			next = append(next, e)
		}
	}
	return next
}

func rewired(in *ordObj, outs []*ordObj, seen map[string]bool) []any {
	var res []any
	for _, out := range outs {
		c := in.clone()
		c.put("to", out.str("to"))
		if !seen[edgeKey(c)] {
			seen[edgeKey(c)] = true
			res = append(res, c)
		}
	}
	return res
}

// survivingNodes drops the object nodes (recording them) and deletes inState and anchor from the rest.
func survivingNodes(uc string, nodes []any, rep *StripReport) []any {
	kept := []any{}
	for _, n := range nodes {
		if no, ok := isObjectNode(n); ok {
			rep.ObjectNodes = append(rep.ObjectNodes, NodeRef{uc, no.str("id")})
			continue
		}
		if no, ok := n.(*ordObj); ok {
			rep.Fields += deleteFields(no, "inState", "anchor")
		}
		kept = append(kept, n)
	}
	return kept
}

func deleteFields(o *ordObj, names ...string) int {
	n := 0
	for _, name := range names {
		if o.del(name) {
			n++
		}
	}
	return n
}
