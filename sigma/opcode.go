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

// Opcode identifies an operation in serialized form. Lower codes are types and
// start a constant.
type Opcode byte

// The operations that a script can contain. Other codes are not assigned, or belong
// to operations that the reference node defines but cannot read.
const (
	TaggedVariable        Opcode = 113
	ValUse                Opcode = 114
	ConstantPlaceholder   Opcode = 115
	SubstConstants        Opcode = 116
	LongToByteArray       Opcode = 122
	ByteArrayToBigInt     Opcode = 123
	ByteArrayToLong       Opcode = 124
	Downcast              Opcode = 125
	Upcast                Opcode = 126
	True                  Opcode = 127
	False                 Opcode = 128
	GroupGenerator        Opcode = 130
	ConcreteCollection    Opcode = 131
	BooleanCollection     Opcode = 133
	TupleOp               Opcode = 134
	SelectField           Opcode = 140
	Lt                    Opcode = 143
	Le                    Opcode = 144
	Gt                    Opcode = 145
	Ge                    Opcode = 146
	Eq                    Opcode = 147
	Neq                   Opcode = 148
	If                    Opcode = 149
	AllOf                 Opcode = 150
	AnyOf                 Opcode = 151
	AtLeast               Opcode = 152
	Minus                 Opcode = 153
	Plus                  Opcode = 154
	Xor                   Opcode = 155
	Multiply              Opcode = 156
	Division              Opcode = 157
	Modulo                Opcode = 158
	Exponentiate          Opcode = 159
	MultiplyGroup         Opcode = 160
	Min                   Opcode = 161
	Max                   Opcode = 162
	Height                Opcode = 163
	Inputs                Opcode = 164
	Outputs               Opcode = 165
	LastBlockUtxoRootHash Opcode = 166
	Self                  Opcode = 167
	MinerPubkey           Opcode = 172
	MapCollection         Opcode = 173
	Exists                Opcode = 174
	ForAll                Opcode = 175
	Fold                  Opcode = 176
	SizeOf                Opcode = 177
	ByIndex               Opcode = 178
	Append                Opcode = 179
	Slice                 Opcode = 180
	Filter                Opcode = 181
	CreateAvlTree         Opcode = 182
	TreeLookup            Opcode = 183
	ExtractAmount         Opcode = 193
	ExtractScriptBytes    Opcode = 194
	ExtractBytes          Opcode = 195
	ExtractBytesWithNoRef Opcode = 196
	ExtractID             Opcode = 197
	ExtractRegisterAs     Opcode = 198
	ExtractCreationInfo   Opcode = 199
	CalcBlake2b256        Opcode = 203
	CalcSha256            Opcode = 204
	CreateProveDlog       Opcode = 205
	CreateProveDHTuple    Opcode = 206
	SigmaPropIsProven     Opcode = 207
	SigmaPropBytes        Opcode = 208
	BoolToSigmaProp       Opcode = 209
	DeserializeContext    Opcode = 212
	DeserializeRegisterOp Opcode = 213
	ValDef                Opcode = 214
	FunDef                Opcode = 215
	BlockValue            Opcode = 216
	FuncValue             Opcode = 217
	FuncApply             Opcode = 218
	PropertyCallOp        Opcode = 219
	MethodCallOp          Opcode = 220
	GlobalOp              Opcode = 221
	GetVar                Opcode = 227
	OptionGet             Opcode = 228
	OptionGetOrElse       Opcode = 229
	OptionIsDefined       Opcode = 230
	ModQ                  Opcode = 231
	PlusModQ              Opcode = 232
	MinusModQ             Opcode = 233
	SigmaAnd              Opcode = 234
	SigmaOr               Opcode = 235
	BinOr                 Opcode = 236
	BinAnd                Opcode = 237
	DecodePoint           Opcode = 238
	LogicalNot            Opcode = 239
	Negation              Opcode = 240
	BitInversion          Opcode = 241
	BitOr                 Opcode = 242
	BitAnd                Opcode = 243
	BinXor                Opcode = 244
	BitXor                Opcode = 245
	BitShiftRight         Opcode = 246
	BitShiftLeft          Opcode = 247
	BitShiftRightZeroed   Opcode = 248
	ContextOp             Opcode = 254
	XorOf                 Opcode = 255
)

// maxConstantCode is the highest first byte that starts a constant.
const maxConstantCode = codeFunc

// operation describes an operation whose operands are all expressions.
type operation struct {
	arity int
	// result is nil if the type depends on the operands.
	result Type
}

var (
	byteColl     = CollType{Byte}
	boxColl      = CollType{BoxT}
	creationInfo = Pair(Int, byteColl)
	lookupResult = OptionType{byteColl}
)

var operations = map[Opcode]operation{
	Height:                {0, Int},
	Inputs:                {0, boxColl},
	Outputs:               {0, boxColl},
	Self:                  {0, BoxT},
	MinerPubkey:           {0, byteColl},
	LastBlockUtxoRootHash: {0, AvlTree},
	ContextOp:             {0, ContextT},
	GlobalOp:              {0, Global},
	GroupGenerator:        {0, GroupElement},

	SizeOf:                {1, Int},
	ExtractAmount:         {1, Long},
	ByteArrayToLong:       {1, Long},
	ExtractScriptBytes:    {1, byteColl},
	ExtractBytes:          {1, byteColl},
	ExtractBytesWithNoRef: {1, byteColl},
	ExtractID:             {1, byteColl},
	LongToByteArray:       {1, byteColl},
	CalcBlake2b256:        {1, byteColl},
	CalcSha256:            {1, byteColl},
	SigmaPropBytes:        {1, byteColl},
	ExtractCreationInfo:   {1, creationInfo},
	ByteArrayToBigInt:     {1, BigInt},
	ModQ:                  {1, BigInt},
	DecodePoint:           {1, GroupElement},
	AllOf:                 {1, Boolean},
	AnyOf:                 {1, Boolean},
	XorOf:                 {1, Boolean},
	LogicalNot:            {1, Boolean},
	SigmaPropIsProven:     {1, Boolean},
	OptionIsDefined:       {1, Boolean},
	BoolToSigmaProp:       {1, SigmaProp},
	CreateProveDlog:       {1, SigmaProp},
	OptionGet:             {1, nil},
	Negation:              {1, nil},
	BitInversion:          {1, nil},

	Lt:                  {2, Boolean},
	Le:                  {2, Boolean},
	Gt:                  {2, Boolean},
	Ge:                  {2, Boolean},
	Eq:                  {2, Boolean},
	Neq:                 {2, Boolean},
	BinOr:               {2, Boolean},
	BinAnd:              {2, Boolean},
	BinXor:              {2, Boolean},
	Exists:              {2, Boolean},
	ForAll:              {2, Boolean},
	Minus:               {2, nil},
	Plus:                {2, nil},
	Multiply:            {2, nil},
	Division:            {2, nil},
	Modulo:              {2, nil},
	Min:                 {2, nil},
	Max:                 {2, nil},
	BitOr:               {2, nil},
	BitAnd:              {2, nil},
	BitXor:              {2, nil},
	BitShiftRight:       {2, nil},
	BitShiftLeft:        {2, nil},
	BitShiftRightZeroed: {2, nil},
	MapCollection:       {2, nil},
	Filter:              {2, nil},
	Append:              {2, nil},
	OptionGetOrElse:     {2, nil},
	Xor:                 {2, byteColl},
	Exponentiate:        {2, GroupElement},
	MultiplyGroup:       {2, GroupElement},
	PlusModQ:            {2, BigInt},
	MinusModQ:           {2, BigInt},
	AtLeast:             {2, SigmaProp},

	If:             {3, nil},
	Fold:           {3, nil},
	Slice:          {3, nil},
	TreeLookup:     {3, lookupResult},
	SubstConstants: {3, byteColl},

	CreateAvlTree:      {4, AvlTree},
	CreateProveDHTuple: {4, SigmaProp},
}

// isRelation reports whether an operation packs two constant operands into bits.
func (c Opcode) isRelation() bool {
	return c >= Lt && c <= Neq || c == BinOr || c == BinAnd || c == BinXor
}

// newOperation returns an operation after the checks that the reference node makes
// when it reads one. It checks few operand types, and leaves the rest to evaluation.
func (r *Reader) newOperation(code Opcode, operands []Expr) (Expr, error) {
	types := make([]Type, len(operands))
	for i, e := range operands {
		types[i] = e.resultType()
	}
	op := &Operation{Code: code, Operands: operands, typ: operations[code].result}
	// signature checks a function type that the reference node builds.
	signature := func(args ...Type) error {
		for _, t := range append(args, op.typ) {
			if t == nil {
				return malformed("operation %d without a type", code)
			}
		}
		return checkType(FuncType{Args: args, Result: op.typ})
	}

	var err error
	switch code { //nolint:exhaustive // handled below or by the caller
	case Eq, Neq, Lt, Le, Gt, Ge:
		if types[0] == nil || types[1] == nil {
			return nil, malformed("relation %d without a type", code)
		}
		if code != Eq && code != Neq && (!isNumeric(types[0]) || !isNumeric(types[1])) {
			return nil, malformed("relation %d of %s and %s", code, types[0], types[1])
		}
		r.widen(op.Operands, types)
		if !EqualTypes(types[0], types[1]) {
			return nil, malformed("relation %d of %s and %s", code, types[0], types[1])
		}
	case Plus, Minus, Multiply, Division, Modulo, Min, Max:
		if types[0] == nil || types[1] == nil {
			return nil, malformed("operation %d without a type", code)
		}
		r.widen(op.Operands, types)
		op.typ = types[0]
		err = signature(types...)
	case BitOr, BitAnd, BitXor, BitShiftLeft, BitShiftRight, BitShiftRightZeroed:
		if !isNumericOrNone(types[0]) || !isNumericOrNone(types[1]) {
			return nil, malformed("operation %d of %v and %v", code, types[0], types[1])
		}
		op.typ = types[0]
	case Negation, BitInversion:
		if !isNumericOrNone(types[0]) {
			return nil, malformed("operation %d of %v", code, types[0])
		}
		op.typ = types[0]
	case OptionGet, OptionGetOrElse:
		option, ok := types[0].(OptionType)
		if !ok {
			return nil, malformed("operation %d of %v", code, types[0])
		}
		op.typ = option.Elem
		if code == OptionGet {
			err = signature(types[0])
		} else {
			err = signature(types[0], op.typ)
		}
	case SigmaPropIsProven, SigmaPropBytes, OptionIsDefined:
		err = signature(types[0])
	case If:
		op.typ = types[1]
		err = signature(types...)
	case TreeLookup:
		err = signature(types...)
	case MapCollection:
		mapper, ok := types[1].(FuncType)
		if !ok {
			return nil, malformed("mapper of type %v", types[1])
		}
		op.typ = CollType{mapper.Result}
		err = checkType(op.typ)
	case Append, Slice:
		if itemType(types[0]) == nil {
			return nil, malformed("operation %d of %v", code, types[0])
		}
		op.typ = types[0]
	case Filter:
		if itemType(types[0]) != nil {
			op.typ = types[0]
		}
	case Fold:
		op.typ = types[1]
	default:
	}
	return op, err
}

// widen converts the narrower of two numbers to the type of the wider one, which
// the reference node does before tree version 3.
func (r *Reader) widen(operands []Expr, types []Type) {
	if r.version.v3Tree() || !isNumeric(types[0]) || !isNumeric(types[1]) {
		return
	}
	a, b := types[0].(Primitive), types[1].(Primitive)
	switch {
	case a < b:
		operands[0], types[0] = &Cast{Upcast, operands[0], b}, b
	case b < a:
		operands[1], types[1] = &Cast{Upcast, operands[1], a}, a
	}
}

func isNumericOrNone(t Type) bool { return isNumeric(t) || t == noType }
