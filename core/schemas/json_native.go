//go:build !tinygo && !wasm

package schemas

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/bytedance/sonic/decoder"
)

// onDepthScan is an optional package-global test hook invoked when
// exceedsNestingDepth runs. Tests that set it must not call t.Parallel.
var onDepthScan func()

// sonicMaxDecodeDepth is the maximum container nesting depth that sonic accepts
// across both objects and arrays without hitting its internal recursion limit
// (MAX_RECURSE = 4096: sonic refuses object nesting at depth 4,096 and array
// nesting at depth 4,097). Payloads shorter than minDeepJSONBytes cannot reach
// depth 4,096 and skip the fallback depth scan.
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
// when input nesting exceeds sonic's recursion limit (objects fail at depth
// 4,096 and arrays fail at depth 4,097).
//
// For zero-valued destinations (the normal case), sonic runs first with zero
// pre-scan cost; only when sonic returns a syntax error on an input long enough
// to exceed depth 4,095 does it scan depth and, if deep, decode with
// encoding/json into a fresh zero value and swap it in on success (or reset v
// to zero on error). Type mismatches from sonic (such as string-first union
// decoders probing a non-string value) return immediately without scanning.
// For pre-populated destinations, inputs long enough to exceed depth 4,095 are
// scanned first so only one decoder runs against the destination.
//
// Minor path differences when falling back from sonic to encoding/json:
//   - Raw control characters or literal tabs inside strings: accepted by sonic,
//     rejected by encoding/json.
//   - Invalid UTF-8 in strings: kept as raw bytes by sonic, replaced with U+FFFD
//     by encoding/json.
//   - Type mismatch after sonic hits its recursion limit: fallback resets a
//     zero-valued destination to zero and returns *json.UnmarshalTypeError.
//     Type mismatches reported by sonic before hitting its recursion limit keep
//     sonic's partial result and error without scanning.
//   - GetRawField on duplicate top-level keys with a deep target: sonic returns
//     the first match; fallback returns the last match (matching Unmarshal).
//   - Marshal* fallback (> 2,048 map depth / > 4,096 slice depth): encoding/json
//     sorts map keys, escapes U+2028/U+2029, replaces invalid UTF-8, and
//     compacts json.Marshaler output.
func Unmarshal(data []byte, v interface{}) error {
	return unmarshalWithFallback(data, v, sonic.Unmarshal, json.Unmarshal)
}

// UnmarshalString decodes a JSON string into v with the same deep-nesting
// fallback semantics as Unmarshal.
func UnmarshalString(s string, v interface{}) error {
	return unmarshalWithFallback(s, v, sonic.UnmarshalString, func(in string, dst interface{}) error {
		return json.Unmarshal([]byte(in), dst)
	})
}

// UnmarshalUseNumber decodes JSON data into v with numbers decoded as
// json.Number, falling back to encoding/json when input nesting exceeds sonic's
// recursion limit (objects fail at depth 4,096 and arrays fail at depth 4,097).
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
// falling back to encoding/json when the target value exceeds sonic's
// 4,096-level recursion limit.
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
// top-level key, falling back to encoding/json when the target value exceeds
// sonic's 4,096-level recursion limit.
func HasFieldFromString(s, key string) bool {
	node, err := sonic.GetFromString(s, key)
	if err == nil {
		return node.Exists()
	}
	if errors.Is(err, ast.ErrNotExist) {
		return false
	}
	if len(s) >= minDeepJSONBytes && exceedsNestingDepth(s, sonicMaxDecodeDepth) {
		_, ok, _ := getRawFieldStd([]byte(s), key)
		return ok
	}
	return false
}

// GetRawField extracts the raw JSON bytes of a top-level object field, falling
// back to encoding/json when the target value exceeds sonic's 4,096-level
// recursion limit.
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

func unmarshalWithFallback[T ~[]byte | ~string](
	data T,
	v interface{},
	sonicFn func(T, interface{}) error,
	stdFn func(T, interface{}) error,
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
	if err != nil && isSonicSyntaxError(err) && len(data) >= minDeepJSONBytes && exceedsNestingDepth(data, sonicMaxDecodeDepth) {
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

func isSonicSyntaxError(err error) bool {
	var syntaxErr decoder.SyntaxError
	if errors.As(err, &syntaxErr) {
		return true
	}
	var syntaxPtr *decoder.SyntaxError
	return errors.As(err, &syntaxPtr)
}

func unmarshalStdUseNumber(data []byte, v interface{}) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	// Match json.Unmarshal: reject any non-whitespace trailing data after the root value.
	rest := trimJSONSpace(data[dec.InputOffset():])
	if len(rest) > 0 {
		return fmt.Errorf("invalid character %q after top-level value", rest[0])
	}
	return nil
}

func trimJSONSpace(data []byte) []byte {
	i := 0
	for i < len(data) {
		switch data[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return data[i:]
		}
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
// nesting depth strictly greater than limit. Allocation-free single pass that
// jumps across quoted strings with IndexByte.
func exceedsNestingDepth[T ~[]byte | ~string](data T, limit int) bool {
	if onDepthScan != nil {
		onDepthScan()
	}
	depth := 0
	for i := 0; i < len(data); {
		switch data[i] {
		case '"':
			i++
			for {
				rel := indexQuote(data, i)
				if rel < 0 {
					return false
				}
				j := i + rel
				bs := 0
				for k := j - 1; k >= i && data[k] == '\\'; k-- {
					bs++
				}
				i = j + 1
				if bs&1 == 0 {
					break
				}
			}
		case '{', '[':
			depth++
			if depth > limit {
				return true
			}
			i++
		case '}', ']':
			if depth > 0 {
				depth--
			}
			i++
		default:
			i++
		}
	}
	return false
}

func indexQuote[T ~[]byte | ~string](data T, from int) int {
	// Named byte/string types (such as json.RawMessage) do not match plain []byte
	// or string and fall through to the byte loop below; all callers pass plain
	// []byte or string.
	switch s := any(data).(type) {
	case []byte:
		return bytes.IndexByte(s[from:], '"')
	case string:
		return strings.IndexByte(s[from:], '"')
	default:
		for i := from; i < len(data); i++ {
			if data[i] == '"' {
				return i - from
			}
		}
		return -1
	}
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
