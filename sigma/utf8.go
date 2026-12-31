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
	"strings"
	"unicode/utf8"
)

// decodeUTF8 converts bytes to a string as the JVM does. It differs from Go in how
// many replacement characters stand for an invalid sequence, which matters
// because names are written back in their decoded form.
func decodeUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var s strings.Builder
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError && n == 1 {
			n = invalidUTF8Length(b)
		}
		s.WriteRune(r)
		b = b[n:]
	}
	return s.String()
}

// invalidUTF8Length returns how many bytes the JVM replaces with one character at
// the start of b, which does not start with a valid sequence.
func invalidUTF8Length(b []byte) int {
	continues := func(i int) bool { return b[i]&0xc0 == 0x80 }
	switch lead := b[0]; {
	case lead >= 0xe0 && lead <= 0xef:
		if len(b) < 2 {
			return 1
		}
		if !continues(1) || lead == 0xe0 && b[1] < 0xa0 {
			return 1
		}
		if len(b) < 3 || !continues(2) {
			return 2
		}
		return 3 // a surrogate
	case lead >= 0xf0 && lead <= 0xf4:
		if len(b) < 2 || !continues(1) || lead == 0xf0 && b[1] < 0x90 || lead == 0xf4 && b[1] > 0x8f {
			return 1
		}
		if len(b) < 3 || !continues(2) {
			return 2
		}
		return 3
	default:
		return 1
	}
}
