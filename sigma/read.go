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
	"math"
)

// maxItems is the longest list of operands, parameters or constants that the
// reference node makes room for.
const maxItems = 100_000

// Expr reads an expression.
func (r *Reader) Expr() (Expr, error) {
	if err := r.descend(); err != nil {
		return nil, err
	}
	first, err := r.Peek()
	if err != nil {
		return nil, err
	}
	var e Expr
	if first <= maxConstantCode {
		e, err = r.Constant()
	} else {
		if _, err = r.Byte(); err != nil {
			return nil, err
		}
		e, err = r.operation(Opcode(first))
	}
	if err != nil {
		return nil, err
	}
	r.ascend()
	return e, nil
}

func (r *Reader) exprs(n int) ([]Expr, error) {
	exprs := make([]Expr, 0, min(n, initialCapacity))
	for range n {
		e, err := r.Expr()
		if err != nil {
			return nil, err
		}
		exprs = append(exprs, e)
	}
	return exprs, nil
}

// count reads the length of a list.
func (r *Reader) count() (int, error) {
	n, err := r.Uint31()
	if err != nil {
		return 0, err
	}
	if n > maxItems {
		return 0, malformed("list of %d items", n)
	}
	return int(n), nil
}

func (r *Reader) list() ([]Expr, error) {
	n, err := r.count()
	if err != nil {
		return nil, err
	}
	return r.exprs(n)
}

func (r *Reader) int8() (int8, error) {
	b, err := r.Byte()
	return int8(b), err //nolint:gosec // signed in the reference node
}

// identifier reads the identifier of a parameter or a reference, which wraps to a
// negative number above 31 bits.
func (r *Reader) identifier() (int32, error) {
	id, err := r.Uint32()
	return int32(id), err //nolint:gosec // wraps as in the reference node
}

func (r *Reader) operation(code Opcode) (Expr, error) {
	if op, ok := operations[code]; ok {
		return r.simpleOperation(code, op.arity)
	}
	switch code { //nolint:exhaustive // handled below or by the caller
	case True, False:
		return Constant{Boolean, code == True}, nil
	case ConstantPlaceholder:
		return r.placeholder()
	case ValUse:
		return r.reference()
	case TaggedVariable, GetVar, DeserializeContext:
		return r.contextVar(code)
	case Upcast, Downcast:
		return r.cast(code)
	case ConcreteCollection:
		return r.collection()
	case BooleanCollection:
		return r.booleanCollection()
	case TupleOp:
		n, err := r.int8()
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, malformed("tuple of %d items", n)
		}
		items, err := r.exprs(int(n))
		return &TupleOf{items}, err
	case SelectField:
		return r.field()
	case ByIndex:
		return r.byIndex()
	case ExtractRegisterAs:
		return r.register()
	case DeserializeRegisterOp:
		return r.deserializeRegister()
	case SigmaAnd, SigmaOr:
		items, err := r.list()
		return &Operation{Code: code, Operands: items, typ: SigmaProp}, err
	case ValDef, FunDef:
		return r.definition(code)
	case BlockValue:
		return r.block()
	case FuncValue:
		return r.function()
	case FuncApply:
		function, err := r.Expr()
		if err != nil {
			return nil, err
		}
		args, err := r.list()
		return &Application{function, args}, err
	case MethodCallOp, PropertyCallOp:
		return r.methodCall(code)
	default:
		return nil, ruleErrorf(ruleOpcode, "operation %d", code)
	}
}

func (r *Reader) simpleOperation(code Opcode, arity int) (Expr, error) {
	if code.isRelation() {
		if next, err := r.Peek(); err != nil || Opcode(next) == BooleanCollection {
			return r.packedRelation(code)
		}
	}
	operands, err := r.exprs(arity)
	if err != nil {
		return nil, err
	}
	if code.isRelation() && isConstantBooleans(operands[0]) {
		return nil, malformed("relation of constant booleans")
	}
	return r.newOperation(code, operands)
}

func (r *Reader) packedRelation(code Opcode) (Expr, error) {
	if _, err := r.Byte(); err != nil {
		return nil, err
	}
	packed, err := r.Peek()
	if err != nil {
		return nil, err
	}
	if packed > 3 {
		return nil, malformed("relation of more than two booleans")
	}
	bits, err := r.Bits(2)
	if err != nil {
		return nil, err
	}
	return r.newOperation(code, []Expr{Constant{Boolean, bits[0]}, Constant{Boolean, bits[1]}})
}

// isConstantBooleans reports whether an expression is a collection that is written
// as bits.
func isConstantBooleans(e Expr) bool {
	c, ok := e.(*Collection)
	if !ok || c.Elem != Boolean {
		return false
	}
	for _, item := range c.Items {
		if _, ok := item.(Constant); !ok {
			return false
		}
	}
	return true
}

func (r *Reader) placeholder() (Expr, error) {
	i, err := r.Uint31()
	if err != nil {
		return nil, err
	}
	if int(i) >= len(r.constants) {
		return nil, malformed("placeholder %d of %d constants", i, len(r.constants))
	}
	return &Placeholder{Index: i, Type: r.constants[i].Type}, nil
}

func (r *Reader) reference() (Expr, error) {
	id, err := r.identifier()
	if err != nil {
		return nil, err
	}
	t, ok := r.definitions[id]
	if !ok {
		return nil, malformed("reference to undefined value %d", id)
	}
	return &Reference{ID: id, Type: t}, nil
}

func (r *Reader) contextVar(code Opcode) (Expr, error) {
	v := &ContextVar{Code: code}
	var err error
	if code == DeserializeContext {
		if v.Type, err = r.Type(); err != nil {
			return nil, err
		}
		if v.ID, err = r.int8(); err != nil {
			return nil, err
		}
		r.deserializes = true
	} else {
		if v.ID, err = r.int8(); err != nil {
			return nil, err
		}
		if v.Type, err = r.Type(); err != nil {
			return nil, err
		}
	}
	switch code { //nolint:exhaustive // handled below or by the caller
	case GetVar:
		option := OptionType{v.Type}
		if err := checkType(option); err != nil {
			return nil, err
		}
		return v, checkType(FuncType{Args: []Type{ContextT, Byte}, Result: option})
	case DeserializeContext:
		return v, checkType(FuncType{Args: []Type{ContextT, Byte}, Result: v.Type})
	default:
		return v, nil
	}
}

func (r *Reader) cast(code Opcode) (Expr, error) {
	input, err := r.Expr()
	if err != nil {
		return nil, err
	}
	t, err := r.Type()
	if err != nil {
		return nil, err
	}
	to, ok := t.(Primitive)
	if from := input.resultType(); !ok || !isNumeric(to) || !isNumeric(from) {
		return nil, malformed("cast of %v to %s", from, t)
	}
	return &Cast{code, input, to}, nil
}

func (r *Reader) collection() (Expr, error) {
	n, err := r.Uint16()
	if err != nil {
		return nil, err
	}
	elem, err := r.Type()
	if err != nil {
		return nil, err
	}
	c := &Collection{Elem: elem, Items: make([]Expr, 0, min(int(n), initialCapacity))}
	for range n {
		item, err := r.Expr()
		if err != nil {
			return nil, err
		}
		if t := item.resultType(); !EqualTypes(t, elem) {
			return nil, malformed("item of type %v in a collection of %s", t, elem)
		}
		c.Items = append(c.Items, item)
	}
	return c, checkType(CollType{elem})
}

func (r *Reader) booleanCollection() (Expr, error) {
	n, err := r.Uint16()
	if err != nil {
		return nil, err
	}
	bits, err := r.Bits(int(n))
	if err != nil {
		return nil, err
	}
	c := &Collection{Elem: Boolean, Items: make([]Expr, len(bits))}
	for i, bit := range bits {
		c.Items[i] = Constant{Boolean, bit}
	}
	return c, nil
}

func (r *Reader) field() (Expr, error) {
	input, err := r.Expr()
	if err != nil {
		return nil, err
	}
	i, err := r.int8()
	if err != nil {
		return nil, err
	}
	tuple, ok := input.resultType().(TupleType)
	if !ok || i < 1 || int(i) > len(tuple.Items) {
		return nil, malformed("field %d of %v", i, input.resultType())
	}
	t := tuple.Items[i-1]
	return &Field{Input: input, Index: i, typ: t}, checkType(FuncType{Args: []Type{tuple}, Result: t})
}

func (r *Reader) byIndex() (Expr, error) {
	operands, err := r.exprs(2)
	if err != nil {
		return nil, err
	}
	if !r.version.v3Tree() {
		switch index := operands[1].resultType(); index {
		case Int:
		case Byte, Short:
			operands[1] = &Cast{Upcast, operands[1], Int}
		default:
			return nil, malformed("index of type %v", index)
		}
	}
	defined, err := r.Option()
	if err != nil {
		return nil, err
	}
	if defined {
		value, err := r.Expr()
		if err != nil {
			return nil, err
		}
		operands = append(operands, value)
	}
	t := itemType(operands[0].resultType())
	if t == nil {
		return nil, malformed("index into %v", operands[0].resultType())
	}
	return &Operation{Code: ByIndex, Operands: operands, typ: t}, nil
}

func (r *Reader) registerID() (int8, error) {
	id, err := r.int8()
	if err == nil && (id < 0 || id > maxRegister) {
		err = malformed("register %d", id)
	}
	return id, err
}

func (r *Reader) register() (Expr, error) {
	box, err := r.Expr()
	if err != nil {
		return nil, err
	}
	id, err := r.registerID()
	if err != nil {
		return nil, err
	}
	t, err := r.Type()
	if err != nil {
		return nil, err
	}
	option := OptionType{t}
	if err := checkType(option); err != nil {
		return nil, err
	}
	return &Register{box, id, t}, checkType(FuncType{Args: []Type{BoxT, Byte}, Result: option})
}

func (r *Reader) deserializeRegister() (Expr, error) {
	id, err := r.registerID()
	if err != nil {
		return nil, err
	}
	t, err := r.Type()
	if err != nil {
		return nil, err
	}
	d := &DeserializeRegister{ID: id, Type: t}
	defined, err := r.Option()
	if err != nil {
		return nil, err
	}
	if defined {
		if d.Default, err = r.Expr(); err != nil {
			return nil, err
		}
	}
	r.deserializes = true
	option := OptionType{t}
	if err := checkType(option); err != nil {
		return nil, err
	}
	return d, checkType(FuncType{Args: []Type{BoxT, Byte, option}, Result: t})
}

func (r *Reader) definition(code Opcode) (Expr, error) {
	id, err := r.Uint31()
	if err != nil {
		return nil, err
	}
	d := &Definition{ID: id}
	if code == FunDef {
		n, err := r.int8()
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, malformed("%d type parameters", n)
		}
		d.TypeParams = make([]TypeVar, n)
		for i := range d.TypeParams {
			t, err := r.Type()
			if err != nil {
				return nil, err
			}
			param, ok := t.(TypeVar)
			if !ok {
				return nil, malformed("type parameter %s is not a variable", t)
			}
			d.TypeParams[i] = param
		}
	}
	if d.Value, err = r.Expr(); err != nil {
		return nil, err
	}
	t := d.Value.resultType()
	if t == nil {
		return nil, malformed("definition %d without a type", id)
	}
	r.definitions[id] = t
	return d, nil
}

func (r *Reader) block() (Expr, error) {
	n, err := r.count()
	if err != nil {
		return nil, err
	}
	b := &Block{Definitions: make([]*Definition, 0, min(n, initialCapacity))}
	for i := range n {
		item, err := r.Expr()
		if err != nil {
			return nil, err
		}
		d, ok := item.(*Definition)
		if !ok {
			return nil, malformed("block item %d is not a definition", i)
		}
		b.Definitions = append(b.Definitions, d)
	}
	b.Result, err = r.Expr()
	return b, err
}

func (r *Reader) function() (Expr, error) {
	n, err := r.count()
	if err != nil {
		return nil, err
	}
	f := &Function{Params: make([]Param, 0, min(n, initialCapacity))}
	for range n {
		id, err := r.identifier()
		if err != nil {
			return nil, err
		}
		t, err := r.Type()
		if err != nil {
			return nil, err
		}
		r.definitions[id] = t
		f.Params = append(f.Params, Param{id, t})
	}
	f.Body, err = r.Expr()
	return f, err
}

func (r *Reader) methodCall(code Opcode) (Expr, error) {
	typeID, err := r.Byte()
	if err != nil {
		return nil, err
	}
	id, err := r.Byte()
	if err != nil {
		return nil, err
	}
	call := new(MethodCall)
	if call.Object, err = r.Expr(); err != nil {
		return nil, err
	}
	if code == MethodCallOp {
		if call.Args, err = r.list(); err != nil {
			return nil, err
		}
		if r.version.v3Tree() && len(call.Args) == 0 {
			return nil, malformed("method call without arguments")
		}
	}
	if call.Method, err = lookupMethod(r.version, typeID, id); err != nil {
		return nil, err
	}
	explicit := substitution{}
	for _, param := range call.Method.TypeArgs {
		t, err := r.Type()
		if err != nil {
			return nil, err
		}
		call.TypeArgs = append(call.TypeArgs, t)
		explicit[param] = t
	}
	signature, err := explicit.apply(call.Method.Signature)
	if err != nil {
		return nil, err
	}
	if code == MethodCallOp || len(explicit) == 0 {
		types, ok := resultTypes(append([]Expr{call.Object}, call.Args...))
		if !ok {
			return nil, malformed("call of %s without a type", call.Method.Name)
		}
		if inferred, ok := unifyAll(signature.(FuncType).Args, types, r.version); ok {
			if signature, err = inferred.apply(signature); err != nil {
				return nil, err
			}
		}
	}
	// The reference node substitutes the explicit types again here, which matters
	// if one of them contains a variable.
	call.typ, err = explicit.apply(signature.(FuncType).Result)
	return call, err
}

// ErgoTree is a script with its header.
type ErgoTree struct {
	Header    byte
	Constants []Constant
	// Root is nil if the script violates a rule that a soft fork can change. Such a
	// script is kept as Bytes, and its Header and Constants are empty.
	Root Expr
	// Violation is the reason why Root is nil.
	Violation error
	// Bytes holds the bytes that the script was read from. Writing the script does
	// not always restore them.
	Bytes []byte
	// Deserializes reports whether the script runs another from the context or a
	// register.
	Deserializes bool
}

const (
	treeVersionMask  = 0x07
	treeHasSize      = 0x08
	treeHasConstants = 0x10

	// maxObjectSize is the distance from the start of a script or a box at which
	// the last read may start.
	maxObjectSize = 4096
)

// Version returns the version in the header.
func (t *ErgoTree) Version() byte { return t.Header & treeVersionMask }

// ErgoTree reads a script, which must be a proposition.
func (r *Reader) ErgoTree() (*ErgoTree, error) { return r.ergoTree(checkRoot) }

// ErgoTreeOfAnyType reads a script that can have a result of any type.
func (r *Reader) ErgoTreeOfAnyType() (*ErgoTree, error) {
	return r.ergoTree(func(Expr) error { return nil })
}

func (r *Reader) ergoTree(checkRoot func(Expr) error) (*ErgoTree, error) {
	start, limit := r.Position(), r.Limit()
	defer r.SetLimit(limit)
	r.SetLimit(start + maxObjectSize)

	header, err := r.Byte()
	if err != nil {
		return nil, err
	}
	hasSize := header&treeHasSize != 0
	if header&treeVersionMask != 0 && !hasSize {
		return nil, ruleErrorf(ruleSizeBit, "header %#x without a size", header)
	}
	end := 0
	if hasSize {
		size, err := r.Uint32()
		if err != nil {
			return nil, err
		}
		if size > math.MaxInt32 || r.Position()+int(size) > math.MaxInt32 {
			return nil, malformed("script of %d bytes", size)
		}
		end = r.Position() + int(size)
		r.SetLimit(min(r.Limit(), end))
	}

	tree, err := r.treeBody(header, start, end, checkRoot)
	if err == nil {
		return tree, nil
	}
	rule, violated := violatedRule(err)
	if !violated {
		return nil, err
	}
	if !hasSize {
		// Not a RuleError, because an enclosing script must not be kept unparsed.
		return nil, malformed("script without a size violates rule %d: %v", rule, err)
	}
	if r.Position() > end {
		return nil, malformed("script exceeds its size: %v", err)
	}
	if err := r.Seek(start); err != nil {
		return nil, err
	}
	data, err2 := r.Bytes(end - start)
	return &ErgoTree{Violation: err, Bytes: data}, err2
}

// treeBody reads what follows the header and the size. An end of zero means that
// the script does not declare its size. On failure the constants and the flag of the
// reader keep the values of this script, as in the reference node.
func (r *Reader) treeBody(header byte, start, end int, checkRoot func(Expr) error) (*ErgoTree, error) {
	version := r.version
	defer func() { r.version = version }()
	r.version.Tree = header & treeVersionMask
	if version.Activated >= scriptV5 && r.version.Tree > version.Activated {
		return nil, malformed("script version %d before activation", r.version.Tree)
	}

	t := &ErgoTree{Header: header}
	if header&treeHasConstants != 0 {
		n, err := r.identifier() // a negative count means none
		if err != nil {
			return nil, err
		}
		if n > maxItems {
			return nil, malformed("%d constants", n)
		}
		for range n {
			c, err := r.Constant()
			if err != nil {
				return nil, err
			}
			t.Constants = append(t.Constants, c)
		}
	}
	constants, deserializes := r.constants, r.deserializes
	r.constants, r.deserializes = t.Constants, false
	var err error
	if t.Root, err = r.Expr(); err != nil {
		return nil, err
	}
	t.Deserializes = r.deserializes
	r.deserializes = deserializes
	if err := checkRoot(t.Root); err != nil {
		return nil, err
	}
	if end != 0 && r.Position() != end {
		return nil, malformed("script ends at %d instead of %d", r.Position(), end)
	}
	r.constants = constants
	t.Bytes, err = r.since(start)
	return t, err
}

func checkRoot(root Expr) error {
	switch t := root.resultType(); t {
	case SigmaProp:
		return nil
	case nil:
		return malformed("script without a type")
	default:
		return ruleErrorf(ruleRootIsSigmaProp, "script of type %s", t)
	}
}
