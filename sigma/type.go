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

package sigma

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// Type is the type of a value: a Primitive, CollType, OptionType, TupleType,
// FuncType or TypeVar.
type Type interface {
	fmt.Stringer
	// code identifies the type, or its constructor, in serialized form.
	code() byte
}

// Primitive is a type without parameters.
type Primitive byte

// The types without parameters. Up to UnsignedBigInt they can be combined with a
// type constructor in one byte.
const (
	Boolean        Primitive = 1
	Byte           Primitive = 2
	Short          Primitive = 3
	Int            Primitive = 4
	Long           Primitive = 5
	BigInt         Primitive = 6
	GroupElement   Primitive = 7
	SigmaProp      Primitive = 8
	UnsignedBigInt Primitive = 9
	Any            Primitive = 97
	Unit           Primitive = 98
	BoxT           Primitive = 99
	AvlTree        Primitive = 100
	ContextT       Primitive = 101
	StringT        Primitive = 102
	HeaderT        Primitive = 104
	PreHeader      Primitive = 105
	Global         Primitive = 106
)

const (
	primitiveRange = 12

	codeColl           = 1 * primitiveRange
	codeNestedColl     = 2 * primitiveRange
	codeOption         = 3 * primitiveRange
	codeOptionColl     = 4 * primitiveRange
	codePair1          = 5 * primitiveRange // the first item is embedded
	codePair2          = 6 * primitiveRange // the second item is embedded
	codeTriple         = codePair2
	codePairSymmetric  = 7 * primitiveRange
	codeQuadruple      = codePairSymmetric
	codeTuple          = 8 * primitiveRange
	codeTypeVar        = 103
	lastTypeCode       = byte(Global)
	lastDataTypeCode   = 111
	codeFunc           = 112
	maxTupleTypeLength = math.MaxUint8
)

var primitiveNames = map[Primitive]string{
	Boolean: "Boolean", Byte: "Byte", Short: "Short", Int: "Int", Long: "Long",
	BigInt: "BigInt", GroupElement: "GroupElement", SigmaProp: "SigmaProp",
	UnsignedBigInt: "UnsignedBigInt", Any: "Any", Unit: "Unit", BoxT: "Box",
	AvlTree: "AvlTree", ContextT: "Context", StringT: "String", HeaderT: "Header",
	PreHeader: "PreHeader", Global: "SigmaDslBuilder",
}

func (p Primitive) code() byte { return byte(p) }

func (p Primitive) String() string {
	if name, ok := primitiveNames[p]; ok {
		return name
	}
	return fmt.Sprintf("Primitive(%d)", byte(p))
}

// CollType is the type of a collection.
type CollType struct{ Elem Type }

func (CollType) code() byte { return codeColl }

func (t CollType) String() string { return "Coll[" + t.Elem.String() + "]" }

// OptionType is the type of an optional value.
type OptionType struct{ Elem Type }

func (OptionType) code() byte { return codeOption }

func (t OptionType) String() string { return "Option[" + t.Elem.String() + "]" }

// TupleType is the type of a tuple. The format allows tuples of any length, though
// only those of two or more items can be written.
type TupleType struct{ Items []Type }

func (TupleType) code() byte { return codeTuple }

func (t TupleType) String() string { return "(" + joinTypes(t.Items) + ")" }

// FuncType is the type of a function.
type FuncType struct {
	Args   []Type
	Result Type
	Params []TypeVar
}

func (FuncType) code() byte { return codeFunc }

func (t FuncType) String() string {
	return "(" + joinTypes(t.Args) + ") => " + t.Result.String()
}

// TypeVar is a named type variable.
type TypeVar struct{ Name string }

func (TypeVar) code() byte { return codeTypeVar }

func (t TypeVar) String() string { return t.Name }

func joinTypes(types []Type) string {
	names := make([]string, len(types))
	for i, t := range types {
		names[i] = t.String()
	}
	return strings.Join(names, ", ")
}

// Pair returns the type of a tuple with two items.
func Pair(a, b Type) TupleType { return TupleType{Items: []Type{a, b}} }

// EqualTypes reports whether two types are the same.
func EqualTypes(a, b Type) bool {
	switch a := a.(type) {
	case Primitive:
		return a == b
	case TypeVar:
		return a == b
	case CollType:
		b, ok := b.(CollType)
		return ok && EqualTypes(a.Elem, b.Elem)
	case OptionType:
		b, ok := b.(OptionType)
		return ok && EqualTypes(a.Elem, b.Elem)
	case TupleType:
		b, ok := b.(TupleType)
		return ok && equalTypeLists(a.Items, b.Items)
	case FuncType:
		b, ok := b.(FuncType)
		if !ok || len(a.Params) != len(b.Params) {
			return false
		}
		for i := range a.Params {
			if a.Params[i] != b.Params[i] {
				return false
			}
		}
		return equalTypeLists(a.Args, b.Args) && EqualTypes(a.Result, b.Result)
	default:
		return false
	}
}

func equalTypeLists(a, b []Type) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !EqualTypes(a[i], b[i]) {
			return false
		}
	}
	return true
}

// checkType rejects a type that is nested too deeply or has too many parts. It must
// be called for every type that is built from others, in the order the reference
// node builds them, so that the parts are known to be within the limits.
func checkType(t Type) error {
	if depth := typeDepth(t); depth > maxConstructedTypeDepth {
		return fmt.Errorf("%w: type of depth %d", ErrDepth, depth)
	}
	if size := typeSize(t); size > maxTypeSize {
		return malformed("type with %d parts", size)
	}
	return nil
}

func checked(t Type, err error) (Type, error) {
	if err != nil {
		return nil, err
	}
	return t, checkType(t)
}

func typeParts(t Type) []Type {
	switch t := t.(type) {
	case CollType:
		return []Type{t.Elem}
	case OptionType:
		return []Type{t.Elem}
	case TupleType:
		return t.Items
	case FuncType:
		parts := append(slices.Clone(t.Args), t.Result)
		for _, p := range t.Params {
			parts = append(parts, p)
		}
		return parts
	default:
		return nil
	}
}

func isConstructed(t Type) bool {
	switch t.(type) {
	case CollType, OptionType, TupleType, FuncType:
		return true
	default:
		return false
	}
}

func typeDepth(t Type) int {
	if !isConstructed(t) {
		return 0
	}
	depth := 0
	for _, part := range typeParts(t) {
		depth = max(depth, typeDepth(part))
	}
	return 1 + depth
}

func typeSize(t Type) int {
	size := 1
	for _, part := range typeParts(t) {
		size += typeSize(part)
	}
	return size
}

// embeddable returns the code of a type that can be combined with a constructor.
func embeddable(t Type) (byte, bool) {
	p, ok := t.(Primitive)
	return byte(p), ok && p <= UnsignedBigInt
}

// Type reads a type.
func (r *Reader) Type() (Type, error) { return r.typeAt(0) }

func (r *Reader) typeAt(depth int) (Type, error) {
	if depth > MaxTypeDepth {
		return nil, fmt.Errorf("%w: type at depth %d", ErrDepth, depth)
	}
	c, err := r.Byte()
	if err != nil {
		return nil, err
	}
	if c == 0 {
		return nil, malformed("type code 0")
	}
	if c >= codeTuple {
		return r.typeWithCode(c, depth)
	}

	embedded := c % primitiveRange
	switch c - embedded {
	case 0:
		return r.embedded(embedded)
	case codeColl:
		elem, err := r.typeArg(embedded, depth)
		return checked(CollType{elem}, err)
	case codeNestedColl:
		elem, err := r.typeArg(embedded, depth)
		return checked(CollType{CollType{elem}}, err)
	case codeOption:
		elem, err := r.typeArg(embedded, depth)
		return checked(OptionType{elem}, err)
	case codeOptionColl:
		elem, err := r.typeArg(embedded, depth)
		return checked(OptionType{CollType{elem}}, err)
	case codePair1:
		if embedded == 0 {
			return r.tupleType(2, depth)
		}
		first, err := r.embedded(embedded)
		if err != nil {
			return nil, err
		}
		second, err := r.typeAt(depth + 1)
		return checked(Pair(first, second), err)
	case codePair2:
		if embedded == 0 {
			return r.tupleType(3, depth)
		}
		second, err := r.embedded(embedded)
		if err != nil {
			return nil, err
		}
		first, err := r.typeAt(depth + 1)
		return checked(Pair(first, second), err)
	default: // codePairSymmetric
		if embedded == 0 {
			return r.tupleType(4, depth)
		}
		item, err := r.embedded(embedded)
		return Pair(item, item), err
	}
}

func (r *Reader) typeWithCode(c byte, depth int) (Type, error) {
	switch {
	case c == codeTuple:
		n, err := r.Byte()
		if err != nil {
			return nil, err
		}
		return r.tupleType(int(n), depth)
	case c == codeTypeVar:
		return r.typeVar()
	case c <= lastTypeCode:
		return Primitive(c), nil
	case c == codeFunc && r.version.v3Tree():
		return r.funcType(depth)
	case r.version.v6Activated():
		return nil, ruleErrorf(ruleTypeV6, "type code %d", c)
	default:
		return nil, ruleErrorf(ruleType, "type code %d", c)
	}
}

func (r *Reader) embedded(code byte) (Type, error) {
	last := SigmaProp
	if r.version.v3Tree() {
		last = UnsignedBigInt
	}
	if code >= 1 && code <= byte(last) {
		return Primitive(code), nil
	}
	if r.version.v6Activated() {
		return nil, ruleErrorf(rulePrimitiveTypeV6, "primitive type code %d", code)
	}
	return nil, ruleErrorf(rulePrimitiveType, "primitive type code %d", code)
}

// typeArg returns the argument of a type constructor, which follows if it is not
// embedded.
func (r *Reader) typeArg(embedded byte, depth int) (Type, error) {
	if embedded == 0 {
		return r.typeAt(depth + 1)
	}
	return r.embedded(embedded)
}

func (r *Reader) tupleType(n, depth int) (Type, error) {
	items, err := r.types(n, depth)
	return checked(TupleType{Items: items}, err)
}

func (r *Reader) types(n, depth int) ([]Type, error) {
	types := make([]Type, n)
	for i := range types {
		var err error
		if types[i], err = r.typeAt(depth + 1); err != nil {
			return nil, err
		}
	}
	return types, nil
}

func (r *Reader) typeVar() (Type, error) {
	n, err := r.Byte()
	if err != nil {
		return nil, err
	}
	name, err := r.Bytes(int(n))
	return TypeVar{Name: decodeUTF8(name)}, err
}

func (r *Reader) funcType(depth int) (Type, error) {
	n, err := r.Byte()
	if err != nil {
		return nil, err
	}
	args, err := r.types(int(n), depth)
	if err != nil {
		return nil, err
	}
	result, err := r.typeAt(depth + 1)
	if err != nil {
		return nil, err
	}
	n, err = r.Byte()
	if err != nil {
		return nil, err
	}
	params := make([]TypeVar, n)
	for i := range params {
		t, err := r.typeAt(depth + 1)
		if err != nil {
			return nil, err
		}
		param, ok := t.(TypeVar)
		if !ok {
			return nil, malformed("type parameter %s is not a variable", t)
		}
		params[i] = param
	}
	return checked(FuncType{Args: args, Result: result, Params: params}, nil)
}

// Type writes a type.
func (w *Writer) Type(t Type) error {
	switch t := t.(type) {
	case Primitive:
		if t == noType {
			return malformed("no type")
		}
		w.Byte(byte(t))
		return nil
	case CollType:
		if c, ok := embeddable(t.Elem); ok {
			w.Byte(codeColl + c)
			return nil
		}
		if nested, ok := t.Elem.(CollType); ok {
			if c, ok := embeddable(nested.Elem); ok {
				w.Byte(codeNestedColl + c)
				return nil
			}
		}
		w.Byte(codeColl)
		return w.Type(t.Elem)
	case OptionType:
		if c, ok := embeddable(t.Elem); ok {
			w.Byte(codeOption + c)
			return nil
		}
		if coll, ok := t.Elem.(CollType); ok {
			if c, ok := embeddable(coll.Elem); ok {
				w.Byte(codeOptionColl + c)
				return nil
			}
		}
		w.Byte(codeOption)
		return w.Type(t.Elem)
	case TupleType:
		return w.tupleType(t)
	case FuncType:
		return w.funcType(t)
	case TypeVar:
		if len(t.Name) > math.MaxUint8 {
			return malformed("type variable name of %d bytes", len(t.Name))
		}
		w.Byte(codeTypeVar)
		w.count8(len(t.Name))
		w.Bytes([]byte(t.Name))
		return nil
	default:
		return malformed("unknown type %v", t)
	}
}

func (w *Writer) tupleType(t TupleType) error {
	switch n := len(t.Items); {
	case n < 2 || n > maxTupleTypeLength:
		return malformed("tuple type of %d items", n)
	case n == 2:
		first, second := t.Items[0], t.Items[1]
		if c, ok := embeddable(first); ok {
			if first == second {
				w.Byte(codePairSymmetric + c)
				return nil
			}
			w.Byte(codePair1 + c)
			return w.Type(second)
		}
		if c, ok := embeddable(second); ok {
			w.Byte(codePair2 + c)
			return w.Type(first)
		}
		w.Byte(codePair1)
	case n == 3:
		w.Byte(codeTriple)
	case n == 4:
		w.Byte(codeQuadruple)
	default:
		w.Byte(codeTuple)
		w.Byte(byte(n))
	}
	return w.types(t.Items)
}

func (w *Writer) types(types []Type) error {
	for _, t := range types {
		if err := w.Type(t); err != nil {
			return err
		}
	}
	return nil
}

func (w *Writer) funcType(t FuncType) error {
	if !w.version.v3Tree() {
		return malformed("function type before tree version 3")
	}
	if len(t.Args) > math.MaxUint8 || len(t.Params) > math.MaxUint8 {
		return malformed("function type with %d arguments and %d parameters", len(t.Args), len(t.Params))
	}
	w.Byte(codeFunc)
	w.count8(len(t.Args))
	if err := w.types(t.Args); err != nil {
		return err
	}
	if err := w.Type(t.Result); err != nil {
		return err
	}
	w.count8(len(t.Params))
	for _, p := range t.Params {
		if err := w.Type(p); err != nil {
			return err
		}
	}
	return nil
}
