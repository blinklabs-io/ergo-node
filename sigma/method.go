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

import "slices"

// Method is a method that a script can call.
type Method struct {
	// Type is the code of the type that has the method.
	Type byte
	ID   byte
	Name string
	// Signature takes the object as its first argument.
	Signature FuncType
	// TypeArgs holds the type parameters that a call states explicitly.
	TypeArgs []TypeVar
	// minTree is the first version of a script that can call the method.
	minTree byte
}

type methodKey struct{ typeID, id byte }

// typesWithMethods maps the codes of the types that calls can name to the first
// script version that knows the type. Some of them have no methods.
var typesWithMethods = map[byte]byte{
	byte(Boolean): 0, byte(Byte): 0, byte(Short): 0, byte(Int): 0, byte(Long): 0,
	byte(BigInt): 0, byte(GroupElement): 0, byte(SigmaProp): 0,
	byte(UnsignedBigInt): scriptV6, codeColl: 0, codeOption: 0, codeTuple: 0,
	byte(Any): 0, byte(Unit): 0, byte(BoxT): 0, byte(AvlTree): 0, byte(ContextT): 0,
	byte(StringT): 0, byte(HeaderT): 0, byte(PreHeader): 0, byte(Global): 0,
}

var (
	typeT  = TypeVar{"T"}
	typeR  = TypeVar{"R"}
	typeIV = TypeVar{"IV"}
	typeOV = TypeVar{"OV"}
)

func funcOf(result Type, args ...Type) FuncType { return FuncType{Args: args, Result: result} }

// generic adds type parameters to the signature of a method.
func (m Method) generic(params ...TypeVar) Method {
	m.Signature.Params = params
	return m
}

// explicit makes calls state the type parameter.
func (m Method) explicit() Method {
	m.TypeArgs = m.Signature.Params
	return m
}

var methods = buildMethods()

func buildMethods() map[methodKey]*Method {
	table := map[methodKey]*Method{}
	var object Type
	var minTree byte
	method := func(id byte, name string, result Type, args ...Type) Method {
		return Method{
			Type: object.code(), ID: id, Name: name, minTree: minTree,
			Signature: funcOf(result, append([]Type{object}, args...)...),
		}
	}
	add := func(list ...Method) {
		for _, m := range list {
			table[methodKey{m.Type, m.ID}] = &m
		}
	}

	// The methods of numbers have identifiers in every version, but calls find them
	// only in scripts of version 3.
	minTree = scriptV6
	for _, t := range []Primitive{Byte, Short, Int, Long, BigInt, UnsignedBigInt} {
		object = t
		add(
			method(1, "toByte", Byte),
			method(2, "toShort", Short),
			method(3, "toInt", Int),
			method(4, "toLong", Long),
			method(5, "toBigInt", BigInt),
			method(6, "toBytes", byteColl),
			method(7, "toBits", CollType{Boolean}),
			method(8, "bitwiseInverse", t),
			method(9, "bitwiseOr", t, t),
			method(10, "bitwiseAnd", t, t),
			method(11, "bitwiseXor", t, t),
			method(12, "shiftLeft", t, Int),
			method(13, "shiftRight", t, Int),
		)
	}
	object = BigInt
	add(
		method(14, "toUnsigned", UnsignedBigInt),
		method(15, "toUnsignedMod", UnsignedBigInt, UnsignedBigInt),
	)
	object = UnsignedBigInt
	add(
		method(14, "modInverse", UnsignedBigInt, UnsignedBigInt),
		method(15, "plusMod", UnsignedBigInt, UnsignedBigInt, UnsignedBigInt),
		method(16, "subtractMod", UnsignedBigInt, UnsignedBigInt, UnsignedBigInt),
		method(17, "multiplyMod", UnsignedBigInt, UnsignedBigInt, UnsignedBigInt),
		method(18, "mod", UnsignedBigInt, UnsignedBigInt),
		method(19, "toSigned", BigInt),
	)

	object = GroupElement
	minTree = 0
	add(
		method(2, "getEncoded", byteColl),
		method(3, "exp", GroupElement, BigInt),
		method(4, "multiply", GroupElement, GroupElement),
		method(5, "negate", GroupElement),
	)
	minTree = scriptV6
	add(
		method(6, "expUnsigned", GroupElement, UnsignedBigInt),
	)

	object = SigmaProp
	minTree = 0
	add(
		method(1, "propBytes", byteColl),
		method(2, "isProven", Boolean),
	)

	object = CollType{typeIV}
	add(
		method(1, "size", Int),
		method(2, "getOrElse", typeIV, Int, typeIV).generic(typeIV),
		method(3, "map", CollType{typeOV}, funcOf(typeOV, typeIV)).generic(typeIV, typeOV),
		method(4, "exists", Boolean, funcOf(Boolean, typeIV)).generic(typeIV),
		method(5, "fold", typeOV, typeOV, funcOf(typeOV, typeOV, typeIV)).generic(typeIV, typeOV),
		method(6, "forall", Boolean, funcOf(Boolean, typeIV)).generic(typeIV),
		method(7, "slice", CollType{typeIV}, Int, Int).generic(typeIV),
		method(8, "filter", CollType{typeIV}, funcOf(Boolean, typeIV)).generic(typeIV),
		method(9, "append", CollType{typeIV}, CollType{typeIV}).generic(typeIV),
		method(10, "apply", typeIV, Int).generic(typeIV),
		method(14, "indices", CollType{Int}),
		method(15, "flatMap", CollType{typeOV}, funcOf(CollType{typeOV}, typeIV)).generic(typeIV, typeOV),
		method(19, "patch", CollType{typeIV}, Int, CollType{typeIV}, Int).generic(typeIV),
		method(20, "updated", CollType{typeIV}, Int, typeIV).generic(typeIV),
		method(21, "updateMany", CollType{typeIV}, CollType{Int}, CollType{typeIV}).generic(typeIV),
		method(26, "indexOf", Int, typeIV, Int).generic(typeIV),
		method(29, "zip", CollType{Pair(typeIV, typeOV)}, CollType{typeOV}).generic(typeIV, typeOV),
	)
	minTree = scriptV6
	add(
		method(30, "reverse", CollType{typeIV}).generic(typeIV),
		method(31, "startsWith", Boolean, CollType{typeIV}).generic(typeIV),
		method(32, "endsWith", Boolean, CollType{typeIV}).generic(typeIV),
		method(33, "get", OptionType{typeIV}, Int).generic(typeIV),
	)

	object = OptionType{typeT}
	minTree = 0
	add(
		method(2, "isDefined", Boolean),
		method(3, "get", typeT),
		method(4, "getOrElse", typeT, typeT).generic(typeT),
		method(7, "map", OptionType{typeR}, funcOf(typeR, typeT)).generic(typeT, typeR),
		method(8, "filter", OptionType{typeT}, funcOf(Boolean, typeT)).generic(typeT),
	)

	object = BoxT
	add(
		method(1, "value", Long),
		method(2, "propositionBytes", byteColl),
		method(3, "bytes", byteColl),
		method(4, "bytesWithoutRef", byteColl),
		method(5, "id", byteColl),
		method(6, "creationInfo", creationInfo),
		method(7, "getRegV5", OptionType{typeT}, Int).generic(typeT),
		method(8, "tokens", CollType{Pair(byteColl, Long)}),
		method(9, "R0", OptionType{typeT}).generic(typeT),
		method(10, "R1", OptionType{typeT}).generic(typeT),
		method(11, "R2", OptionType{typeT}).generic(typeT),
		method(12, "R3", OptionType{typeT}).generic(typeT),
		method(13, "R4", OptionType{typeT}).generic(typeT),
		method(14, "R5", OptionType{typeT}).generic(typeT),
		method(15, "R6", OptionType{typeT}).generic(typeT),
		method(16, "R7", OptionType{typeT}).generic(typeT),
		method(17, "R8", OptionType{typeT}).generic(typeT),
		method(18, "R9", OptionType{typeT}).generic(typeT),
	)
	minTree = scriptV6
	add(
		method(19, "getReg", OptionType{typeT}, Int).generic(typeT).explicit(),
	)

	object = AvlTree
	minTree = 0
	add(
		method(1, "digest", byteColl),
		method(2, "enabledOperations", Byte),
		method(3, "keyLength", Int),
		method(4, "valueLengthOpt", OptionType{Int}),
		method(5, "isInsertAllowed", Boolean),
		method(6, "isUpdateAllowed", Boolean),
		method(7, "isRemoveAllowed", Boolean),
		method(8, "updateOperations", AvlTree, Byte),
		method(9, "contains", Boolean, byteColl, byteColl),
		method(10, "get", lookupResult, byteColl, byteColl),
		method(11, "getMany", CollType{lookupResult}, CollType{byteColl}, byteColl),
		method(12, "insert", OptionType{AvlTree}, CollType{Pair(byteColl, byteColl)}, byteColl),
		method(13, "update", OptionType{AvlTree}, CollType{Pair(byteColl, byteColl)}, byteColl),
		method(14, "remove", OptionType{AvlTree}, CollType{byteColl}, byteColl),
		method(15, "updateDigest", AvlTree, byteColl),
	)
	minTree = scriptV6
	add(
		method(16, "insertOrUpdate", OptionType{AvlTree}, CollType{Pair(byteColl, byteColl)}, byteColl),
	)

	object = ContextT
	minTree = 0
	add(
		method(1, "dataInputs", boxColl),
		method(2, "headers", CollType{HeaderT}),
		method(3, "preHeader", PreHeader),
		method(4, "INPUTS", boxColl),
		method(5, "OUTPUTS", boxColl),
		method(6, "HEIGHT", Int),
		method(7, "SELF", BoxT),
		method(8, "selfBoxIndex", Int),
		method(9, "LastBlockUtxoRootHash", AvlTree),
		method(10, "minerPubKey", byteColl),
		method(11, "getVar", OptionType{typeT}, Byte).generic(typeT),
	)
	minTree = scriptV6
	add(
		method(12, "getVarFromInput", OptionType{typeT}, Short, Byte).generic(typeT).explicit(),
	)

	object = HeaderT
	minTree = 0
	add(
		method(1, "id", byteColl),
		method(2, "version", Byte),
		method(3, "parentId", byteColl),
		method(4, "ADProofsRoot", byteColl),
		method(5, "stateRoot", AvlTree),
		method(6, "transactionsRoot", byteColl),
		method(7, "timestamp", Long),
		method(8, "nBits", Long),
		method(9, "height", Int),
		method(10, "extensionRoot", byteColl),
		method(11, "minerPk", GroupElement),
		method(12, "powOnetimePk", GroupElement),
		method(13, "powNonce", byteColl),
		method(14, "powDistance", BigInt),
		method(15, "votes", byteColl),
	)
	minTree = scriptV6
	add(
		method(16, "checkPow", Boolean),
	)

	object = PreHeader
	minTree = 0
	add(
		method(1, "version", Byte),
		method(2, "parentId", byteColl),
		method(3, "timestamp", Long),
		method(4, "nBits", Long),
		method(5, "height", Int),
		method(6, "minerPk", GroupElement),
		method(7, "votes", byteColl),
	)

	object = Global
	add(
		method(1, "groupGenerator", GroupElement),
		method(2, "xor", byteColl, byteColl, byteColl),
	)
	minTree = scriptV6
	add(
		method(3, "serialize", byteColl, typeT).generic(typeT),
		method(4, "deserializeTo", typeT, byteColl).generic(typeT).explicit(),
		method(5, "fromBigEndianBytes", typeT, byteColl).generic(typeT).explicit(),
		method(6, "encodeNbits", Long, BigInt),
		method(7, "decodeNbits", BigInt, Long),
		method(8, "powHit", UnsignedBigInt, Int, byteColl, byteColl, byteColl, Int),
		method(9, "some", OptionType{typeT}, typeT).generic(typeT).explicit(),
		method(10, "none", OptionType{typeT}).generic(typeT).explicit(),
	)
	return table
}

// lookupMethod returns the method that a call names.
func lookupMethod(v Version, typeID, id byte) (*Method, error) {
	if minTree, ok := typesWithMethods[typeID]; !ok || v.Tree < minTree {
		return nil, ruleErrorf(ruleTypeWithMethods, "type code %d has no methods", typeID)
	}
	if m := methods[methodKey{typeID, id}]; m != nil && v.Tree >= m.minTree {
		return m, nil
	}
	rule := ruleMethod
	if v.v6Activated() {
		rule = ruleMethodV6
	}
	return nil, ruleErrorf(rule, "type code %d has no method %d", typeID, id)
}

// substitution maps type variables to types.
type substitution map[TypeVar]Type

// apply replaces the variables of a type. A function loses the parameters that are
// replaced.
func (s substitution) apply(t Type) (Type, error) {
	if len(s) == 0 {
		return t, nil
	}
	f, ok := t.(FuncType)
	if !ok {
		return s.rewrite(t)
	}
	parts, err := mapTypes(append(slices.Clone(f.Args), f.Result), s.apply)
	if err != nil {
		return nil, err
	}
	params := slices.DeleteFunc(slices.Clone(f.Params), func(p TypeVar) bool { return s[p] != nil })
	n := len(f.Args)
	return checked(FuncType{Args: parts[:n], Result: parts[n], Params: params}, nil)
}

// rewrite replaces the variables of a type below the outermost functions. The
// parameters of a function are replaced too, which fails unless the replacement is
// another variable.
func (s substitution) rewrite(t Type) (Type, error) {
	switch t := t.(type) {
	case TypeVar:
		if replacement, ok := s[t]; ok {
			return replacement, nil
		}
		return t, nil
	case CollType:
		elem, err := s.rewrite(t.Elem)
		return checked(CollType{elem}, err)
	case OptionType:
		elem, err := s.rewrite(t.Elem)
		return checked(OptionType{elem}, err)
	case TupleType:
		items, err := mapTypes(t.Items, s.rewrite)
		return checked(TupleType{items}, err)
	case FuncType:
		parts, err := mapTypes(append(slices.Clone(t.Args), t.Result), s.rewrite)
		if err != nil {
			return nil, err
		}
		params := slices.Clone(t.Params)
		for i, p := range params {
			replacement, err := s.rewrite(p)
			if err != nil {
				return nil, err
			}
			var ok bool
			if params[i], ok = replacement.(TypeVar); !ok {
				return nil, malformed("type parameter %s replaced by %s", p, replacement)
			}
		}
		n := len(t.Args)
		return checked(FuncType{Args: parts[:n], Result: parts[n], Params: params}, nil)
	default:
		return t, nil
	}
}

func mapTypes(types []Type, f func(Type) (Type, error)) ([]Type, error) {
	mapped := make([]Type, len(types))
	for i, t := range types {
		var err error
		if mapped[i], err = f(t); err != nil {
			return nil, err
		}
	}
	return mapped, nil
}

// unifyAll finds the variables of the first types that make them equal to the
// second. It ignores the types that the longer list has left over, so a call with the
// wrong number of arguments can be read.
func unifyAll(a, b []Type, v Version) (substitution, bool) {
	merged := substitution{}
	for i := range min(len(a), len(b)) {
		s, ok := unify(a[i], b[i], v)
		if !ok {
			return nil, false
		}
		for variable, t := range s {
			if previous, ok := merged[variable]; ok && !EqualTypes(previous, t) {
				return nil, false
			}
			merged[variable] = t
		}
	}
	return merged, true
}

func unify(a, b Type, v Version) (substitution, bool) {
	switch a := a.(type) {
	case TypeVar:
		if b, ok := b.(TypeVar); ok {
			return nil, a == b
		}
		return substitution{a: b}, true
	case CollType:
		if elem := itemType(b); elem != nil {
			return unify(a.Elem, elem, v)
		}
	case OptionType:
		if b, ok := b.(OptionType); ok {
			return unify(a.Elem, b.Elem, v)
		}
	case TupleType:
		if b, ok := b.(TupleType); ok && len(a.Items) == len(b.Items) {
			return unifyAll(a.Items, b.Items, v)
		}
	case FuncType:
		if b, ok := b.(FuncType); ok && len(a.Args) == len(b.Args) {
			return unifyAll(append(slices.Clone(a.Args), a.Result), append(slices.Clone(b.Args), b.Result), v)
		}
	case Primitive:
		if a == noType || a == UnsignedBigInt && !v.v3Tree() {
			return nil, false
		}
		return nil, a == Any || a == b || a == Boolean && b == SigmaProp
	}
	return nil, false
}
