// Package secret holds the user's password while the installer needs it.
//
// A Secret is a byte slice so it can be wiped when it is no longer needed.
// It never prints: fmt, slog and encoding/json all see "[redacted]", so a
// struct holding one can be logged or wrapped into an error without
// leaking it. Go cannot promise that no copy survives: the runtime copies
// a child process's environment, and text input widgets keep their own
// buffers. The installer keeps such copies to the places that need them
// and wipes what it owns.
package secret

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// Redacted is what a Secret prints as.
const Redacted = "[redacted]"

// Secret is a password.
type Secret []byte

// String hides the value.
func (Secret) String() string { return Redacted }

// GoString hides the value from %#v.
func (Secret) GoString() string { return Redacted }

// Format hides the value from every fmt verb, including %x and %q.
func (Secret) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(Redacted)) }

// LogValue hides the value from slog.
func (Secret) LogValue() slog.Value { return slog.StringValue(Redacted) }

// MarshalJSON hides the value: nothing the installer writes needs it.
func (Secret) MarshalJSON() ([]byte, error) { return []byte(strconv.Quote(Redacted)), nil }

// UnmarshalJSON decodes a JSON string straight into bytes, without
// making a Go string of the password on the way.
func (s *Secret) UnmarshalJSON(data []byte) error {
	if bytes.Equal(data, []byte("null")) {
		*s = nil
		return nil
	}
	out, err := unquote(data)
	if err != nil {
		return err
	}
	*s = out
	return nil
}

// Empty reports whether there is no secret.
func (s Secret) Empty() bool { return len(s) == 0 }

// Equal compares two secrets.
func (s Secret) Equal(o Secret) bool { return bytes.Equal(s, o) }

// Wipe overwrites the secret with zeros.
func (s Secret) Wipe() { clear(s) }

var errNotString = errors.New("secret: not a JSON string")

// unquote decodes a JSON string literal into a new byte slice.
func unquote(data []byte) (Secret, error) {
	if len(data) < 2 || data[0] != '"' || data[len(data)-1] != '"' {
		return nil, errNotString
	}
	in := data[1 : len(data)-1]
	out := make(Secret, 0, len(in))
	for i := 0; i < len(in); {
		c := in[i]
		switch {
		case c == '\\':
			if i+1 >= len(in) {
				return nil, errNotString
			}
			i++
			switch in[i] {
			case '"', '\\', '/':
				out = append(out, in[i])
			case 'b':
				out = append(out, '\b')
			case 'f':
				out = append(out, '\f')
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case 'u':
				r, n, ok := hex4(in[i+1:])
				if !ok {
					return nil, errNotString
				}
				i += n
				if utf16.IsSurrogate(r) {
					r2, n2, ok := rune(utf8.RuneError), 0, false
					if len(in) > i+2 && in[i+1] == '\\' && in[i+2] == 'u' {
						r2, n2, ok = hex4(in[i+3:])
					}
					if ok {
						r = utf16.DecodeRune(r, r2)
						i += 2 + n2
					} else {
						r = utf8.RuneError
					}
				}
				out = utf8.AppendRune(out, r)
			default:
				return nil, errNotString
			}
			i++
		case c < 0x20:
			return nil, errNotString
		default:
			out = append(out, c)
			i++
		}
	}
	return out, nil
}

// hex4 reads four hex digits, returning the rune and the digits consumed.
func hex4(b []byte) (rune, int, bool) {
	if len(b) < 4 {
		return 0, 0, false
	}
	var r rune
	for _, c := range b[:4] {
		var v byte
		switch {
		case c >= '0' && c <= '9':
			v = c - '0'
		case c >= 'a' && c <= 'f':
			v = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			v = c - 'A' + 10
		default:
			return 0, 0, false
		}
		r = r<<4 | rune(v)
	}
	return r, 4, true
}
