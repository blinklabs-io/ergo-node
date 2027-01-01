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
	"math/big"

	"github.com/blinklabs-io/ergo-node/crypto"
)

// maxBigIntSize is the length in bytes of the longest big integer.
const maxBigIntSize = 32

// maxPairDepth is the deepest nesting of pairs in the elements of a collection.
const maxPairDepth = 6

// Constant is a value with its type. The Go type of Value depends on Type:
//
//	Boolean                 bool
//	Byte, Short, Int, Long  int8, int16, int32, int64
//	BigInt                  *big.Int
//	UnsignedBigInt          Unsigned
//	GroupElement            crypto.Point
//	SigmaProp               Proposition
//	AvlTree                 AvlTreeData
//	HeaderT                 *Header
//	BoxT                    *Box
//	StringT                 string
//	Unit                    UnitValue
//	CollType                Coll
//	OptionType              Option
//	TupleType               Tuple
type Constant struct {
	Type  Type
	Value any
}

// Unsigned is the value of an UnsignedBigInt.
type Unsigned struct{ *big.Int }

// UnitValue is the only value of type Unit.
type UnitValue struct{}

// Tuple is the value of a TupleType.
type Tuple []any

// Option is the value of an OptionType. Value is nil unless Defined is set.
type Option struct {
	Defined bool
	Value   any
}

// AvlTreeData describes an authenticated tree without its contents.
type AvlTreeData struct {
	// Digest is the root hash followed by the height of the tree.
	Digest        [crypto.DigestSize + 1]byte
	InsertAllowed bool
	UpdateAllowed bool
	RemoveAllowed bool
	// KeyLength and ValueLength wrap to negative numbers above 31 bits, and such a
	// tree cannot be written.
	KeyLength int32
	// ValueLength is nil when values differ in length.
	ValueLength *int32
}

// Constant reads a type and a value of that type.
func (r *Reader) Constant() (Constant, error) {
	t, err := r.Type()
	if err != nil {
		return Constant{}, err
	}
	v, err := r.Data(t)
	return Constant{Type: t, Value: v}, err
}

// Data reads a value of a type.
func (r *Reader) Data(t Type) (any, error) {
	if err := r.descend(); err != nil {
		return nil, err
	}
	v, err := r.data(t)
	if err != nil {
		return nil, err
	}
	r.ascend()
	return v, nil
}

func (r *Reader) data(t Type) (any, error) {
	switch t := t.(type) {
	case Primitive:
		return r.primitive(t)
	case CollType:
		n, err := r.Uint16()
		if err != nil {
			return nil, err
		}
		return r.coll(int(n), t.Elem)
	case TupleType:
		items := make(Tuple, len(t.Items))
		for i, item := range t.Items {
			v, err := r.Data(item)
			if err != nil {
				return nil, err
			}
			items[i] = v
		}
		return items, nil
	case OptionType:
		if !r.version.v3Tree() {
			break
		}
		defined, err := r.Option()
		if err != nil || !defined {
			return Option{}, err
		}
		v, err := r.Data(t.Elem)
		return Option{Defined: true, Value: v}, err
	}
	return nil, notSerializable(t)
}

func (r *Reader) primitive(t Primitive) (any, error) {
	switch t { //nolint:exhaustive // handled below or by the caller
	case Unit:
		return UnitValue{}, nil
	case Boolean:
		b, err := r.Byte()
		return b != 0, err
	case Byte:
		b, err := r.Byte()
		return int8(b), err //nolint:gosec // reinterpreted as signed
	case Short:
		return r.Int16()
	case Int:
		return r.Int32()
	case Long:
		return r.Int64()
	case StringT:
		n, err := r.Uint31()
		if err != nil {
			return nil, err
		}
		b, err := r.Bytes(int(n))
		return decodeUTF8(b), err
	case BigInt:
		b, err := r.bigIntBytes()
		if err != nil {
			return nil, err
		}
		if len(b) == 0 {
			return nil, malformed("big integer without bytes")
		}
		return fromSignedBytes(b), nil
	case UnsignedBigInt:
		if !r.version.v3Tree() {
			break
		}
		b, err := r.bigIntBytes()
		return Unsigned{new(big.Int).SetBytes(b)}, err
	case GroupElement:
		return crypto.ReadPoint(r.Reader)
	case SigmaProp:
		return r.Proposition()
	case AvlTree:
		return r.avlTree()
	case HeaderT:
		if r.version.v3Tree() {
			return r.Header()
		}
	case BoxT:
		return r.Box()
	case Any, ContextT, PreHeader, Global:
	}
	return nil, notSerializable(t)
}

func notSerializable(t Type) error {
	if c := t.code(); c == codeOption || c > lastDataTypeCode {
		return ruleErrorf(ruleSerializableType, "value of type %s", t)
	}
	return malformed("value of type %s", t)
}

func (r *Reader) bigIntBytes() ([]byte, error) {
	n, err := r.Uint16()
	if err != nil {
		return nil, err
	}
	if n > maxBigIntSize {
		return nil, malformed("big integer of %d bytes", n)
	}
	return r.Bytes(int(n))
}

func (r *Reader) avlTree() (AvlTreeData, error) {
	var t AvlTreeData
	if err := r.fill(t.Digest[:]); err != nil {
		return t, err
	}
	flags, err := r.Byte()
	if err != nil {
		return t, err
	}
	t.InsertAllowed = flags&1 != 0
	t.UpdateAllowed = flags&2 != 0
	t.RemoveAllowed = flags&4 != 0
	n, err := r.Uint32()
	if err != nil {
		return t, err
	}
	t.KeyLength = int32(n) //nolint:gosec // wraps as in the reference node
	defined, err := r.Option()
	if err != nil || !defined {
		return t, err
	}
	n, err = r.Uint32()
	valueLength := int32(n) //nolint:gosec // wraps as in the reference node
	t.ValueLength = &valueLength
	return t, err
}

// zeroWidth reports whether values of a type take no bytes.
func zeroWidth(t Type) bool {
	switch t := t.(type) {
	case CollType:
		return zeroWidth(t.Elem)
	case TupleType:
		for _, item := range t.Items {
			if !zeroWidth(item) {
				return false
			}
		}
		return true
	default:
		return t == Unit
	}
}

// hasRuntimeType reports whether the reference node can represent values of a type
// in a collection. It rejects other element types even when the collection is
// empty.
func hasRuntimeType(t Type) bool {
	switch t := t.(type) {
	case Primitive:
		return true
	case CollType:
		return hasRuntimeType(t.Elem)
	case OptionType:
		return hasRuntimeType(t.Elem)
	case TupleType:
		for _, item := range t.Items {
			if !hasRuntimeType(item) {
				return false
			}
		}
		return true
	case FuncType:
		return len(t.Args) == 1 && len(t.Params) == 0 && hasRuntimeType(t.Args[0]) && hasRuntimeType(t.Result)
	default:
		return false
	}
}

func (r *Reader) coll(n int, elem Type) (any, error) {
	if zeroWidth(elem) {
		return nil, ruleErrorf(ruleZeroWidthElements, "collection of %s", elem)
	}
	switch elem {
	case Boolean:
		bits, err := r.Bits(n)
		return Coll{Elem: Boolean, strict: true, bits: bits}, err
	case Byte:
		b, err := r.Bytes(n)
		return ByteColl(b), err
	}
	itemType := elem
	if tuple, ok := elem.(TupleType); ok && len(tuple.Items) != 2 {
		// Tuples that are not pairs become collections of any type, whatever they hold.
		itemType = CollType{Any}
	} else if !hasRuntimeType(elem) {
		return nil, malformed("collection of %s", elem)
	}
	items := make([]any, 0, min(n, initialCapacity))
	for range n {
		v, err := r.Data(elem)
		if err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	if pairDepth(elem) > maxPairDepth {
		return nil, fmt.Errorf("%w: collection of %s", ErrDepth, elem)
	}
	return Coll{Elem: itemType, strict: isPair(elem), items: items}, nil
}

// pairDepth returns how deeply pairs are nested in a type. The reference node
// stores a collection of pairs as a pair of collections, whose depth it limits.
func pairDepth(t Type) int {
	pair, ok := t.(TupleType)
	if !ok || len(pair.Items) != 2 {
		return 0
	}
	return 1 + max(pairDepth(pair.Items[0]), pairDepth(pair.Items[1]))
}

// Constant writes a type and a value.
func (w *Writer) Constant(c Constant) error {
	if err := w.Type(c.Type); err != nil {
		return err
	}
	return w.Data(c.Type, c.Value)
}

// Data writes a value of a type.
func (w *Writer) Data(t Type, v any) error {
	switch t := t.(type) {
	case Primitive:
		return w.primitive(t, v)
	case CollType:
		return w.coll(t.Elem, v)
	case TupleType:
		items, ok := v.(Tuple)
		if !ok || len(items) != len(t.Items) {
			return wrongValue(t, v)
		}
		for i, item := range items {
			if err := w.Data(t.Items[i], item); err != nil {
				return err
			}
		}
		return nil
	case OptionType:
		if !w.version.v3Tree() {
			break
		}
		option, ok := v.(Option)
		if !ok {
			return wrongValue(t, v)
		}
		w.Option(option.Defined)
		if !option.Defined {
			return nil
		}
		return w.Data(t.Elem, option.Value)
	}
	return notSerializable(t)
}

func wrongValue(t Type, v any) error { return malformed("%T as a value of type %s", v, t) }

func (w *Writer) primitive(t Primitive, value any) error {
	switch v := value.(type) {
	case UnitValue:
		if t == Unit {
			return nil
		}
	case bool:
		if t == Boolean {
			w.Option(v) // one byte that is 0 or 1
			return nil
		}
	case int8:
		if t == Byte {
			w.int8(v)
			return nil
		}
	case int16:
		if t == Short {
			w.Int16(v)
			return nil
		}
	case int32:
		if t == Int {
			w.Int32(v)
			return nil
		}
	case int64:
		if t == Long {
			w.Int64(v)
			return nil
		}
	case string:
		if t == StringT && len(v) <= math.MaxInt32 {
			w.count(len(v))
			w.Bytes([]byte(v))
			return nil
		}
	case *big.Int:
		if t == BigInt && fitsBigInt(v) {
			w.shortBytes(signedBytes(v))
			return nil
		}
	case Unsigned:
		if t == UnsignedBigInt && w.version.v3Tree() && fitsUnsigned(v.Int) {
			w.shortBytes(v.Bytes())
			return nil
		}
	case crypto.Point:
		if t == GroupElement {
			w.point(v)
			return nil
		}
	case Proposition:
		if t == SigmaProp {
			return w.Proposition(v)
		}
	case AvlTreeData:
		if t == AvlTree {
			return w.avlTree(v)
		}
	case *Header:
		if t == HeaderT && w.version.v3Tree() {
			return w.Header(v)
		}
	case *Box:
		if t == BoxT {
			return w.Box(v)
		}
	}
	return wrongValue(t, value)
}

// shortBytes writes the bytes of a big integer after their number.
func (w *Writer) shortBytes(b []byte) {
	w.Uint16(uint16(len(b))) //nolint:gosec // at most 32
	w.Bytes(b)
}

func (w *Writer) avlTree(t AvlTreeData) error {
	if t.KeyLength < 0 || t.ValueLength != nil && *t.ValueLength < 0 {
		return malformed("negative length in tree")
	}
	w.Bytes(t.Digest[:])
	var flags byte
	if t.InsertAllowed {
		flags |= 1
	}
	if t.UpdateAllowed {
		flags |= 2
	}
	if t.RemoveAllowed {
		flags |= 4
	}
	w.Byte(flags)
	w.Uint32(uint32(t.KeyLength))
	w.Option(t.ValueLength != nil)
	if t.ValueLength != nil {
		w.Uint32(uint32(*t.ValueLength)) //nolint:gosec // checked above
	}
	return nil
}

func (w *Writer) coll(elem Type, value any) error {
	if zeroWidth(elem) {
		return malformed("collection of %s", elem)
	}
	c, ok := value.(Coll)
	if !ok {
		return wrongValue(CollType{elem}, value)
	}
	n := c.Len()
	if n > math.MaxUint16 {
		return malformed("collection of %d items", n)
	}
	w.Uint16(uint16(n)) //nolint:gosec // checked above
	switch {
	case elem == Boolean && c.Elem == Boolean:
		w.Bits(c.bits)
	case elem == Byte && c.Elem == Byte:
		w.Bytes(c.bytes)
	default:
		for i := range n {
			if err := w.Data(elem, c.At(i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// fitsUnsigned reports whether v fits in 256 bits without a sign.
func fitsUnsigned(v *big.Int) bool { return v.Sign() >= 0 && v.BitLen() <= 8*maxBigIntSize }

// fitsBigInt reports whether v fits in 256 bits with a sign.
func fitsBigInt(v *big.Int) bool {
	if v.Sign() < 0 {
		v = new(big.Int).Not(v)
	}
	return v.BitLen() < 8*maxBigIntSize
}

// fromSignedBytes returns the number with a two's complement form of at least one byte.
func fromSignedBytes(b []byte) *big.Int {
	v := new(big.Int).SetBytes(b)
	if b[0]&0x80 != 0 {
		v.Sub(v, new(big.Int).Lsh(big.NewInt(1), uint(8*len(b))))
	}
	return v
}

// signedBytes returns the shortest two's complement form, which has at least one
// byte.
func signedBytes(v *big.Int) []byte {
	magnitude := v
	if v.Sign() < 0 {
		magnitude = new(big.Int).Not(v)
	}
	b := make([]byte, magnitude.BitLen()/8+1)
	magnitude.FillBytes(b)
	if v.Sign() < 0 {
		for i := range b {
			b[i] = ^b[i]
		}
	}
	return b
}
