package savedvars

import (
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// EncodeCBOR is the inverse of DecodeCBOR for the value types it returns
// (Table, string, int64/int, float64, bool, nil). It is used to build test fixtures
// that look exactly like what the game writes. Table keys are emitted in sorted order.
func EncodeCBOR(v any) []byte {
	var b []byte
	head := func(major byte, n uint64) {
		switch {
		case n < 24:
			b = append(b, major<<5|byte(n))
		case n <= math.MaxUint8:
			b = append(b, major<<5|24, byte(n))
		case n <= math.MaxUint16:
			b = append(b, major<<5|25)
			b = binary.BigEndian.AppendUint16(b, uint16(n))
		case n <= math.MaxUint32:
			b = append(b, major<<5|26)
			b = binary.BigEndian.AppendUint32(b, uint32(n))
		default:
			b = append(b, major<<5|27)
			b = binary.BigEndian.AppendUint64(b, n)
		}
	}
	var enc func(v any)
	enc = func(v any) {
		switch x := v.(type) {
		case nil:
			b = append(b, 0xf6)
		case bool:
			if x {
				b = append(b, 0xf5)
			} else {
				b = append(b, 0xf4)
			}
		case int:
			enc(int64(x))
		case int64:
			if x >= 0 {
				head(0, uint64(x))
			} else {
				head(1, uint64(-1-x))
			}
		case float64:
			b = append(b, 0xfb)
			b = binary.BigEndian.AppendUint64(b, math.Float64bits(x))
		case string:
			head(3, uint64(len(x)))
			b = append(b, x...)
		case Table:
			keys := make([]any, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Slice(keys, func(i, j int) bool { return fmt.Sprint(keys[i]) < fmt.Sprint(keys[j]) })
			head(5, uint64(len(keys)))
			for _, k := range keys {
				enc(k)
				enc(x[k])
			}
		default:
			panic(fmt.Sprintf("EncodeCBOR: unsupported type %T", v))
		}
	}
	enc(v)
	return b
}

// QuoteLua writes s as a Lua string literal the way WoW does for binary data:
// printable ASCII as is, everything else as a decimal \ddd escape.
func QuoteLua(s string) string {
	var sb strings.Builder
	sb.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			sb.WriteByte('\\')
			sb.WriteByte(c)
		case c == '\n':
			sb.WriteString(`\n`)
		case c >= 0x20 && c < 0x7f:
			sb.WriteByte(c)
		default:
			sb.WriteString(`\` + strconv.Itoa(int(c)))
			// a following digit would be read as part of the escape; pad to 3 digits
			if i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9' {
				str := sb.String()
				esc := strconv.Itoa(int(c))
				sb.Reset()
				sb.WriteString(str[:len(str)-len(esc)] + fmt.Sprintf("%03d", c))
			}
		}
	}
	sb.WriteByte('"')
	return sb.String()
}
