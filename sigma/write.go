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

import "math"

// Expr writes an expression.
func (w *Writer) Expr(e Expr) error {
	if cast, ok := e.(*Cast); ok && cast.Code == Upcast && !w.version.v3Tree() {
		if c, ok := cast.Input.(Constant); ok {
			return w.Constant(c)
		}
	}
	switch e := e.(type) {
	case Constant:
		return w.Constant(e)
	case *Placeholder:
		w.opcode(ConstantPlaceholder)
		return w.uint31(e.Index)
	case *Operation:
		return w.operation(e)
	case *Cast:
		w.opcode(e.Code)
		if err := w.Expr(e.Input); err != nil {
			return err
		}
		return w.Type(e.To)
	case *Field:
		w.opcode(SelectField)
		if err := w.Expr(e.Input); err != nil {
			return err
		}
		w.int8(e.Index)
		return nil
	case *Collection:
		return w.collection(e)
	case *TupleOf:
		if len(e.Items) > math.MaxUint8 {
			return malformed("tuple of %d items", len(e.Items))
		}
		w.opcode(TupleOp)
		w.count8(len(e.Items))
		return w.exprs(e.Items)
	case *Definition:
		return w.definition(e)
	case *Reference:
		w.opcode(ValUse)
		return w.uint31(e.ID)
	case *Block:
		w.opcode(BlockValue)
		w.count(len(e.Definitions))
		for _, d := range e.Definitions {
			if err := w.Expr(d); err != nil {
				return err
			}
		}
		return w.Expr(e.Result)
	case *Function:
		w.opcode(FuncValue)
		w.count(len(e.Params))
		for _, p := range e.Params {
			if err := w.uint31(p.ID); err != nil {
				return err
			}
			if err := w.Type(p.Type); err != nil {
				return err
			}
		}
		return w.Expr(e.Body)
	case *Application:
		w.opcode(FuncApply)
		if err := w.Expr(e.Function); err != nil {
			return err
		}
		return w.list(e.Args)
	case *MethodCall:
		return w.methodCall(e)
	case *ContextVar:
		w.opcode(e.Code)
		if e.Code == DeserializeContext {
			err := w.Type(e.Type)
			w.int8(e.ID)
			return err
		}
		w.int8(e.ID)
		return w.Type(e.Type)
	case *Register:
		w.opcode(ExtractRegisterAs)
		if err := w.Expr(e.Box); err != nil {
			return err
		}
		w.int8(e.ID)
		return w.Type(e.Type)
	case *DeserializeRegister:
		w.opcode(DeserializeRegisterOp)
		w.int8(e.ID)
		if err := w.Type(e.Type); err != nil {
			return err
		}
		return w.optional(e.Default)
	default:
		return malformed("unknown expression %T", e)
	}
}

func (w *Writer) opcode(code Opcode) { w.Byte(byte(code)) }

func (w *Writer) count(n int) { w.Uint64(uint64(n)) } //nolint:gosec // a length

// count8 writes a length that the caller has checked to fit a byte.
func (w *Writer) count8(n int) { w.Byte(byte(n)) } //nolint:gosec // checked by callers

func (w *Writer) int8(v int8) { w.Byte(byte(v)) } //nolint:gosec // the same bits

func (w *Writer) uint31(v int32) error {
	if v < 0 {
		return malformed("negative number %d", v)
	}
	w.Uint32(uint32(v))
	return nil
}

func (w *Writer) exprs(exprs []Expr) error {
	for _, e := range exprs {
		if err := w.Expr(e); err != nil {
			return err
		}
	}
	return nil
}

func (w *Writer) list(exprs []Expr) error {
	w.count(len(exprs))
	return w.exprs(exprs)
}

func (w *Writer) optional(e Expr) error {
	w.Option(e != nil)
	if e == nil {
		return nil
	}
	return w.Expr(e)
}

func (w *Writer) operation(e *Operation) error {
	w.opcode(e.Code)
	switch {
	case e.Code == SigmaAnd || e.Code == SigmaOr:
		return w.list(e.Operands)
	case e.Code == ByIndex && len(e.Operands) >= 2:
		if err := w.exprs(e.Operands[:2]); err != nil {
			return err
		}
		if len(e.Operands) == 2 {
			return w.optional(nil)
		}
		return w.optional(e.Operands[2])
	case len(e.Operands) != operations[e.Code].arity:
		return malformed("operation %d with %d operands", e.Code, len(e.Operands))
	case e.Code.isRelation():
		a, isConstantA := booleanConstant(e.Operands[0])
		b, isConstantB := booleanConstant(e.Operands[1])
		if isConstantA && isConstantB {
			w.opcode(BooleanCollection)
			w.Bits([]bool{a, b})
			return nil
		}
	}
	return w.exprs(e.Operands)
}

func booleanConstant(e Expr) (value, ok bool) {
	c, ok := e.(Constant)
	if !ok || c.Type != Boolean {
		return false, false
	}
	value, ok = c.Value.(bool)
	return value, ok
}

func (w *Writer) collection(c *Collection) error {
	if len(c.Items) > math.MaxUint16 {
		return malformed("collection of %d items", len(c.Items))
	}
	n := uint16(len(c.Items)) //nolint:gosec // checked above
	if !isConstantBooleans(c) {
		w.opcode(ConcreteCollection)
		w.Uint16(n)
		if err := w.Type(c.Elem); err != nil {
			return err
		}
		return w.exprs(c.Items)
	}
	w.opcode(BooleanCollection)
	w.Uint16(n)
	bits := make([]bool, n)
	for i, item := range c.Items {
		var ok bool
		if bits[i], ok = booleanConstant(item); !ok {
			return malformed("item %d of a collection of booleans", i)
		}
	}
	w.Bits(bits)
	return nil
}

func (w *Writer) definition(d *Definition) error {
	code := ValDef
	if len(d.TypeParams) > 0 {
		code = FunDef
	}
	w.opcode(code)
	if err := w.uint31(d.ID); err != nil {
		return err
	}
	if code == FunDef {
		if len(d.TypeParams) > math.MaxInt8 {
			return malformed("%d type parameters", len(d.TypeParams))
		}
		w.count8(len(d.TypeParams))
		for _, p := range d.TypeParams {
			if err := w.Type(p); err != nil {
				return err
			}
		}
	}
	return w.Expr(d.Value)
}

func (w *Writer) methodCall(c *MethodCall) error {
	code := MethodCallOp
	if len(c.Args) == 0 {
		code = PropertyCallOp
	}
	w.opcode(code)
	w.Byte(c.Method.Type)
	w.Byte(c.Method.ID)
	if err := w.Expr(c.Object); err != nil {
		return err
	}
	if code == MethodCallOp {
		if err := w.list(c.Args); err != nil {
			return err
		}
	}
	if len(c.TypeArgs) != len(c.Method.TypeArgs) {
		return malformed("call of %s with %d type arguments", c.Method.Name, len(c.TypeArgs))
	}
	return w.types(c.TypeArgs)
}

// ErgoTree writes a script.
func (w *Writer) ErgoTree(t *ErgoTree) error {
	if t.Root == nil {
		w.Bytes(t.Bytes)
		return nil
	}
	if t.Header&treeHasConstants == 0 && len(t.Constants) > 0 {
		return malformed("header %#x of a script with constants", t.Header)
	}
	if t.Version() != 0 && t.Header&treeHasSize == 0 {
		return malformed("header %#x without a size", t.Header)
	}
	body := NewWriter(Version{Activated: max(w.version.Activated, t.Version()), Tree: t.Version()})
	if t.Header&treeHasConstants != 0 {
		body.count(len(t.Constants))
		for _, c := range t.Constants {
			if err := body.Constant(c); err != nil {
				return err
			}
		}
	}
	if err := body.Expr(t.Root); err != nil {
		return err
	}
	w.Byte(t.Header)
	if t.Header&treeHasSize != 0 {
		w.count(body.Len())
	}
	w.Bytes(body.Result())
	return nil
}
