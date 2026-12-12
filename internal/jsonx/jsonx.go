// Package jsonx decodes and encodes JSON while keeping object key order, so a
// read-modify-write of the channel file leaves untouched fields exactly where
// the human or another writer put them. Encoding matches PHP's
// JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE: four
// space indent, no escaping of '/', '<', '>', '&' or non-ASCII text.
//
// Values are: *Object, []any, string, json.Number, bool and nil.
package jsonx

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// Object is a JSON object with ordered keys.
type Object struct {
	keys []string
	vals map[string]any
}

// NewObject returns an empty object.
func NewObject() *Object { return &Object{vals: map[string]any{}} }

// Get returns the value at key.
func (o *Object) Get(key string) (any, bool) {
	v, ok := o.vals[key]
	return v, ok
}

// Set sets key, appending it when new and keeping its position otherwise.
func (o *Object) Set(key string, v any) *Object {
	if _, ok := o.vals[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.vals[key] = v
	return o
}

// Delete removes key.
func (o *Object) Delete(key string) {
	if _, ok := o.vals[key]; !ok {
		return
	}
	delete(o.vals, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
}

// Keys returns the keys in order.
func (o *Object) Keys() []string { return append([]string(nil), o.keys...) }

// Len is the number of keys.
func (o *Object) Len() int { return len(o.keys) }

// String returns the string at key, or "" when missing or not a string.
func (o *Object) String(key string) string {
	s, _ := o.vals[key].(string)
	return s
}

// Bool returns the bool at key, or false.
func (o *Object) Bool(key string) bool {
	b, _ := o.vals[key].(bool)
	return b
}

// Object returns the object at key, or nil.
func (o *Object) Object(key string) *Object {
	obj, _ := o.vals[key].(*Object)
	return obj
}

// Array returns the array at key, or nil.
func (o *Object) Array(key string) []any {
	arr, _ := o.vals[key].([]any)
	return arr
}

// Decode parses one JSON value from data.
func Decode(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("jsonx: trailing data after JSON value")
	}
	return v, nil
}

// DecodeObject parses data and requires a top-level object.
func DecodeObject(data []byte) (*Object, error) {
	v, err := Decode(data)
	if err != nil {
		return nil, err
	}
	obj, ok := v.(*Object)
	if !ok {
		return nil, fmt.Errorf("jsonx: top-level value is not an object")
	}
	return obj, nil
}

func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj := NewObject()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := kt.(string)
				if !ok {
					return nil, fmt.Errorf("jsonx: object key is not a string")
				}
				v, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				obj.Set(key, v)
			}
			if _, err := dec.Token(); err != nil { // '}'
				return nil, err
			}
			return obj, nil
		case '[':
			arr := []any{}
			for dec.More() {
				v, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, v)
			}
			if _, err := dec.Token(); err != nil { // ']'
				return nil, err
			}
			return arr, nil
		}
		return nil, fmt.Errorf("jsonx: unexpected delimiter %q", t)
	default:
		return tok, nil // string, json.Number, bool, nil
	}
}

// Pretty encodes v PHP-style (4-space indent) without a trailing newline.
func Pretty(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := write(&buf, v, "", true); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Compact encodes v on one line, like PHP json_encode without flags for
// structure but with unescaped slashes and unicode.
func Compact(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := write(&buf, v, "", false); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func write(buf *bytes.Buffer, v any, indent string, pretty bool) error {
	nl, step, sep := "", "", ":"
	if pretty {
		nl, step, sep = "\n", "    ", ": "
	}
	switch x := v.(type) {
	case *Object:
		if x == nil || x.Len() == 0 {
			buf.WriteString("{}")
			return nil
		}
		buf.WriteString("{" + nl)
		for i, k := range x.keys {
			buf.WriteString(indent + step)
			writeString(buf, k)
			buf.WriteString(sep)
			if err := write(buf, x.vals[k], indent+step, pretty); err != nil {
				return err
			}
			if i < len(x.keys)-1 {
				buf.WriteString(",")
			}
			buf.WriteString(nl)
		}
		buf.WriteString(indent + "}")
	case []any:
		if len(x) == 0 {
			buf.WriteString("[]")
			return nil
		}
		buf.WriteString("[" + nl)
		for i, e := range x {
			buf.WriteString(indent + step)
			if err := write(buf, e, indent+step, pretty); err != nil {
				return err
			}
			if i < len(x)-1 {
				buf.WriteString(",")
			}
			buf.WriteString(nl)
		}
		buf.WriteString(indent + "]")
	case []string:
		arr := make([]any, len(x))
		for i, s := range x {
			arr[i] = s
		}
		return write(buf, arr, indent, pretty)
	case string:
		writeString(buf, x)
	case json.Number:
		buf.WriteString(x.String())
	case bool:
		if x {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case nil:
		buf.WriteString("null")
	case int:
		fmt.Fprintf(buf, "%d", x)
	case int64:
		fmt.Fprintf(buf, "%d", x)
	case float64:
		b, err := json.Marshal(x)
		if err != nil {
			return err
		}
		buf.Write(b)
	default:
		return fmt.Errorf("jsonx: cannot encode %T", v)
	}
	return nil
}

// writeString quotes s escaping only what JSON requires (quote, backslash and
// control characters), like PHP with unescaped slashes and unicode.
func writeString(buf *bytes.Buffer, s string) {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	buf.WriteString(b.String())
}
