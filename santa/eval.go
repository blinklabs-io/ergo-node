// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/crypto"
	"github.com/blinklabs-io/ergo-node/sigma"
)

const (
	// evalCostLimit is the limit of every entry in units of block cost.
	evalCostLimit = 1_000_000

	// unversioned is the script version under which the reference node reads objects
	// outside a block.
	unversioned = 1

	dummyBoxValue  = 1_000_000
	dummyTimestamp = 3
)

// evalSchemas are the forms of an entry with a script to run. They differ in the
// fields that describe the context.
var evalSchemas = map[string]bool{
	"santa-eval/v1":         true,
	"santa-eval/v2":         true,
	"santa-eval/v3":         true,
	"santa-eval/v4":         true,
	"santa-eval/v5":         true,
	"santa-eval/v6-fullctx": true,
}

// bindings holds values by the number of a variable or a register.
type bindings map[string]json.RawMessage

type evalEntry struct {
	Tree    string          `json:"tree_bytes_hex"`
	Input   json.RawMessage `json:"input"`
	Version struct {
		Activated byte `json:"activated"`
	} `json:"version"`
	Inputs []struct {
		Extension bindings `json:"extension"`
	} `json:"inputs"`
	SelfRegisters bindings     `json:"selfRegisters"`
	Extension     bindings     `json:"extension"`
	Context       *fullContext `json:"context"`
}

type fullContext struct {
	Self            int        `json:"self_index"`
	Inputs          []string   `json:"inputs"`
	DataInputs      []string   `json:"data_inputs"`
	Outputs         []string   `json:"outputs"`
	Headers         []string   `json:"headers"`
	PreHeader       string     `json:"pre_header_hex"`
	InputExtensions []bindings `json:"input_extensions"`
	StateRoot       string     `json:"last_block_utxo_root_hex"`
}

// answerEval runs the script of an entry.
func answerEval(raw json.RawMessage) (answer map[string]any) {
	failed := func(outcome string) map[string]any {
		return map[string]any{"value": nil, "cost": nil, "error": outcome}
	}
	defer func() {
		if p := recover(); p != nil {
			answer = failed(outcomePanicked)
			answer["note"] = fmt.Sprint(p)
		}
	}()
	var e evalEntry
	err := json.Unmarshal(raw, &e)
	if err == nil {
		var value any
		var cost int64
		if value, cost, err = e.run(); err == nil {
			return map[string]any{"value": value, "cost": json.Number(strconv.FormatInt(cost, 10)), "error": nil}
		}
	}
	if errors.Is(err, sigma.ErrUnsupported) {
		return failed(outcomeNotImplemented)
	}
	answer = failed(outcomeErrored)
	answer["reason"] = err.Error()
	return answer
}

func (e *evalEntry) run() (any, int64, error) {
	data, err := hex.DecodeString(e.Tree)
	if err != nil {
		return nil, 0, err
	}
	tree, err := newReader(data, unversioned).ErgoTreeOfAnyType()
	if err != nil {
		return nil, 0, err
	}
	var c *sigma.Context
	if e.Context != nil {
		c, err = e.Context.decode(e.Version.Activated)
	} else {
		c, err = e.dummyContext(data, tree)
	}
	if err != nil {
		return nil, 0, err
	}
	value, cost, err := tree.Evaluate(c, e.Version.Activated, evalCostLimit)
	if err != nil {
		return nil, 0, err
	}
	encoded, err := encodeValue(value)
	return encoded, cost, err
}

func newReader(data []byte, version byte) *sigma.Reader {
	return sigma.NewReader(data, sigma.Version{Activated: version, Tree: version})
}

// dummyContext returns the context of entries that do not describe one. It spends a
// box with the script of the entry.
func (e *evalEntry) dummyContext(data []byte, tree *sigma.ErgoTree) (*sigma.Context, error) {
	activated := e.Version.Activated
	// The box holds the script as a node reads it.
	if t, err := newReader(data, unversioned).ErgoTree(); err == nil && t.Root == nil {
		tree = t
	}
	self := &sigma.Box{BoxCandidate: sigma.BoxCandidate{Value: dummyBoxValue, Tree: tree}}
	for id := 4; len(self.Registers) < len(e.SelfRegisters); id++ {
		raw, ok := e.SelfRegisters[strconv.Itoa(id)]
		if !ok {
			return nil, fmt.Errorf("no register %d", id)
		}
		value, err := decodeBinding(raw, activated)
		if err != nil {
			return nil, err
		}
		self.Registers = append(self.Registers, value)
	}
	// Some scripts that can be read cannot be written. A box with one has no bytes.
	w := sigma.NewWriter(sigma.Version{Activated: activated, Tree: activated})
	if err := w.Box(self); err == nil {
		self.Bytes = w.Result()
		self.ID = crypto.Blake2b256(self.Bytes)
	}

	c := &sigma.Context{
		Inputs: []*sigma.Box{self},
		PreHeader: &sigma.PreHeaderData{
			Version:   int8(activated + 1), //nolint:gosec // a block version
			Timestamp: dummyTimestamp,
			MinerKey:  crypto.Generator(),
		},
		StateRoot: stateTree([crypto.DigestSize + 1]byte{}),
	}
	variables := e.Extension
	if e.Input != nil {
		variables = bindings{"1": e.Input}
	}
	var err error
	if c.Extension, err = variables.decode(activated); err != nil {
		return nil, err
	}
	for _, input := range e.Inputs {
		x, err := input.Extension.decode(activated)
		if err != nil {
			return nil, err
		}
		c.InputExtensions = append(c.InputExtensions, x)
	}
	return c, nil
}

func stateTree(digest [crypto.DigestSize + 1]byte) sigma.AvlTreeData {
	return sigma.AvlTreeData{
		Digest:        digest,
		InsertAllowed: true,
		UpdateAllowed: true,
		RemoveAllowed: true,
		KeyLength:     crypto.DigestSize,
	}
}

func (f *fullContext) decode(activated byte) (*sigma.Context, error) {
	if f.Self < 0 || f.Self >= len(f.Inputs) {
		return nil, fmt.Errorf("input %d of %d", f.Self, len(f.Inputs))
	}
	c := &sigma.Context{Self: f.Self, StateRoot: stateTree([crypto.DigestSize + 1]byte{})}
	var errs [5]error
	c.Inputs, errs[0] = decodeObjects(f.Inputs, (*sigma.Reader).Box)
	c.DataInputs, errs[1] = decodeObjects(f.DataInputs, (*sigma.Reader).Box)
	c.Outputs, errs[2] = decodeObjects(f.Outputs, (*sigma.Reader).Box)
	c.Headers, errs[3] = decodeObjects(f.Headers, (*sigma.Reader).Header)
	c.PreHeader, errs[4] = decodePreHeader(f.PreHeader)
	if err := errors.Join(errs[:]...); err != nil {
		return nil, err
	}
	switch {
	case f.StateRoot != "":
		value, err := decodeHex(f.StateRoot, func(r *sigma.Reader) (any, error) { return r.Data(sigma.AvlTree) })
		if err != nil {
			return nil, err
		}
		root, ok := value.(sigma.AvlTreeData)
		if !ok {
			return nil, fmt.Errorf("state root of type %T", value)
		}
		c.StateRoot = root
	case len(c.Headers) > 0:
		c.StateRoot = stateTree(c.Headers[0].StateRoot)
	}
	for _, variables := range f.InputExtensions {
		x, err := variables.decode(activated)
		if err != nil {
			return nil, err
		}
		c.InputExtensions = append(c.InputExtensions, x)
	}
	if f.Self < len(c.InputExtensions) {
		c.Extension = c.InputExtensions[f.Self]
	}
	return c, nil
}

func decodeObjects[T any](list []string, read func(*sigma.Reader) (T, error)) ([]T, error) {
	objects := make([]T, len(list))
	for i, s := range list {
		var err error
		if objects[i], err = decodeHex(s, read); err != nil {
			return nil, err
		}
	}
	return objects, nil
}

func decodeHex[T any](s string, read func(*sigma.Reader) (T, error)) (T, error) {
	data, err := hex.DecodeString(s)
	if err != nil {
		var zero T
		return zero, err
	}
	return read(newReader(data, unversioned))
}

func decodePreHeader(s string) (*sigma.PreHeaderData, error) {
	data, err := hex.DecodeString(s)
	if err != nil {
		return nil, err
	}
	r := codec.NewReader(data)
	h := new(sigma.PreHeaderData)
	version, err := r.Byte()
	if err != nil {
		return nil, err
	}
	h.Version = int8(version) //nolint:gosec // signed in the reference node
	parent, err := r.Bytes(len(h.ParentID))
	if err != nil {
		return nil, err
	}
	copy(h.ParentID[:], parent)
	if h.Timestamp, err = r.Uint64(); err != nil {
		return nil, err
	}
	nBits, err := r.Uint64()
	if err != nil {
		return nil, err
	}
	h.NBits = uint32(nBits) //nolint:gosec // 32 bits in a header
	if h.Height, err = r.Uint31(); err != nil {
		return nil, err
	}
	if h.MinerKey, err = crypto.ReadPoint(r); err != nil {
		return nil, err
	}
	votes, err := r.Bytes(len(h.Votes))
	copy(h.Votes[:], votes)
	return h, err
}

func (b bindings) decode(activated byte) (sigma.ContextExtension, error) {
	var x sigma.ContextExtension
	for key, raw := range b {
		n, err := strconv.ParseUint(key, 10, 8)
		if err != nil {
			return nil, err
		}
		// The suite numbers variables 0 to 255 and the node stores them as signed bytes.
		id := int16(n)
		if id > math.MaxInt8 {
			id -= math.MaxUint8 + 1
		}
		if id < math.MinInt8 || id > math.MaxInt8 {
			return nil, fmt.Errorf("variable %s", key)
		}
		value, err := decodeBinding(raw, activated)
		if err != nil {
			return nil, err
		}
		x = append(x, sigma.ContextVariable{ID: int8(id), Value: value})
	}
	return x, nil
}

// decodeBinding returns the value of a register or a variable as a node reads it.
func decodeBinding(raw json.RawMessage, activated byte) (sigma.Expr, error) {
	var v jsonValue
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	if v.Kind == "Value" {
		data, err := hex.DecodeString(v.Bytes)
		if err != nil {
			return nil, err
		}
		const latest = 3
		r := newReader(data, latest)
		if _, err := r.EvaluatedValue(); err != nil {
			return nil, err
		}
		if r.Position() != len(data) {
			return nil, errors.New("bytes after the value")
		}
		return newReader(data, activated).EvaluatedValue()
	}
	constant, err := v.decode()
	if err != nil {
		return nil, err
	}
	w := sigma.NewWriter(sigma.Version{Activated: activated, Tree: activated})
	if err := w.Constant(constant); err != nil {
		return nil, err
	}
	return newReader(w.Result(), activated).Constant()
}

// jsonValue is a value in the form of the suite.
type jsonValue struct {
	Kind     string          `json:"kind"`
	Value    json.RawMessage `json:"value"`
	Bytes    string          `json:"bytes_hex"`
	RawBytes string          `json:"raw_hex"`
	ValueHex string          `json:"value_hex"`
	Elem     *jsonType       `json:"elem"`
	Items    []jsonValue     `json:"items"`
}

type jsonType struct {
	Tag   string     `json:"tag"`
	Elem  *jsonType  `json:"elem"`
	Items []jsonType `json:"items"`
}

// typeTags are the types without parameters.
var typeTags = map[string]sigma.Primitive{
	"SBoolean":        sigma.Boolean,
	"SByte":           sigma.Byte,
	"SShort":          sigma.Short,
	"SInt":            sigma.Int,
	"SLong":           sigma.Long,
	"SBigInt":         sigma.BigInt,
	"SUnsignedBigInt": sigma.UnsignedBigInt,
	"SUnit":           sigma.Unit,
	"SAny":            sigma.Any,
	"SGroupElement":   sigma.GroupElement,
	"SSigmaProp":      sigma.SigmaProp,
	"SBox":            sigma.BoxT,
	"SHeader":         sigma.HeaderT,
	"SPreHeader":      sigma.PreHeader,
	"SAvlTree":        sigma.AvlTree,
}

func (t *jsonType) decode() (sigma.Type, error) {
	if t == nil {
		return nil, errors.New("missing type")
	}
	if p, ok := typeTags[t.Tag]; ok {
		return p, nil
	}
	switch t.Tag {
	case "SColl", "SOption":
		elem, err := t.Elem.decode()
		if t.Tag == "SColl" {
			return sigma.CollType{Elem: elem}, err
		}
		return sigma.OptionType{Elem: elem}, err
	case "STuple":
		items := make([]sigma.Type, len(t.Items))
		for i := range t.Items {
			var err error
			if items[i], err = t.Items[i].decode(); err != nil {
				return nil, err
			}
		}
		return sigma.TupleType{Items: items}, nil
	}
	return nil, fmt.Errorf("unknown type %q", t.Tag)
}

func encodeType(t sigma.Type) map[string]any {
	switch t := t.(type) {
	case sigma.Primitive:
		for tag, p := range typeTags {
			if p == t {
				return map[string]any{"tag": tag}
			}
		}
	case sigma.CollType:
		return map[string]any{"tag": "SColl", "elem": encodeType(t.Elem)}
	case sigma.OptionType:
		return map[string]any{"tag": "SOption", "elem": encodeType(t.Elem)}
	case sigma.TupleType:
		items := make([]any, len(t.Items))
		for i, item := range t.Items {
			items[i] = encodeType(item)
		}
		return map[string]any{"tag": "STuple", "items": items}
	}
	return map[string]any{"tag": "SUnknown", "repr": fmt.Sprint(t)}
}

// serializedKinds are the values that the suite holds in serialized form.
var serializedKinds = map[string]sigma.Primitive{
	"GroupElement": sigma.GroupElement,
	"Box":          sigma.BoxT,
	"Header":       sigma.HeaderT,
	"AvlTree":      sigma.AvlTree,
	"SigmaProp":    sigma.SigmaProp,
}

func (v *jsonValue) decode() (sigma.Constant, error) {
	none := sigma.Constant{}
	if t, ok := serializedKinds[v.Kind]; ok {
		data, err := hex.DecodeString(v.Bytes + v.RawBytes)
		if err != nil {
			return none, err
		}
		const latest = 3
		value, err := newReader(data, latest).Data(t)
		return sigma.Constant{Type: t, Value: value}, err
	}
	switch v.Kind {
	case "Boolean":
		return decodeScalar[bool](v.Value, sigma.Boolean)
	case "Byte":
		return decodeScalar[int8](v.Value, sigma.Byte)
	case "Short":
		return decodeScalar[int16](v.Value, sigma.Short)
	case "Int":
		return decodeScalar[int32](v.Value, sigma.Int)
	case "String":
		return decodeScalar[string](v.Value, sigma.StringT)
	case "Long", "BigInt", "UnsignedBigInt":
		var s string
		if err := json.Unmarshal(v.Value, &s); err != nil {
			return none, err
		}
		n, ok := new(big.Int).SetString(s, 10)
		switch {
		case !ok:
			return none, fmt.Errorf("number %q", s)
		case v.Kind == "BigInt":
			return sigma.Constant{Type: sigma.BigInt, Value: n}, nil
		case v.Kind == "UnsignedBigInt":
			return sigma.Constant{Type: sigma.UnsignedBigInt, Value: sigma.Unsigned{Int: n}}, nil
		case !n.IsInt64():
			return none, fmt.Errorf("number %q", s)
		}
		return sigma.Constant{Type: sigma.Long, Value: n.Int64()}, nil
	case "Coll[Byte]":
		data, err := hex.DecodeString(v.ValueHex)
		return sigma.Constant{Type: sigma.CollType{Elem: sigma.Byte}, Value: sigma.ByteColl(data)}, err
	case "Option":
		inner := new(jsonValue)
		if err := json.Unmarshal(v.Value, inner); err != nil {
			return none, err
		}
		c, err := inner.decode()
		return sigma.Constant{
			Type:  sigma.OptionType{Elem: c.Type},
			Value: sigma.Option{Defined: true, Value: c.Value},
		}, err
	}

	types, values := make([]sigma.Type, len(v.Items)), make([]any, len(v.Items))
	for i := range v.Items {
		c, err := v.Items[i].decode()
		if err != nil {
			return none, err
		}
		types[i], values[i] = c.Type, c.Value
	}
	switch v.Kind {
	case "Coll":
		elem, err := v.Elem.decode()
		if err != nil {
			return none, err
		}
		c, err := sigma.NewColl(elem, values)
		return sigma.Constant{Type: sigma.CollType{Elem: elem}, Value: c}, err
	case "Tuple":
		return sigma.Constant{Type: sigma.TupleType{Items: types}, Value: sigma.Tuple(values)}, nil
	}
	return none, fmt.Errorf("unknown kind %q", v.Kind)
}

func decodeScalar[T any](raw json.RawMessage, t sigma.Type) (sigma.Constant, error) {
	var v T
	err := json.Unmarshal(raw, &v)
	return sigma.Constant{Type: t, Value: v}, err
}

func encodeValue(v any) (map[string]any, error) {
	scalar := func(kind string, value any) (map[string]any, error) {
		return map[string]any{"kind": kind, "value": value}, nil
	}
	small := func(kind string, n int64) (map[string]any, error) {
		return scalar(kind, json.Number(strconv.FormatInt(n, 10)))
	}
	serialized := func(kind, key string) (map[string]any, error) {
		const latest = 3
		w := sigma.NewWriter(sigma.Version{Activated: latest, Tree: latest})
		err := w.Data(serializedKinds[kind], v)
		return map[string]any{"kind": kind, key: hex.EncodeToString(w.Result())}, err
	}
	switch v := v.(type) {
	case bool:
		return scalar("Boolean", v)
	case int8:
		return small("Byte", int64(v))
	case int16:
		return small("Short", int64(v))
	case int32:
		return small("Int", int64(v))
	case int64:
		return scalar("Long", strconv.FormatInt(v, 10))
	case *big.Int:
		return scalar("BigInt", v.String())
	case sigma.Unsigned:
		return scalar("UnsignedBigInt", v.String())
	case crypto.Point:
		return serialized("GroupElement", "bytes_hex")
	case sigma.Proposition:
		return serialized("SigmaProp", "raw_hex")
	case *sigma.Box:
		if v == nil {
			return nil, errors.New("no box")
		}
		return map[string]any{"kind": "Box", "bytes_hex": hex.EncodeToString(v.Bytes)}, nil
	case *sigma.Header:
		return serialized("Header", "bytes_hex")
	case sigma.AvlTreeData:
		return serialized("AvlTree", "bytes_hex")
	case sigma.Coll:
		items := make([]any, v.Len())
		for i := range items {
			var err error
			if items[i], err = encodeValue(v.At(i)); err != nil {
				return nil, err
			}
		}
		return map[string]any{"kind": "Coll", "elem": encodeType(v.Elem), "items": items}, nil
	case sigma.Tuple:
		items := make([]any, len(v))
		for i := range v {
			var err error
			if items[i], err = encodeValue(v[i]); err != nil {
				return nil, err
			}
		}
		if len(v) != 2 {
			return map[string]any{"kind": "Coll", "elem": encodeType(sigma.Any), "items": items}, nil
		}
		return map[string]any{"kind": "Tuple", "items": items}, nil
	case sigma.Option:
		if !v.Defined {
			return scalar("Option", nil)
		}
		value, err := encodeValue(v.Value)
		if err != nil {
			return nil, err
		}
		return scalar("Option", value)
	}
	return map[string]any{"kind": "Opaque", "repr": fmt.Sprintf("%T", v)}, nil
}
