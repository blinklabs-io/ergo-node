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
	"encoding/binary"
	"errors"
	"math/big"

	"github.com/blinklabs-io/ergo-node/codec"
	"github.com/blinklabs-io/ergo-node/crypto"
)

// maxCallDepth bounds the nesting of expressions during evaluation. A function can
// call itself through its argument, and the reference node then runs out of stack.
const maxCallDepth = 10000

// ErrUnsupported reports an operation that the evaluator does not implement.
var ErrUnsupported = errors.New("unsupported operation")

// function is the value of a Function.
type function func(any) (any, error)

// evaluator runs one script.
type evaluator struct {
	meter
	context   *Context
	version   Version
	constants []Constant
	// inlineConstants charges for placeholders as if the script held the constants.
	inlineConstants bool
	depth           int
}

// Evaluate runs the script and returns its result and its cost in units of a tenth
// of a unit of block cost. The limit is in units of block cost. Activated is the
// script version that miners have activated. The context is required.
func (t *ErgoTree) Evaluate(c *Context, activated byte, limit int64) (any, int64, error) {
	if t.Root == nil {
		return nil, 0, malformed("script is not parsed: %v", t.Violation)
	}
	e := &evaluator{
		meter:           newMeter(limit),
		context:         c,
		version:         Version{Activated: activated, Tree: t.Version()},
		constants:       t.Constants,
		inlineConstants: t.Deserializes,
	}
	for _, v := range c.Extension {
		if v.ID < 0 {
			return nil, 0, malformed("context variable %d", v.ID)
		}
		if t := v.Value.resultType(); t == nil || !hasRuntimeType(t) {
			return nil, 0, malformed("context variable %d of type %v", v.ID, t)
		}
	}
	v, err := e.eval(t.Root, nil)
	if err != nil {
		return nil, 0, err
	}
	return v, e.total, nil
}

// evalAs evaluates an expression whose value must have a Go type.
func evalAs[T any](e *evaluator, expr Expr, env *environment) (T, error) {
	var zero T
	v, err := e.eval(expr, env)
	if err != nil {
		return zero, err
	}
	return as[T](v)
}

func as[T any](v any) (T, error) {
	r, ok := v.(T)
	if !ok {
		return r, malformed("value of type %T instead of %T", v, r)
	}
	return r, nil
}

func (e *evaluator) evalColl(expr Expr, env *environment) (Coll, error) {
	v, err := e.eval(expr, env)
	if err != nil {
		return Coll{}, err
	}
	c, ok := asColl(v)
	if !ok {
		return Coll{}, malformed("%T is not a collection", v)
	}
	return c, nil
}

func (e *evaluator) evalBytes(expr Expr, env *environment) ([]byte, error) {
	c, err := e.evalColl(expr, env)
	if err != nil {
		return nil, err
	}
	b, ok := c.Bytes()
	if !ok {
		return nil, malformed("collection of %s instead of bytes", c.Elem)
	}
	return b, nil
}

// evalTyped evaluates an expression and checks the value against its type.
func (e *evaluator) evalTyped(expr Expr, env *environment) (any, error) {
	v, err := e.eval(expr, env)
	if err != nil {
		return nil, err
	}
	return v, e.checkValue(v, expr.resultType())
}

// checkValue compares the outermost part of a type with a value.
func (e *evaluator) checkValue(v any, t Type) error {
	ok := false
	switch t := t.(type) {
	case Primitive:
		ok = t != StringT && (t != UnsignedBigInt || e.version.v3Tree()) && isPrimitive(v, t)
	case CollType:
		_, ok = asColl(v)
	case OptionType:
		_, ok = v.(Option)
	case TupleType:
		pair, isTuple := v.(Tuple)
		ok = len(t.Items) == 2 && isTuple && len(pair) == 2
	case FuncType:
		_, isFunction := v.(function)
		ok = len(t.Args) == 1 && isFunction
	}
	if !ok {
		return malformed("value of type %T instead of %v", v, t)
	}
	return nil
}

func (e *evaluator) eval(expr Expr, env *environment) (any, error) {
	if e.depth++; e.depth > maxCallDepth {
		return nil, ErrDepth
	}
	defer func() { e.depth-- }()

	switch x := expr.(type) {
	case Constant:
		return x.Value, e.add(costConstant)
	case *Placeholder:
		return e.placeholder(x)
	case *Reference:
		if err := e.add(costReference); err != nil {
			return nil, err
		}
		v, ok := env.get(x.ID)
		if !ok {
			return nil, malformed("undefined value %d", x.ID)
		}
		return v, e.checkValue(v, x.Type)
	case *Operation:
		return e.operation(x, env)
	case *Cast:
		return e.cast(x, env)
	case *Field:
		return e.field(x, env)
	case *Collection:
		return e.collection(x, env)
	case *TupleOf:
		return e.tuple(x, env)
	case *Block:
		return e.block(x, env)
	case *Function:
		return e.function(x, env)
	case *Application:
		return e.application(x, env)
	case *ContextVar:
		if x.Code != GetVar {
			break
		}
		if err := e.add(costGetVar); err != nil {
			return nil, err
		}
		return e.context.variable(x.ID, x.Type)
	case *Register:
		box, err := evalAs[*Box](e, x.Box, env)
		if err != nil {
			return nil, err
		}
		if err := e.add(costReadRegister); err != nil {
			return nil, err
		}
		if !hasRuntimeType(x.Type) {
			return nil, malformed("register of type %s", x.Type)
		}
		return box.register(x.ID, x.Type)
	case *MethodCall:
		return nil, ErrUnsupported
	}
	return nil, malformed("%T cannot be evaluated", expr)
}

func (e *evaluator) placeholder(p *Placeholder) (any, error) {
	if p.Index < 0 || int(p.Index) >= len(e.constants) {
		return nil, malformed("constant %d of %d", p.Index, len(e.constants))
	}
	v := e.constants[p.Index].Value
	if e.inlineConstants {
		return v, e.add(costConstant)
	}
	if err := e.add(costPlaceholder); err != nil {
		return nil, err
	}
	return v, e.checkValue(v, p.Type)
}

func (e *evaluator) field(f *Field, env *environment) (any, error) {
	pair, err := evalAs[Tuple](e, f.Input, env)
	if err != nil {
		return nil, err
	}
	if err := e.add(costField); err != nil {
		return nil, err
	}
	if len(pair) != 2 || f.Index != 1 && f.Index != 2 {
		return nil, malformed("field %d of %d", f.Index, len(pair))
	}
	return pair[f.Index-1], nil
}

func (e *evaluator) collection(c *Collection, env *environment) (any, error) {
	if err := e.add(costCollection); err != nil {
		return nil, err
	}
	items, err := e.evalItems(c.Items, env)
	if err != nil {
		return nil, err
	}
	if !hasRuntimeType(c.Elem) {
		return nil, malformed("collection of %s", c.Elem)
	}
	return NewColl(c.Elem, items)
}

func (e *evaluator) evalItems(exprs []Expr, env *environment) ([]any, error) {
	items := make([]any, len(exprs))
	for i, expr := range exprs {
		var err error
		if items[i], err = e.evalTyped(expr, env); err != nil {
			return nil, err
		}
	}
	return items, nil
}

func (e *evaluator) tuple(t *TupleOf, env *environment) (any, error) {
	if len(t.Items) != 2 {
		return nil, malformed("tuple of %d items", len(t.Items))
	}
	items, err := e.evalItems(t.Items, env)
	if err != nil {
		return nil, err
	}
	return Tuple(items), e.add(costTuple)
}

func (e *evaluator) block(b *Block, env *environment) (any, error) {
	if err := e.addItems(costBlock, len(b.Definitions)); err != nil {
		return nil, err
	}
	for _, d := range b.Definitions {
		v, err := e.evalTyped(d.Value, env)
		if err != nil {
			return nil, err
		}
		if err := e.add(costBind); err != nil {
			return nil, err
		}
		env = env.with(d.ID, v)
	}
	return e.evalTyped(b.Result, env)
}

func (e *evaluator) function(f *Function, env *environment) (any, error) {
	if err := e.add(costFunction); err != nil {
		return nil, err
	}
	if len(f.Params) != 1 {
		return nil, malformed("function of %d arguments", len(f.Params))
	}
	param := f.Params[0]
	return function(func(arg any) (any, error) {
		if err := e.checkValue(arg, param.Type); err != nil {
			return nil, err
		}
		if err := e.add(costBind); err != nil {
			return nil, err
		}
		return e.evalTyped(f.Body, env.with(param.ID, arg))
	}), nil
}

func (e *evaluator) application(a *Application, env *environment) (any, error) {
	if err := e.add(costApply); err != nil {
		return nil, err
	}
	if len(a.Args) != 1 {
		return nil, malformed("application to %d arguments", len(a.Args))
	}
	f, err := evalAs[function](e, a.Function, env)
	if err != nil {
		return nil, err
	}
	arg, err := e.eval(a.Args[0], env)
	if err != nil {
		return nil, err
	}
	return f(arg)
}

func (e *evaluator) operation(op *Operation, env *environment) (any, error) {
	switch op.Code { //nolint:exhaustive // the rest follows
	case Plus, Minus, Multiply, Division, Modulo, Min, Max:
		return e.arithmetic(op, env)
	case Negation:
		return e.negation(op, env)
	case Lt, Le, Gt, Ge:
		return e.comparison(op, env)
	case Eq, Neq:
		a, err := e.evalTyped(op.Operands[0], env)
		if err != nil {
			return nil, err
		}
		b, err := e.evalTyped(op.Operands[1], env)
		if err != nil {
			return nil, err
		}
		same, err := e.equal(a, b)
		return same == (op.Code == Eq), err
	case MapCollection, Filter, Exists, ForAll:
		return e.iterate(op, env)
	case Fold:
		return e.fold(op, env)
	case Append, Slice, SizeOf, ByIndex, AllOf, AnyOf, XorOf:
		return e.collectionOperation(op, env)
	case SigmaAnd, SigmaOr, AtLeast, SigmaPropBytes, BoolToSigmaProp, CreateProveDlog, CreateProveDHTuple:
		return e.propositionOperation(op, env)
	case If, LogicalNot, BinOr, BinAnd, BinXor, OptionGet, OptionGetOrElse, OptionIsDefined:
		return e.logic(op, env)
	case CalcBlake2b256, CalcSha256, Xor, LongToByteArray, ByteArrayToLong, ByteArrayToBigInt, DecodePoint:
		return e.byteOperation(op, env)
	case SubstConstants:
		return nil, ErrUnsupported
	}
	cost, ok := operationCosts[op.Code]
	if !ok {
		return nil, malformed("operation %d cannot be evaluated", op.Code)
	}
	if err := e.add(cost); err != nil {
		return nil, err
	}
	switch op.Code { //nolint:exhaustive // the others have no cost or are handled above
	case Exponentiate, MultiplyGroup:
		return e.groupOperation(op, env)
	case ExtractAmount, ExtractScriptBytes, ExtractBytes, ExtractBytesWithNoRef, ExtractID, ExtractCreationInfo:
		return e.boxField(op, env)
	default:
		return e.contextField(op.Code)
	}
}

// iterate evaluates operations that call a function for the items of a collection.
func (e *evaluator) iterate(op *Operation, env *environment) (any, error) {
	c, err := e.evalColl(op.Operands[0], env)
	if err != nil {
		return nil, err
	}
	f, err := evalAs[function](e, op.Operands[1], env)
	if err != nil {
		return nil, err
	}
	if err := e.addItems(operationItemCosts[op.Code], c.Len()); err != nil {
		return nil, err
	}
	if op.Code == MapCollection {
		return e.mapItems(c, f, op.typ)
	}
	var kept []any
	for i := range c.Len() {
		item := c.At(i)
		v, err := f(item)
		if err != nil {
			return nil, err
		}
		ok, err := as[bool](v)
		if err != nil {
			return nil, err
		}
		switch {
		case op.Code == Filter && ok:
			kept = append(kept, item)
		case op.Code == Exists && ok:
			return true, nil
		case op.Code == ForAll && !ok:
			return false, nil
		}
	}
	if op.Code == Filter {
		if c.untyped && !isArrayType(c.Elem) && !isPair(c.Elem) {
			c.items = kept
			return c, nil
		}
		filtered, err := NewColl(c.Elem, kept)
		filtered.strict = filtered.strict || c.strict
		return filtered, err
	}
	return op.Code == ForAll, nil
}

func (e *evaluator) mapItems(c Coll, f function, t Type) (any, error) {
	result, ok := t.(CollType)
	if !ok || !hasRuntimeType(result.Elem) {
		return nil, malformed("collection of %v", t)
	}
	items := make([]any, c.Len())
	for i := range items {
		var err error
		if items[i], err = f(c.At(i)); err != nil {
			return nil, err
		}
	}
	mapped, err := NewColl(result.Elem, items)
	if isPair(c.Elem) && c.strict {
		mapped = mapped.lenient()
	}
	return mapped, err
}

func (e *evaluator) fold(op *Operation, env *environment) (any, error) {
	c, err := e.evalColl(op.Operands[0], env)
	if err != nil {
		return nil, err
	}
	v, err := e.evalTyped(op.Operands[1], env)
	if err != nil {
		return nil, err
	}
	f, err := evalAs[function](e, op.Operands[2], env)
	if err != nil {
		return nil, err
	}
	if err := e.addItems(operationItemCosts[Fold], c.Len()); err != nil {
		return nil, err
	}
	for i := range c.Len() {
		if v, err = f(Tuple{v, c.At(i)}); err != nil {
			return nil, err
		}
	}
	return v, nil
}

func (e *evaluator) collectionOperation(op *Operation, env *environment) (any, error) {
	c, err := e.evalColl(op.Operands[0], env)
	if err != nil {
		return nil, err
	}
	switch op.Code { //nolint:exhaustive // the caller passes these only
	case SizeOf:
		return int32(c.Len()), e.add(operationCosts[SizeOf]) //nolint:gosec // below maxCollLength
	case ByIndex:
		return e.byIndex(op, c, env)
	case Append:
		other, err := e.evalColl(op.Operands[1], env)
		if err != nil {
			return nil, err
		}
		if err := e.addItems(operationItemCosts[Append], c.Len()+other.Len()); err != nil {
			return nil, err
		}
		return c.append(other, e.version.Activated < scriptV5)
	case Slice:
		from, err := evalAs[int32](e, op.Operands[1], env)
		if err != nil {
			return nil, err
		}
		until, err := evalAs[int32](e, op.Operands[2], env)
		if err != nil {
			return nil, err
		}
		n := int64(until) - int64(from)
		if n != int64(int32(n)) { //nolint:gosec // checks the range
			return nil, malformed("slice from %d until %d", from, until)
		}
		return c.slice(int(from), int(until)), e.addItems(operationItemCosts[Slice], int(max(n, 0)))
	}

	n, result, err := connectItems(op.Code, c, e.version.Activated < scriptV5)
	if err != nil {
		return nil, err
	}
	return result, e.addItems(operationItemCosts[op.Code], n)
}

// connectItems combines booleans. The cost of AllOf and AnyOf covers the items up to
// the one that decides the result, whose number it returns, and the items after it
// can be of any type.
func connectItems(code Opcode, c Coll, v4 bool) (n int, result bool, err error) {
	if v4 && code == XorOf && c.Elem != Boolean {
		return 0, false, malformed("exclusive or of %s", c.Elem)
	}
	result = code == AllOf
	trues := 0
	for i := range c.Len() {
		b, err := as[bool](c.At(i))
		if err != nil {
			return 0, false, err
		}
		if b {
			trues++
		}
		if code != XorOf && b != result {
			return i + 1, b, nil
		}
	}
	switch {
	case code != XorOf:
	case v4:
		// Version 4 only looked for two different values.
		result = trues > 0 && trues < c.Len()
	default:
		result = trues%2 == 1
	}
	return c.Len(), result, nil
}

func (e *evaluator) byIndex(op *Operation, c Coll, env *environment) (any, error) {
	i, err := evalAs[int32](e, op.Operands[1], env)
	if err != nil {
		return nil, err
	}
	if err := e.add(operationCosts[ByIndex]); err != nil {
		return nil, err
	}
	exists := i >= 0 && int(i) < c.Len()
	if len(op.Operands) > 2 && (!exists || !e.version.v3Tree()) {
		v, err := e.evalTyped(op.Operands[2], env)
		if err != nil {
			return nil, err
		}
		if c.strict && !fitsDefault(v, c.Elem) {
			return nil, wrongValue(c.Elem, v)
		}
		if !exists {
			return v, nil
		}
	}
	if !exists {
		return nil, malformed("item %d of %d", i, c.Len())
	}
	return c.At(int(i)), nil
}

// fitsDefault reports whether a strict collection accepts a default value.
func fitsDefault(v any, elem Type) bool {
	if isPair(elem) {
		pair, ok := v.(Tuple)
		return ok && len(pair) == 2
	}
	return storable(v, elem)
}

func (e *evaluator) propositionOperation(op *Operation, env *environment) (any, error) {
	switch op.Code { //nolint:exhaustive // the caller passes these only
	case SigmaAnd, SigmaOr:
		children := make([]Proposition, len(op.Operands))
		for i, operand := range op.Operands {
			var err error
			if children[i], err = evalAs[Proposition](e, operand, env); err != nil {
				return nil, err
			}
		}
		if err := e.addItems(operationItemCosts[op.Code], len(children)); err != nil {
			return nil, err
		}
		if op.Code == SigmaAnd {
			return allOf(children)
		}
		return anyOf(children)
	case AtLeast:
		bound, err := evalAs[int32](e, op.Operands[0], env)
		if err != nil {
			return nil, err
		}
		c, err := e.evalColl(op.Operands[1], env)
		if err != nil {
			return nil, err
		}
		if err := e.addItems(operationItemCosts[AtLeast], c.Len()); err != nil {
			return nil, err
		}
		if c.Elem != SigmaProp || c.untyped {
			return nil, malformed("threshold of %s", c.Elem)
		}
		children := make([]Proposition, c.Len())
		for i := range children {
			if children[i], err = as[Proposition](c.At(i)); err != nil {
				return nil, err
			}
		}
		return atLeast(int(bound), children)
	case SigmaPropBytes:
		p, err := evalAs[Proposition](e, op.Operands[0], env)
		if err != nil {
			return nil, err
		}
		if err := e.addItems(operationItemCosts[SigmaPropBytes], propositionSize(p)); err != nil {
			return nil, err
		}
		return propositionScript(p)
	}

	if err := e.add(operationCosts[op.Code]); err != nil {
		return nil, err
	}
	if op.Code == BoolToSigmaProp {
		v, err := e.eval(op.Operands[0], env)
		if err != nil {
			return nil, err
		}
		if p, ok := v.(Proposition); ok && e.version.Activated < scriptV5 {
			return p, nil
		}
		b, err := as[bool](v)
		return TrivialProp(b), err
	}
	var points [4]crypto.Point
	for i, operand := range op.Operands {
		var err error
		if points[i], err = evalAs[crypto.Point](e, operand, env); err != nil {
			return nil, err
		}
	}
	if op.Code == CreateProveDlog {
		return ProveDlog{points[0]}, nil
	}
	return ProveDHTuple{points[0], points[1], points[2], points[3]}, nil
}

// propositionScript returns the script that consists of a proposition.
func propositionScript(p Proposition) (any, error) {
	w := NewWriter(Version{})
	w.Byte(0)
	w.Byte(SigmaProp.code())
	if err := w.Proposition(p); err != nil {
		return nil, err
	}
	return ByteColl(w.Result()), nil
}

// logic evaluates operations on booleans and options. They evaluate some of their
// operands only if the result depends on them.
func (e *evaluator) logic(op *Operation, env *environment) (any, error) {
	if err := e.add(operationCosts[op.Code]); err != nil {
		return nil, err
	}
	switch op.Code { //nolint:exhaustive // the rest follows
	case OptionGet, OptionGetOrElse, OptionIsDefined:
		option, err := evalAs[Option](e, op.Operands[0], env)
		if err != nil {
			return nil, err
		}
		if op.Code == OptionIsDefined {
			return option.Defined, nil
		}
		if op.Code == OptionGetOrElse && (!option.Defined || !e.version.v3Tree()) {
			v, err := e.evalTyped(op.Operands[1], env)
			if err != nil || !option.Defined {
				return v, err
			}
		}
		if !option.Defined {
			return nil, malformed("value of an empty option")
		}
		return option.Value, nil
	}

	a, err := evalAs[bool](e, op.Operands[0], env)
	if err != nil {
		return nil, err
	}
	switch op.Code { //nolint:exhaustive // the rest follows
	case LogicalNot:
		return !a, nil
	case If:
		branch := op.Operands[2]
		if a {
			branch = op.Operands[1]
		}
		return e.evalTyped(branch, env)
	case BinOr:
		if a {
			return true, nil
		}
	case BinAnd:
		if !a {
			return false, nil
		}
	}
	b, err := evalAs[bool](e, op.Operands[1], env)
	if op.Code == BinXor {
		return a != b, err
	}
	return b, err
}

func (e *evaluator) byteOperation(op *Operation, env *environment) (any, error) {
	if op.Code == LongToByteArray {
		v, err := evalAs[int64](e, op.Operands[0], env)
		if err != nil {
			return nil, err
		}
		return ByteColl(binary.BigEndian.AppendUint64(nil, uint64(v))), e.add(operationCosts[op.Code]) //nolint:gosec // the same bits
	}
	if op.Code == Xor {
		return e.xor(op, env)
	}
	b, err := e.evalBytes(op.Operands[0], env)
	if err != nil {
		return nil, err
	}
	if cost, ok := operationCosts[op.Code]; ok {
		if err := e.add(cost); err != nil {
			return nil, err
		}
	}
	switch op.Code { //nolint:exhaustive // the caller passes these only
	case ByteArrayToLong:
		if len(b) < 8 {
			return nil, malformed("number of %d bytes", len(b))
		}
		return int64(binary.BigEndian.Uint64(b)), nil //nolint:gosec // the same bits
	case ByteArrayToBigInt:
		if len(b) == 0 || len(b) > maxBigIntSize {
			return nil, malformed("big integer of %d bytes", len(b))
		}
		return fromSignedBytes(b), nil
	case DecodePoint:
		return crypto.ReadPoint(codec.NewReader(b))
	}
	if err := e.addItems(operationItemCosts[op.Code], len(b)); err != nil {
		return nil, err
	}
	var digest crypto.Digest
	if op.Code == CalcSha256 {
		digest = crypto.SHA256(b)
	} else {
		digest = crypto.Blake2b256(b)
	}
	return ByteColl(digest[:]), nil
}

// xor combines as many bytes as both operands have. Items beyond those can be of any
// type.
func (e *evaluator) xor(op *Operation, env *environment) (any, error) {
	a, err := e.evalColl(op.Operands[0], env)
	if err != nil {
		return nil, err
	}
	b, err := e.evalColl(op.Operands[1], env)
	if err != nil {
		return nil, err
	}
	n := min(a.Len(), b.Len())
	if err := e.addItems(operationItemCosts[Xor], n); err != nil {
		return nil, err
	}
	if e.version.Activated < scriptV5 && n < a.Len() {
		return nil, malformed("%d and %d bytes combined", a.Len(), b.Len())
	}
	result := make([]byte, n)
	for i := range result {
		x, err := as[int8](a.At(i))
		if err != nil {
			return nil, err
		}
		y, err := as[int8](b.At(i))
		if err != nil {
			return nil, err
		}
		result[i] = byte(x ^ y) //nolint:gosec // the same bits
	}
	return ByteColl(result), nil
}

func (e *evaluator) groupOperation(op *Operation, env *environment) (any, error) {
	a, err := evalAs[crypto.Point](e, op.Operands[0], env)
	if err != nil {
		return nil, err
	}
	if op.Code == Exponentiate {
		n, err := evalAs[*big.Int](e, op.Operands[1], env)
		if err != nil {
			return nil, err
		}
		return a.Exponentiate(n), nil
	}
	b, err := evalAs[crypto.Point](e, op.Operands[1], env)
	if err != nil {
		return nil, err
	}
	return a.Multiply(b), nil
}

func (e *evaluator) boxField(op *Operation, env *environment) (any, error) {
	box, err := evalAs[*Box](e, op.Operands[0], env)
	if err != nil {
		return nil, err
	}
	if (op.Code == ExtractBytes || op.Code == ExtractID) && len(box.Bytes) == 0 {
		return nil, malformed("box without bytes")
	}
	switch op.Code { //nolint:exhaustive // the caller passes these only
	case ExtractAmount:
		return int64(box.Value), nil //nolint:gosec // signed in scripts
	case ExtractScriptBytes:
		return ByteColl(box.Tree.Bytes), nil
	case ExtractBytes:
		return ByteColl(box.Bytes), nil
	case ExtractID:
		return ByteColl(box.ID[:]), nil
	case ExtractCreationInfo:
		return box.creationInfo(), box.checkRegisters()
	default:
		w := NewWriter(e.version)
		err := w.BoxCandidate(&box.BoxCandidate, nil)
		return ByteColl(w.Result()), err
	}
}

func (e *evaluator) contextField(code Opcode) (any, error) {
	c := e.context
	switch code { //nolint:exhaustive // the rest follows
	case Height:
		return c.PreHeader.Height, nil
	case Inputs:
		return boxes(c.Inputs), nil
	case Outputs:
		return boxes(c.Outputs), nil
	case Self:
		if c.Self < 0 || c.Self >= len(c.Inputs) {
			return nil, malformed("input %d of %d", c.Self, len(c.Inputs))
		}
		return c.Inputs[c.Self], nil
	case LastBlockUtxoRootHash:
		return c.StateRoot, nil
	case MinerPubkey:
		key := c.PreHeader.MinerKey.Encode()
		return ByteColl(key[:]), nil
	case GroupGenerator:
		return crypto.Generator(), nil
	case ContextOp:
		return c, nil
	case GlobalOp:
		return globalObject{}, nil
	}
	return nil, malformed("operation %d cannot be evaluated", code)
}

func boxes(list []*Box) Coll {
	items := make([]any, len(list))
	for i, box := range list {
		items[i] = box
	}
	return Coll{Elem: BoxT, items: items}
}
