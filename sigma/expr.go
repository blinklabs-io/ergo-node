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

// Expr is a node of a script's syntax tree. It is one of the pointer types in this
// file or a Constant.
type Expr interface {
	// resultType returns nil if the operands do not have the types that the
	// operation needs, or if the type is beyond a limit. A script may contain such a node as long as reading the
	// script never depends on its type, which is what the reference node allows.
	resultType() Type
}

// noType is the type of an application of something that is not a function.
const noType Primitive = 0

// Placeholder stands for a constant that is stored before the root of the script.
type Placeholder struct {
	Index int32
	Type  Type
}

// Operation is an operation whose operands are all expressions. ByIndex has a
// third operand if it has a default. SigmaAnd and SigmaOr take any number.
type Operation struct {
	Code     Opcode
	Operands []Expr
	typ      Type
}

// Cast converts a number to a wider or narrower type. Its code is Upcast or
// Downcast.
type Cast struct {
	Code  Opcode
	Input Expr
	To    Primitive
}

// Field selects an item of a tuple. The index of the first item is one.
type Field struct {
	Input Expr
	Index int8
	typ   Type
}

// Collection builds a collection.
type Collection struct {
	Elem  Type
	Items []Expr
}

// TupleOf builds a tuple.
type TupleOf struct{ Items []Expr }

// Definition names a value inside a Block. TypeParams is not empty for the
// definition of a generic function.
type Definition struct {
	ID         int32
	TypeParams []TypeVar
	Value      Expr
}

// Reference is the value of a Definition or a Param.
type Reference struct {
	ID   int32
	Type Type
}

// Block evaluates to Result, which can refer to the definitions.
type Block struct {
	Definitions []*Definition
	Result      Expr
}

// Param is a parameter of a Function.
type Param struct {
	ID   int32
	Type Type
}

// Function is an anonymous function.
type Function struct {
	Params []Param
	Body   Expr
}

// Application applies a function or an indexed collection.
type Application struct {
	Function Expr
	Args     []Expr
}

// MethodCall calls a method of an object. TypeArgs holds the types that the
// method takes explicitly.
type MethodCall struct {
	Method   *Method
	Object   Expr
	Args     []Expr
	TypeArgs []Type
	typ      Type
}

// ContextVar reads a variable of the context extension. Its code is GetVar,
// TaggedVariable or DeserializeContext.
type ContextVar struct {
	Code Opcode
	ID   int8
	// Type is the type of the variable. The result of GetVar is optional.
	Type Type
}

// Register reads a register of a box.
type Register struct {
	Box  Expr
	ID   int8
	Type Type
}

// DeserializeRegister runs the script in a register of the box being spent.
// Default is nil if there is none.
type DeserializeRegister struct {
	ID      int8
	Type    Type
	Default Expr
}

func (c Constant) resultType() Type { return c.Type }

func (e *Placeholder) resultType() Type { return e.Type }

func (e *Operation) resultType() Type { return e.typ }

func (e *Cast) resultType() Type { return e.To }

func (e *Field) resultType() Type { return e.typ }

func (e *Collection) resultType() Type { return CollType{e.Elem} }

func (e *TupleOf) resultType() Type {
	types, ok := resultTypes(e.Items)
	if !ok {
		return nil
	}
	return withinLimits(TupleType{types})
}

func (e *Definition) resultType() Type { return e.Value.resultType() }

func (e *Reference) resultType() Type { return e.Type }

func (e *Block) resultType() Type { return e.Result.resultType() }

func (e *Function) resultType() Type {
	result := e.Body.resultType()
	if result == nil {
		return nil
	}
	args := make([]Type, len(e.Params))
	for i, param := range e.Params {
		args[i] = param.Type
	}
	return withinLimits(FuncType{Args: args, Result: result})
}

func withinLimits(t Type) Type {
	if checkType(t) != nil {
		return nil
	}
	return t
}

func (e *Application) resultType() Type {
	switch t := e.Function.resultType().(type) {
	case nil:
		return nil
	case FuncType:
		return t.Result
	case CollType:
		return t.Elem
	default:
		return noType
	}
}

func (e *MethodCall) resultType() Type { return e.typ }

func (e *ContextVar) resultType() Type {
	if e.Code == GetVar {
		return OptionType{e.Type}
	}
	return e.Type
}

func (e *Register) resultType() Type { return OptionType{e.Type} }

func (e *DeserializeRegister) resultType() Type { return e.Type }

// resultTypes returns the types of expressions unless one has none.
func resultTypes(exprs []Expr) ([]Type, bool) {
	types := make([]Type, len(exprs))
	for i, e := range exprs {
		if types[i] = e.resultType(); types[i] == nil {
			return nil, false
		}
	}
	return types, true
}

func isNumeric(t Type) bool {
	p, ok := t.(Primitive)
	return ok && (p >= Byte && p <= BigInt || p == UnsignedBigInt)
}

// itemType returns the type of the items of a collection. A tuple counts as a
// collection of any type.
func itemType(t Type) Type {
	switch t := t.(type) {
	case CollType:
		return t.Elem
	case TupleType:
		return Any
	default:
		return nil
	}
}
