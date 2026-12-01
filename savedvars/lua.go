// Package savedvars reads World of Warcraft SavedVariables files (Lua data, as written by
// the game client) and the CBOR blobs some addons store inside them.
//
// Only the data subset of Lua is supported: assignments of nil, booleans, numbers,
// strings and tables. No code is ever executed.
package savedvars

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Table is a Lua table. Keys are string, int64, float64 or bool.
type Table map[any]any

// Get returns t[key], accepting int for convenience.
func (t Table) Get(key any) any {
	if i, ok := key.(int); ok {
		key = int64(i)
	}
	return t[key]
}

// Sub returns t[key] as a Table, or nil.
func (t Table) Sub(key any) Table {
	v, _ := t.Get(key).(Table)
	return v
}

// ParseFile parses a whole SavedVariables file: a sequence of `NAME = value` statements.
func ParseFile(src []byte) (map[string]any, error) {
	p := &parser{src: src}
	out := map[string]any{}
	for {
		p.skipSpace()
		if p.eof() {
			return out, nil
		}
		name, err := p.ident()
		if err != nil {
			return nil, err
		}
		p.skipSpace()
		if !p.consume('=') {
			return nil, p.errf("expected '=' after %s", name)
		}
		v, err := p.value(0)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out[name] = v
	}
}

const maxDepth = 200 // SavedVariables are shallow; this stops pathological input from blowing the stack

type parser struct {
	src []byte
	pos int
}

func (p *parser) eof() bool { return p.pos >= len(p.src) }

func (p *parser) errf(format string, a ...any) error {
	line := 1 + strings.Count(string(p.src[:min(p.pos, len(p.src))]), "\n")
	return fmt.Errorf("line %d: %s", line, fmt.Sprintf(format, a...))
}

func (p *parser) consume(c byte) bool {
	if !p.eof() && p.src[p.pos] == c {
		p.pos++
		return true
	}
	return false
}

// skipSpace skips whitespace and comments ("-- [1]" comments are common in WoW files).
func (p *parser) skipSpace() {
	for !p.eof() {
		c := p.src[p.pos]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			p.pos++
		case c == '-' && p.pos+1 < len(p.src) && p.src[p.pos+1] == '-':
			p.pos += 2
			if lvl, ok := p.longBracketOpen(); ok {
				p.skipLongBracket(lvl)
				continue
			}
			for !p.eof() && p.src[p.pos] != '\n' {
				p.pos++
			}
		default:
			return
		}
	}
}

// longBracketOpen recognises [[ or [==[ at pos and returns its level, advancing past it.
func (p *parser) longBracketOpen() (int, bool) {
	if p.eof() || p.src[p.pos] != '[' {
		return 0, false
	}
	i := p.pos + 1
	lvl := 0
	for i < len(p.src) && p.src[i] == '=' {
		lvl++
		i++
	}
	if i < len(p.src) && p.src[i] == '[' {
		p.pos = i + 1
		return lvl, true
	}
	return 0, false
}

func (p *parser) skipLongBracket(lvl int) []byte {
	closing := "]" + strings.Repeat("=", lvl) + "]"
	start := p.pos
	end := strings.Index(string(p.src[p.pos:]), closing)
	if end < 0 {
		p.pos = len(p.src)
		return p.src[start:]
	}
	p.pos += end + len(closing)
	return p.src[start : start+end]
}

func isIdentStart(c byte) bool { return c == '_' || (c|0x20 >= 'a' && c|0x20 <= 'z') }
func isIdentChar(c byte) bool  { return isIdentStart(c) || (c >= '0' && c <= '9') }

func (p *parser) ident() (string, error) {
	start := p.pos
	if p.eof() || !isIdentStart(p.src[p.pos]) {
		return "", p.errf("expected a name")
	}
	for !p.eof() && isIdentChar(p.src[p.pos]) {
		p.pos++
	}
	return string(p.src[start:p.pos]), nil
}

func (p *parser) value(depth int) (any, error) {
	if depth > maxDepth {
		return nil, p.errf("tables nested too deeply")
	}
	p.skipSpace()
	if p.eof() {
		return nil, p.errf("unexpected end of file")
	}
	switch c := p.src[p.pos]; {
	case c == '{':
		return p.table(depth)
	case c == '"' || c == '\'':
		return p.quoted()
	case c == '[':
		if lvl, ok := p.longBracketOpen(); ok {
			s := p.skipLongBracket(lvl)
			if len(s) > 0 && s[0] == '\n' { // Lua drops a newline right after the opening bracket
				s = s[1:]
			}
			return string(s), nil
		}
		return nil, p.errf("unexpected '['")
	case c == '-' || c == '.' || (c >= '0' && c <= '9'):
		return p.number()
	case isIdentStart(c):
		w, _ := p.ident()
		switch w {
		case "nil":
			return nil, nil
		case "true":
			return true, nil
		case "false":
			return false, nil
		case "inf", "math":
			return nil, p.errf("unsupported expression %q", w)
		}
		return nil, p.errf("unexpected name %q (only data is allowed)", w)
	default:
		return nil, p.errf("unexpected character %q", c)
	}
}

func (p *parser) table(depth int) (Table, error) {
	p.pos++ // {
	t := Table{}
	var next int64 = 1 // next positional index
	for {
		p.skipSpace()
		if p.consume('}') {
			return t, nil
		}
		var key any
		switch {
		case !p.eof() && p.src[p.pos] == '[' && !(p.pos+1 < len(p.src) && (p.src[p.pos+1] == '[' || p.src[p.pos+1] == '=')):
			p.pos++
			k, err := p.value(depth + 1)
			if err != nil {
				return nil, err
			}
			p.skipSpace()
			if !p.consume(']') {
				return nil, p.errf("expected ']'")
			}
			p.skipSpace()
			if !p.consume('=') {
				return nil, p.errf("expected '=' after [key]")
			}
			key = normalizeKey(k)
		case !p.eof() && isIdentStart(p.src[p.pos]):
			save := p.pos
			name, _ := p.ident()
			p.skipSpace()
			if p.consume('=') {
				key = name
			} else {
				p.pos = save // a bare true/false/nil value
			}
		}
		v, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		if key == nil {
			key = next
			next++
		}
		if v != nil {
			t[key] = v
		}
		p.skipSpace()
		if !p.consume(',') && !p.consume(';') {
			p.skipSpace()
			if !p.consume('}') {
				return nil, p.errf("expected ',' or '}'")
			}
			return t, nil
		}
	}
}

// normalizeKey makes 3.0 and 3 the same key, as in Lua.
func normalizeKey(k any) any {
	if f, ok := k.(float64); ok && f == math.Trunc(f) && math.Abs(f) < 1<<53 {
		return int64(f)
	}
	return k
}

func (p *parser) number() (any, error) {
	start := p.pos
	if p.src[p.pos] == '-' {
		p.pos++
	}
	for !p.eof() {
		c := p.src[p.pos]
		if (c >= '0' && c <= '9') || c == '.' || c == 'e' || c == 'E' || c == 'x' || c == 'X' ||
			(c|0x20 >= 'a' && c|0x20 <= 'f') || ((c == '+' || c == '-') && (p.src[p.pos-1]|0x20 == 'e')) {
			p.pos++
			continue
		}
		break
	}
	s := string(p.src[start:p.pos])
	if s == "-" {
		return nil, p.errf("bad number")
	}
	if i, err := strconv.ParseInt(s, 0, 64); err == nil {
		return i, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil, p.errf("bad number %q", s)
	}
	return f, nil
}

// quoted reads a Lua quoted string. Strings may hold arbitrary bytes (CBOR blobs), so the
// result is a Go string of raw bytes, not necessarily valid UTF-8.
func (p *parser) quoted() (string, error) {
	q := p.src[p.pos]
	p.pos++
	var b []byte
	for {
		if p.eof() {
			return "", p.errf("unterminated string")
		}
		c := p.src[p.pos]
		p.pos++
		switch {
		case c == q:
			return string(b), nil
		case c == '\n':
			return "", p.errf("newline in string")
		case c != '\\':
			b = append(b, c)
			continue
		}
		if p.eof() {
			return "", p.errf("unterminated string")
		}
		e := p.src[p.pos]
		p.pos++
		switch e {
		case 'a':
			b = append(b, '\a')
		case 'b':
			b = append(b, '\b')
		case 'f':
			b = append(b, '\f')
		case 'n', '\n':
			b = append(b, '\n')
		case 'r':
			b = append(b, '\r')
		case 't':
			b = append(b, '\t')
		case 'v':
			b = append(b, '\v')
		case '\\', '"', '\'':
			b = append(b, e)
		case '\r':
			b = append(b, '\n')
			p.consume('\n')
		case 'x':
			if p.pos+2 > len(p.src) {
				return "", p.errf("bad \\x escape")
			}
			v, err := strconv.ParseUint(string(p.src[p.pos:p.pos+2]), 16, 8)
			if err != nil {
				return "", p.errf("bad \\x escape")
			}
			b = append(b, byte(v))
			p.pos += 2
		case 'z':
			for !p.eof() && strings.IndexByte(" \t\r\n\f\v", p.src[p.pos]) >= 0 {
				p.pos++
			}
		default:
			if e < '0' || e > '9' {
				return "", p.errf("bad escape \\%c", e)
			}
			v := int(e - '0') // \d, \dd or \ddd, decimal
			for i := 0; i < 2 && !p.eof() && p.src[p.pos] >= '0' && p.src[p.pos] <= '9'; i++ {
				v = v*10 + int(p.src[p.pos]-'0')
				p.pos++
			}
			if v > 255 {
				return "", p.errf("escape \\%d out of range", v)
			}
			b = append(b, byte(v))
		}
	}
}
