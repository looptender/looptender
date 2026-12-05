package sharedpaths

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strconv"
	"unicode/utf8"
)

const (
	wireByteLimit  = 256 << 10
	wireDepthLimit = 16
	bindingPrefix  = "FC3-BINDING-v1\x00"
)

// Keep protocol errors opaque: requests can contain private paths and identities.
var errWireValue = errors.New("invalid shared paths binding value")

// parseBindingValue admits lexical JSON only. Its output is NOT an admitted
// operation: exact owned fields, field limits and relationships must be checked
// separately before filesystem or process work. Integers stay uint64 throughout.
func parseBindingValue(raw []byte) (any, error) {
	if len(raw) > wireByteLimit || !utf8.Valid(raw) || !json.Valid(raw) || !scalarEscapes(raw) {
		return nil, errWireValue
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	v, err := readBindingValue(d, 1)
	if err != nil {
		return nil, errWireValue
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errWireValue
	}
	return v, nil
}

// encoding/json replaces unpaired surrogate escapes with U+FFFD. Check the
// original, already syntactically valid JSON before that information is lost.
func scalarEscapes(raw []byte) bool {
	inString := false
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '"':
			inString = !inString
		case '\\':
			if !inString {
				continue
			}
			i++
			if raw[i] != 'u' {
				continue
			}
			u, _ := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
			i += 4
			if u >= 0xdc00 && u <= 0xdfff {
				return false
			}
			if u >= 0xd800 && u <= 0xdbff {
				if len(raw)-i <= 6 || raw[i+1] != '\\' || raw[i+2] != 'u' {
					return false
				}
				low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
				if err != nil || low < 0xdc00 || low > 0xdfff {
					return false
				}
				i += 6
			}
		}
	}
	return true
}

func readBindingValue(d *json.Decoder, depth int) (any, error) {
	if depth > wireDepthLimit {
		return nil, errWireValue
	}
	t, err := d.Token()
	if err != nil {
		return nil, errWireValue
	}
	switch v := t.(type) {
	case nil, bool, string:
		return v, nil
	case json.Number:
		s := v.String()
		if s != "0" && (len(s) == 0 || s[0] < '1' || s[0] > '9') {
			return nil, errWireValue
		}
		for _, c := range s {
			if c < '0' || c > '9' {
				return nil, errWireValue
			}
		}
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return nil, errWireValue
		}
		return n, nil
	case json.Delim:
		switch v {
		case '[':
			a := make([]any, 0)
			for d.More() {
				x, err := readBindingValue(d, depth+1)
				if err != nil {
					return nil, err
				}
				a = append(a, x)
			}
			if end, err := d.Token(); err != nil || end != json.Delim(']') {
				return nil, errWireValue
			}
			return a, nil
		case '{':
			o := make(map[string]any)
			for d.More() {
				key, err := d.Token()
				if err != nil {
					return nil, errWireValue
				}
				k, ok := key.(string)
				if !ok {
					return nil, errWireValue
				}
				if _, exists := o[k]; exists {
					return nil, errWireValue
				}
				x, err := readBindingValue(d, depth+1)
				if err != nil {
					return nil, err
				}
				o[k] = x
			}
			if end, err := d.Token(); err != nil || end != json.Delim('}') {
				return nil, errWireValue
			}
			return o, nil
		}
	}
	return nil, errWireValue
}

// bindingBytes accepts only the representation produced by parseBindingValue.
// In particular it never converts floats, signed integers or arbitrary structs.
func bindingBytes(value any) ([]byte, error) {
	e := bindingEncoder{}
	if err := e.value(value, 1); err != nil {
		return nil, err
	}
	return e.out, nil
}

func bindingDigest(value any) (string, error) {
	body, err := bindingBytes(value)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write([]byte(bindingPrefix))
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil)), nil
}

type bindingEncoder struct{ out []byte }

func (e *bindingEncoder) append(s string) error {
	if len(s) > wireByteLimit-len(e.out) {
		return errWireValue
	}
	e.out = append(e.out, s...)
	return nil
}

func (e *bindingEncoder) text(s string) error {
	if !utf8.ValidString(s) || len(s) > wireByteLimit {
		return errWireValue
	}
	if err := e.append("s" + strconv.Itoa(len(s)) + ":"); err != nil {
		return err
	}
	return e.append(s)
}

func (e *bindingEncoder) value(value any, depth int) error {
	if depth > wireDepthLimit {
		return errWireValue
	}
	switch v := value.(type) {
	case nil:
		return e.append("n")
	case bool:
		if v {
			return e.append("t")
		}
		return e.append("f")
	case uint64:
		return e.append("i" + strconv.FormatUint(v, 10) + ";")
	case string:
		return e.text(v)
	case []any:
		if len(v) > wireByteLimit {
			return errWireValue
		}
		if err := e.append("a" + strconv.Itoa(len(v)) + ":"); err != nil {
			return err
		}
		for _, x := range v {
			if err := e.value(x, depth+1); err != nil {
				return err
			}
		}
	case map[string]any:
		// Even an empty key and null value need four encoded bytes. Bound
		// key inventory before allocation; remaining bytes are checked on append.
		if len(v) > wireByteLimit/4 {
			return errWireValue
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			if !utf8.ValidString(k) || len(k) > wireByteLimit {
				return errWireValue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys) // Go string order is unsigned UTF-8 byte order.
		if err := e.append("o" + strconv.Itoa(len(keys)) + ":"); err != nil {
			return err
		}
		for _, k := range keys {
			if err := e.text(k); err != nil {
				return err
			}
			if err := e.value(v[k], depth+1); err != nil {
				return err
			}
		}
	default:
		return errWireValue
	}
	return nil
}
