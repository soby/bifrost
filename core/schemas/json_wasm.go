//go:build tinygo || wasm

package schemas

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Marshal encodes v to JSON bytes using the standard library.
func Marshal(v interface{}) ([]byte, error) {
	return json.Marshal(v)
}

// MarshalString encodes v to a JSON string using the standard library.
func MarshalString(v interface{}) (string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// MarshalIndent encodes v to indented JSON bytes using the standard library.
func MarshalIndent(v interface{}, prefix, indent string) ([]byte, error) {
	return json.MarshalIndent(v, prefix, indent)
}

// Unmarshal decodes JSON data into v using the standard library.
func Unmarshal(data []byte, v interface{}) error {
	return json.Unmarshal(data, v)
}

// UnmarshalString decodes a JSON string into v using the standard library.
func UnmarshalString(s string, v interface{}) error {
	return json.Unmarshal([]byte(s), v)
}

// UnmarshalUseNumber decodes JSON data into v with numbers as json.Number.
func UnmarshalUseNumber(data []byte, v interface{}) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	rest := data[dec.InputOffset():]
	for len(rest) > 0 && (rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\r' || rest[0] == '\n') {
		rest = rest[1:]
	}
	if len(rest) > 0 {
		return fmt.Errorf("invalid character %q after top-level value", rest[0])
	}
	return nil
}

// Valid reports whether data is a valid JSON encoding.
func Valid(data []byte) bool {
	return json.Valid(data)
}

// HasField reports whether data is a JSON object containing the top-level key.
func HasField(data []byte, key string) bool {
	_, ok, _ := GetRawField(data, key)
	return ok
}

// HasFieldFromString reports whether s is a JSON object containing the top-level key.
func HasFieldFromString(s, key string) bool {
	return HasField([]byte(s), key)
}

// GetRawField extracts the raw JSON bytes of a top-level object field.
func GetRawField(data []byte, key string) ([]byte, bool, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, false, err
	}
	raw, ok := obj[key]
	if !ok {
		return nil, false, nil
	}
	return raw, true, nil
}

// Compact removes insignificant whitespace from JSON-encoded src
// and appends the result to dst.
func Compact(dst *bytes.Buffer, src []byte) error {
	return json.Compact(dst, src)
}

// MarshalSorted encodes v to JSON with map keys sorted alphabetically.
// Use this when deterministic output is needed (e.g., hashing, caching keys).
// Recursively normalizes OrderedMap values to plain maps so json.Marshal sorts keys.
func MarshalSorted(v interface{}) ([]byte, error) {
	normalized := normalizeForSortedMarshal(v)
	return json.Marshal(normalized)
}

// MarshalSortedIndent encodes v to indented JSON with map keys sorted alphabetically.
func MarshalSortedIndent(v interface{}, prefix, indent string) ([]byte, error) {
	normalized := normalizeForSortedMarshal(v)
	return json.MarshalIndent(normalized, prefix, indent)
}

// MarshalSortedNoEscapeHTML encodes v to JSON with map keys sorted alphabetically
// and without escaping HTML characters (<, >, &).
func MarshalSortedNoEscapeHTML(v interface{}) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	out := buf.Bytes()
	if len(out) > 0 && out[len(out)-1] == '\n' {
		out = out[:len(out)-1]
	}
	return out, nil
}

// MarshalSortedIndentNoEscapeHTML encodes v to indented JSON with map keys sorted
// alphabetically and without escaping HTML characters (<, >, &).
func MarshalSortedIndentNoEscapeHTML(v interface{}, prefix, indent string) ([]byte, error) {
	compact, err := MarshalSortedNoEscapeHTML(v)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, compact, prefix, indent); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// MarshalDeeplySorted encodes v to JSON with all map keys sorted alphabetically,
// including nested maps inside OrderedMap and other custom types with MarshalJSON.
// This ensures fully deterministic output for hashing/caching purposes.
// In WASM builds, this is equivalent to MarshalSorted since both normalize recursively.
func MarshalDeeplySorted(v interface{}) ([]byte, error) {
	normalized := normalizeForSortedMarshal(v)
	return json.Marshal(normalized)
}

// normalizeForSortedMarshal recursively converts OrderedMaps and structs to plain maps
// so that json.Marshal will sort their keys (Go 1.12+ sorts map keys).
func normalizeForSortedMarshal(v interface{}) interface{} {
	if v == nil {
		return nil
	}

	switch val := v.(type) {
	case *OrderedMap:
		if val == nil {
			return nil
		}
		result := make(map[string]interface{}, val.Len())
		val.Range(func(k string, v interface{}) bool {
			result[k] = normalizeForSortedMarshal(v)
			return true
		})
		return result
	case OrderedMap:
		result := make(map[string]interface{}, val.Len())
		val.Range(func(k string, v interface{}) bool {
			result[k] = normalizeForSortedMarshal(v)
			return true
		})
		return result
	case map[string]interface{}:
		result := make(map[string]interface{}, len(val))
		for k, v := range val {
			result[k] = normalizeForSortedMarshal(v)
		}
		return result
	case []interface{}:
		result := make([]interface{}, len(val))
		for i, elem := range val {
			result[i] = normalizeForSortedMarshal(elem)
		}
		return result
	default:
		return v
	}
}
