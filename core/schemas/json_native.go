//go:build !tinygo && !wasm

package schemas

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
)

// sonicMaxDecodeDepth is the maximum container nesting depth that sonic accepts
// without hitting its internal recursion table limit (MAX_RECURSE = 4096, which
// rejects at depth 4096). Payloads shorter than minDeepJSONBytes cannot reach
// depth 4096 and skip the fallback depth scan altogether.
const (
	sonicMaxDecodeDepth = 4095
	minDeepJSONBytes    = 2 * (sonicMaxDecodeDepth + 1)
)

var (
	sonicUseNumber          = sonic.Config{UseNumber: true}.Froze()
	sonicSortedNoEscapeHTML = sonic.Config{SortMapKeys: true}.Froze()
)

// Marshal encodes v to JSON bytes using sonic, falling back to encoding/json
// when value nesting exceeds sonic's encoder stack limit.
func Marshal(v interface{}) ([]byte, error) {
	data, err := sonic.Marshal(v)
	if err != nil && isMarshalNestingError(err) {
		return marshalStdNoEscapeHTML(v)
	}
	return data, err
}

// MarshalString encodes v to a JSON string using sonic, falling back to
// encoding/json when value nesting exceeds sonic's encoder stack limit.
func MarshalString(v interface{}) (string, error) {
	s, err := sonic.MarshalString(v)
	if err != nil && isMarshalNestingError(err) {
		data, stdErr := marshalStdNoEscapeHTML(v)
		if stdErr != nil {
			return "", stdErr
		}
		return string(data), nil
	}
	return s, err
}

// MarshalIndent encodes v to indented JSON bytes using sonic, falling back to
// encoding/json when value nesting exceeds sonic's encoder stack limit.
func MarshalIndent(v interface{}, prefix, indent string) ([]byte, error) {
	data, err := sonic.MarshalIndent(v, prefix, indent)
	if err != nil && isMarshalNestingError(err) {
		return marshalIndentStdNoEscapeHTML(v, prefix, indent)
	}
	return data, err
}

// Unmarshal decodes JSON data into v using sonic, falling back to encoding/json
// when input nesting exceeds sonic's 4,096-level recursion limit.
//
// For zero-valued destinations (the normal case), sonic runs first with zero
// pre-scan cost; on failure with deep input, encoding/json decodes into a fresh
// zero value and swaps it in on success (or resets v to zero on error).
// For pre-populated destinations, inputs long enough to exceed depth 4,096 are
// scanned first so only one decoder runs and partial mutation never occurs.
func Unmarshal(data []byte, v interface{}) error {
	return unmarshalWithFallback(data, v, sonic.Unmarshal, json.Unmarshal)
}

// UnmarshalString decodes a JSON string into v with the same deep-nesting
// fallback semantics as Unmarshal.
func UnmarshalString(s string, v interface{}) error {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Ptr || rv.IsNil() {
		return sonic.UnmarshalString(s, v)
	}
	elem := rv.Elem()
	if !elem.IsZero() {
		if len(s) >= minDeepJSONBytes && exceedsNestingDepthString(s, sonicMaxDecodeDepth) {
			return json.Unmarshal([]byte(s), v)
		}
		return sonic.UnmarshalString(s, v)
	}
	err := sonic.UnmarshalString(s, v)
	if err != nil && len(s) >= minDeepJSONBytes && exceedsNestingDepthString(s, sonicMaxDecodeDepth) {
		fresh := reflect.New(elem.Type())
		if stdErr := json.Unmarshal([]byte(s), fresh.Interface()); stdErr != nil {
			elem.SetZero()
			return stdErr
		}
		elem.Set(fresh.Elem())
		return nil
	}
	return err
}

// UnmarshalUseNumber decodes JSON data into v with numbers decoded as
// json.Number, falling back to encoding/json on inputs deeper than sonic's
// 4,096-level recursion limit.
func UnmarshalUseNumber(data []byte, v interface{}) error {
	return unmarshalWithFallback(data, v, sonicUseNumber.Unmarshal, unmarshalStdUseNumber)
}

// Valid reports whether data is a valid JSON encoding, falling back to
// encoding/json when input nesting exceeds sonic's 4,096-level limit.
func Valid(data []byte) bool {
	if sonic.Valid(data) {
		return true
	}
	if len(data) >= minDeepJSONBytes && exceedsNestingDepth(data, sonicMaxDecodeDepth) {
		return json.Valid(data)
	}
	return false
}

// HasField reports whether data is a JSON object containing the top-level key,
// falling back to encoding/json when sibling fields exceed sonic's 4,096-level
// skipper limit.
func HasField(data []byte, key string) bool {
	node, err := sonic.Get(data, key)
	if err == nil {
		return node.Exists()
	}
	if errors.Is(err, ast.ErrNotExist) {
		return false
	}
	if len(data) >= minDeepJSONBytes && exceedsNestingDepth(data, sonicMaxDecodeDepth) {
		_, ok, _ := getRawFieldStd(data, key)
		return ok
	}
	return false
}

// HasFieldFromString reports whether s is a JSON object containing the
// top-level key, falling back to encoding/json on deeply nested inputs.
func HasFieldFromString(s, key string) bool {
	node, err := sonic.GetFromString(s, key)
	if err == nil {
		return node.Exists()
	}
	if errors.Is(err, ast.ErrNotExist) {
		return false
	}
	if len(s) >= minDeepJSONBytes && exceedsNestingDepthString(s, sonicMaxDecodeDepth) {
		_, ok, _ := getRawFieldStd([]byte(s), key)
		return ok
	}
	return false
}

// GetRawField extracts the raw JSON bytes of a top-level object field, falling
// back to encoding/json when sibling fields exceed sonic's 4,096-level limit.
func GetRawField(data []byte, key string) ([]byte, bool, error) {
	node, err := sonic.Get(data, key)
	if err == nil {
		if !node.Exists() {
			return nil, false, nil
		}
		raw, rawErr := node.Raw()
		if rawErr != nil {
			return nil, false, rawErr
		}
		return []byte(raw), true, nil
	}
	if errors.Is(err, ast.ErrNotExist) {
		return nil, false, nil
	}
	if len(data) >= minDeepJSONBytes && exceedsNestingDepth(data, sonicMaxDecodeDepth) {
		return getRawFieldStd(data, key)
	}
	return nil, false, err
}

func getRawFieldStd(data []byte, key string) ([]byte, bool, error) {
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

func unmarshalWithFallback(
	data []byte,
	v interface{},
	sonicFn func([]byte, interface{}) error,
	stdFn func([]byte, interface{}) error,
) error {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Ptr || rv.IsNil() {
		return sonicFn(data, v)
	}
	elem := rv.Elem()
	if !elem.IsZero() {
		if len(data) >= minDeepJSONBytes && exceedsNestingDepth(data, sonicMaxDecodeDepth) {
			return stdFn(data, v)
		}
		return sonicFn(data, v)
	}
	err := sonicFn(data, v)
	if err != nil && len(data) >= minDeepJSONBytes && exceedsNestingDepth(data, sonicMaxDecodeDepth) {
		fresh := reflect.New(elem.Type())
		if stdErr := stdFn(data, fresh.Interface()); stdErr != nil {
			elem.SetZero()
			return stdErr
		}
		elem.Set(fresh.Elem())
		return nil
	}
	return err
}

func unmarshalStdUseNumber(data []byte, v interface{}) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	// Match json.Unmarshal: reject trailing tokens after the root value.
	var trailing struct{}
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return &json.SyntaxError{Offset: dec.InputOffset()}
		}
		return err
	}
	return nil
}

func isMarshalNestingError(err error) bool {
	var unsupported *json.UnsupportedValueError
	if errors.As(err, &unsupported) && unsupported.Str == "Value nesting too deep" {
		return true
	}
	// sonic validates json.Marshaler / json.RawMessage output with its own
	// 4,096-level syntax checker and wraps depth failures in Error_marshaler.
	// Falling back to encoding/json accepts valid deep output (up to stdlib's
	// 10,000-level bound) while still rejecting genuinely invalid JSON.
	return strings.HasPrefix(err.Error(), "invalid Marshaler output json syntax at ")
}

func marshalStdNoEscapeHTML(v interface{}) ([]byte, error) {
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

func marshalIndentStdNoEscapeHTML(v interface{}, prefix, indent string) ([]byte, error) {
	compact, err := marshalStdNoEscapeHTML(v)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, compact, prefix, indent); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// exceedsNestingDepth reports whether data contains an unquoted JSON container
// nesting depth strictly greater than limit. Allocation-free single pass.
func exceedsNestingDepth(data []byte, limit int) bool {
	depth := 0
	inString := false
	escaped := false
	for _, b := range data {
		if inString {
			if escaped {
				escaped = false
			} else if b == '\\' {
				escaped = true
			} else if b == '"' {
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			inString = true
		case '{', '[':
			depth++
			if depth > limit {
				return true
			}
		case '}', ']':
			if depth > 0 {
				depth--
			}
		}
	}
	return false
}

func exceedsNestingDepthString(s string, limit int) bool {
	depth := 0
	inString := false
	escaped := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if inString {
			if escaped {
				escaped = false
			} else if b == '\\' {
				escaped = true
			} else if b == '"' {
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			inString = true
		case '{', '[':
			depth++
			if depth > limit {
				return true
			}
		case '}', ']':
			if depth > 0 {
				depth--
			}
		}
	}
	return false
}

// Compact removes insignificant whitespace from JSON-encoded src
// and appends the result to dst.
func Compact(dst *bytes.Buffer, src []byte) error {
	return json.Compact(dst, src)
}

// MarshalSorted encodes v to JSON with map keys sorted alphabetically.
// Use this when deterministic output is needed (e.g., hashing, caching keys).
// Uses sonic.ConfigStd which has SortMapKeys enabled, falling back to
// encoding/json when value nesting exceeds sonic's encoder stack limit.
func MarshalSorted(v interface{}) ([]byte, error) {
	data, err := sonic.ConfigStd.Marshal(v)
	if err != nil && isMarshalNestingError(err) {
		return json.Marshal(v)
	}
	return data, err
}

// MarshalSortedIndent encodes v to indented JSON with map keys sorted alphabetically.
func MarshalSortedIndent(v interface{}, prefix, indent string) ([]byte, error) {
	data, err := sonic.ConfigStd.MarshalIndent(v, prefix, indent)
	if err != nil && isMarshalNestingError(err) {
		return json.MarshalIndent(v, prefix, indent)
	}
	return data, err
}

// MarshalSortedNoEscapeHTML encodes v to JSON with map keys sorted alphabetically
// and without escaping HTML characters (<, >, &). Falls back to encoding/json
// (which also sorts map keys) when value nesting exceeds sonic's encoder limit.
func MarshalSortedNoEscapeHTML(v interface{}) ([]byte, error) {
	data, err := sonicSortedNoEscapeHTML.Marshal(v)
	if err != nil && isMarshalNestingError(err) {
		return marshalStdNoEscapeHTML(v)
	}
	return data, err
}

// MarshalSortedIndentNoEscapeHTML encodes v to indented JSON with map keys sorted
// alphabetically and without escaping HTML characters (<, >, &).
func MarshalSortedIndentNoEscapeHTML(v interface{}, prefix, indent string) ([]byte, error) {
	data, err := sonicSortedNoEscapeHTML.MarshalIndent(v, prefix, indent)
	if err != nil && isMarshalNestingError(err) {
		return marshalIndentStdNoEscapeHTML(v, prefix, indent)
	}
	return data, err
}

// ConvertViaJSON converts src to type T via JSON round-trip using sorted marshaling.
// Use as fallback when direct type assertion fails (e.g., map[string]interface{} from JSON).
func ConvertViaJSON[T any](src interface{}) (T, error) {
	var zero T
	data, err := MarshalSorted(src)
	if err != nil {
		return zero, err
	}
	var result T
	if err := Unmarshal(data, &result); err != nil {
		return zero, err
	}
	return result, nil
}

// MarshalDeeplySorted encodes v to JSON with all map keys sorted alphabetically,
// including nested maps inside OrderedMap and other custom types with MarshalJSON.
// This ensures fully deterministic output for hashing/caching purposes.
//
// Unlike MarshalSorted which relies on sonic's SortMapKeys (which doesn't affect
// types with custom MarshalJSON like OrderedMap), this function first normalizes
// the entire structure to plain maps, then marshals with sorted keys.
func MarshalDeeplySorted(v interface{}) ([]byte, error) {
	normalized := normalizeForSortedMarshal(v)
	return MarshalSorted(normalized)
}

// normalizeForSortedMarshal recursively converts OrderedMaps and structs to plain maps
// so that sorted marshaling will sort all keys deterministically.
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
		// Intentional round-trip: converts structs with custom MarshalJSON into plain
		// maps so sorted marshaling can sort all keys. Cannot use sjson since input is a Go struct.
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Ptr {
			if rv.IsNil() {
				return nil
			}
			rv = rv.Elem()
		}
		if rv.Kind() == reflect.Struct {
			// Marshal struct to JSON, then unmarshal to map for normalization
			data, err := Marshal(v)
			if err != nil {
				return v
			}
			var m map[string]interface{}
			if err := Unmarshal(data, &m); err != nil {
				return v
			}
			// Recursively normalize the resulting map
			return normalizeForSortedMarshal(m)
		}
		return v
	}
}
