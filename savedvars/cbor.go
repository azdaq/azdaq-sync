package savedvars

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// DecodeCBOR decodes one CBOR item (RFC 8949) as written by WoW's C_EncodingUtil.SerializeCBOR
// or LibCBOR. Maps become Table (with keys normalised like Lua), arrays become Table with
// 1-based int64 keys, so callers handle both shapes the same way.
func DecodeCBOR(b []byte) (any, error) {
	d := &cborDecoder{b: b}
	v, err := d.item(0)
	if err != nil {
		return nil, err
	}
	if d.pos != len(b) {
		return nil, fmt.Errorf("cbor: %d trailing bytes", len(b)-d.pos)
	}
	return v, nil
}

type cborDecoder struct {
	b   []byte
	pos int
}

var errShort = errors.New("cbor: unexpected end of data")

func (d *cborDecoder) byte() (byte, error) {
	if d.pos >= len(d.b) {
		return 0, errShort
	}
	c := d.b[d.pos]
	d.pos++
	return c, nil
}

func (d *cborDecoder) bytes(n uint64) ([]byte, error) {
	if n > uint64(len(d.b)-d.pos) {
		return nil, errShort
	}
	out := d.b[d.pos : d.pos+int(n)]
	d.pos += int(n)
	return out, nil
}

// arg reads the argument that follows a major type's initial byte.
func (d *cborDecoder) arg(info byte) (uint64, bool, error) {
	switch {
	case info < 24:
		return uint64(info), false, nil
	case info == 24:
		c, err := d.byte()
		return uint64(c), false, err
	case info == 25:
		b, err := d.bytes(2)
		if err != nil {
			return 0, false, err
		}
		return uint64(binary.BigEndian.Uint16(b)), false, nil
	case info == 26:
		b, err := d.bytes(4)
		if err != nil {
			return 0, false, err
		}
		return uint64(binary.BigEndian.Uint32(b)), false, nil
	case info == 27:
		b, err := d.bytes(8)
		if err != nil {
			return 0, false, err
		}
		return binary.BigEndian.Uint64(b), false, nil
	case info == 31:
		return 0, true, nil // indefinite length
	}
	return 0, false, fmt.Errorf("cbor: reserved additional info %d", info)
}

func (d *cborDecoder) isBreak() bool {
	if d.pos < len(d.b) && d.b[d.pos] == 0xff {
		d.pos++
		return true
	}
	return false
}

func (d *cborDecoder) item(depth int) (any, error) {
	if depth > maxDepth {
		return nil, errors.New("cbor: nested too deeply")
	}
	ib, err := d.byte()
	if err != nil {
		return nil, err
	}
	major, info := ib>>5, ib&0x1f
	if major == 7 {
		return d.simple(info)
	}
	n, indefinite, err := d.arg(info)
	if err != nil {
		return nil, err
	}
	switch major {
	case 0:
		if n > math.MaxInt64 {
			return float64(n), nil
		}
		return int64(n), nil
	case 1:
		if n > math.MaxInt64 {
			return -1 - float64(n), nil
		}
		return -1 - int64(n), nil
	case 2, 3: // byte string, text string — both become Go strings
		if !indefinite {
			b, err := d.bytes(n)
			return string(b), err
		}
		var out []byte
		for !d.isBreak() {
			chunk, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			s, ok := chunk.(string)
			if !ok {
				return nil, errors.New("cbor: bad chunk in indefinite string")
			}
			out = append(out, s...)
		}
		return string(out), nil
	case 4:
		t := Table{}
		for i := int64(1); indefinite || uint64(i) <= n; i++ {
			if indefinite && d.isBreak() {
				break
			}
			v, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			if v != nil {
				t[i] = v
			}
		}
		return t, nil
	case 5:
		t := Table{}
		for i := uint64(0); indefinite || i < n; i++ {
			if indefinite && d.isBreak() {
				break
			}
			k, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			v, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			if k != nil && v != nil {
				t[normalizeKey(k)] = v
			}
		}
		return t, nil
	case 6: // tag: ignore the tag, keep the value
		return d.item(depth + 1)
	}
	return nil, fmt.Errorf("cbor: unknown major type %d", major)
}

func (d *cborDecoder) simple(info byte) (any, error) {
	switch info {
	case 20:
		return false, nil
	case 21:
		return true, nil
	case 22, 23:
		return nil, nil // null, undefined
	case 25:
		b, err := d.bytes(2)
		if err != nil {
			return nil, err
		}
		return halfToFloat(binary.BigEndian.Uint16(b)), nil
	case 26:
		b, err := d.bytes(4)
		if err != nil {
			return nil, err
		}
		return float64(math.Float32frombits(binary.BigEndian.Uint32(b))), nil
	case 27:
		b, err := d.bytes(8)
		if err != nil {
			return nil, err
		}
		return math.Float64frombits(binary.BigEndian.Uint64(b)), nil
	}
	if info < 24 {
		return nil, nil // unassigned simple values
	}
	return nil, fmt.Errorf("cbor: unsupported simple value %d", info)
}

func halfToFloat(h uint16) float64 {
	sign := 1.0
	if h&0x8000 != 0 {
		sign = -1
	}
	exp, frac := int(h>>10&0x1f), float64(h&0x3ff)
	switch exp {
	case 0:
		return sign * math.Ldexp(frac, -24)
	case 31:
		if frac == 0 {
			return sign * math.Inf(1)
		}
		return math.NaN()
	}
	return sign * math.Ldexp(frac+1024, exp-25)
}
