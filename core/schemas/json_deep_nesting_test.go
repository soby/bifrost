package schemas

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
)

func nestedArrayJSON(depth int, leaf string) []byte {
	var b strings.Builder
	b.Grow(depth*2 + len(leaf))
	for i := 0; i < depth; i++ {
		b.WriteByte('[')
	}
	b.WriteString(leaf)
	for i := 0; i < depth; i++ {
		b.WriteByte(']')
	}
	return []byte(b.String())
}

func nestedObjectJSON(depth int, leaf string) []byte {
	var b strings.Builder
	b.Grow(depth*6 + len(leaf))
	for i := 0; i < depth; i++ {
		b.WriteString(`{"a":`)
	}
	b.WriteString(leaf)
	for i := 0; i < depth; i++ {
		b.WriteByte('}')
	}
	return []byte(b.String())
}

func TestDeepNestingUnmarshalMarshalValidAndFieldLookup(t *testing.T) {
	for _, depth := range []int{32, 4096, 5000, 9000} {
		t.Run("array_depth_"+strconv.Itoa(depth), func(t *testing.T) {
			data := nestedArrayJSON(depth, `"ok"`)
			if !Valid(data) {
				t.Fatalf("depth %d: Valid = false, want true", depth)
			}

			var decoded any
			if err := Unmarshal(data, &decoded); err != nil {
				t.Fatalf("depth %d: Unmarshal error = %v", depth, err)
			}
			var decodedStr any
			if err := UnmarshalString(string(data), &decodedStr); err != nil {
				t.Fatalf("depth %d: UnmarshalString error = %v", depth, err)
			}
			var decodedNum any
			if err := UnmarshalUseNumber(data, &decodedNum); err != nil {
				t.Fatalf("depth %d: UnmarshalUseNumber error = %v", depth, err)
			}

			reencoded, err := Marshal(decoded)
			if err != nil {
				t.Fatalf("depth %d: Marshal error = %v", depth, err)
			}
			if !bytes.Equal(reencoded, data) {
				t.Fatalf("depth %d: Marshal round-trip mismatch (got %d bytes, want %d)", depth, len(reencoded), len(data))
			}
			reencodedStr, err := MarshalString(decoded)
			if err != nil || reencodedStr != string(data) {
				t.Fatalf("depth %d: MarshalString error = %v, len = %d", depth, err, len(reencodedStr))
			}
			sorted, err := MarshalSorted(decoded)
			if err != nil || !bytes.Equal(sorted, data) {
				t.Fatalf("depth %d: MarshalSorted error = %v, len = %d", depth, err, len(sorted))
			}
		})

		t.Run("object_depth_"+strconv.Itoa(depth), func(t *testing.T) {
			obj := nestedObjectJSON(depth, `1`)
			if !Valid(obj) {
				t.Fatalf("depth %d: Valid(object) = false, want true", depth)
			}
			var decoded map[string]any
			if err := Unmarshal(obj, &decoded); err != nil {
				t.Fatalf("depth %d: Unmarshal(object) error = %v", depth, err)
			}
			reencoded, err := Marshal(decoded)
			if err != nil {
				t.Fatalf("depth %d: Marshal(object) error = %v", depth, err)
			}
			if !bytes.Equal(reencoded, obj) {
				t.Fatalf("depth %d: Marshal(object) round-trip mismatch", depth)
			}
			sorted, err := MarshalSorted(decoded)
			if err != nil || !bytes.Equal(sorted, obj) {
				t.Fatalf("depth %d: MarshalSorted(object) error = %v", depth, err)
			}
			indented, err := MarshalIndent(decoded, "", " ")
			if err != nil || !Valid(indented) {
				t.Fatalf("depth %d: MarshalIndent error = %v", depth, err)
			}
			sortedIndented, err := MarshalSortedIndent(decoded, "", " ")
			if err != nil || !Valid(sortedIndented) {
				t.Fatalf("depth %d: MarshalSortedIndent error = %v", depth, err)
			}
		})
	}
}

func buildNestedMap(depth int) map[string]any {
	cur := map[string]any{"a": 1}
	for i := 1; i < depth; i++ {
		cur = map[string]any{"a": cur}
	}
	return cur
}

func TestDeepNestingStdlibBoundary10000And10001(t *testing.T) {
	// Exact 10,000-level nesting is accepted across every decode, validate,
	// encode, and field-lookup helper.
	for _, tc := range []struct {
		name string
		ok   []byte
		over []byte
	}{
		{"array", nestedArrayJSON(10000, `1`), nestedArrayJSON(10001, `1`)},
		{"object", nestedObjectJSON(10000, `1`), nestedObjectJSON(10001, `1`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !Valid(tc.ok) {
				t.Fatal("depth 10000: Valid = false, want true")
			}
			if Valid(tc.over) {
				t.Fatal("depth 10001: Valid = true, want false")
			}

			var out any
			if err := Unmarshal(tc.ok, &out); err != nil {
				t.Fatalf("depth 10000: Unmarshal error = %v", err)
			}
			if err := Unmarshal(tc.over, &out); err == nil {
				t.Fatal("depth 10001: Unmarshal succeeded, want error")
			}

			var outStr any
			if err := UnmarshalString(string(tc.ok), &outStr); err != nil {
				t.Fatalf("depth 10000: UnmarshalString error = %v", err)
			}
			if err := UnmarshalString(string(tc.over), &outStr); err == nil {
				t.Fatal("depth 10001: UnmarshalString succeeded, want error")
			}

			var outNum any
			if err := UnmarshalUseNumber(tc.ok, &outNum); err != nil {
				t.Fatalf("depth 10000: UnmarshalUseNumber error = %v", err)
			}
			if err := UnmarshalUseNumber(tc.over, &outNum); err == nil {
				t.Fatal("depth 10001: UnmarshalUseNumber succeeded, want error")
			}
		})
	}

	// Marshal accepts depth 10,000 maps and refuses depth 10,001 maps.
	if out, err := Marshal(buildNestedMap(10000)); err != nil || len(out) == 0 {
		t.Fatalf("depth 10000: Marshal(map) = (len=%d, %v), want success", len(out), err)
	}
	if _, err := Marshal(buildNestedMap(10001)); err == nil {
		t.Fatal("depth 10001: Marshal(map) succeeded, want error")
	}

	// GetRawField accepts a target whose total depth is 10,000 and refuses 10,001.
	okWrapped := append(append([]byte(`{"deep":`), nestedObjectJSON(9999, `1`)...), '}')
	if raw, ok, err := GetRawField(okWrapped, "deep"); err != nil || !ok || len(raw) == 0 {
		t.Fatalf("depth 10000: GetRawField(deep) = (len=%d, %v, %v), want success", len(raw), ok, err)
	}
	overWrapped := append(append([]byte(`{"deep":`), nestedObjectJSON(10000, `1`)...), '}')
	if _, _, err := GetRawField(overWrapped, "deep"); err == nil {
		t.Fatal("depth 10001: GetRawField(deep) succeeded, want error")
	}
}

func TestMalformedAndTrailingTokensRejectedAtAllDepths(t *testing.T) {
	for _, payload := range [][]byte{
		[]byte(`{"a":1} {"b":2}`),
		append(nestedArrayJSON(5000, `1`), []byte(` {"trailing":true}`)...),
		append(nestedArrayJSON(5000, `1`)[:5000], []byte(`{"broken":`)...),
	} {
		if Valid(payload) {
			t.Fatalf("malformed payload Valid = true (len=%d)", len(payload))
		}
		var out any
		if err := Unmarshal(payload, &out); err == nil {
			t.Fatalf("malformed payload Unmarshal succeeded (len=%d)", len(payload))
		}
		var numOut any
		if err := UnmarshalUseNumber(payload, &numOut); err == nil {
			t.Fatalf("malformed payload UnmarshalUseNumber succeeded (len=%d)", len(payload))
		}
	}
}

func TestFloatOverflow1e400RejectedAtAllDepths(t *testing.T) {
	for _, depth := range []int{32, 4096, 5000, 9000} {
		data := nestedArrayJSON(depth, `1e400`)
		var out any
		err := Unmarshal(data, &out)
		if err == nil {
			t.Fatalf("depth %d: Unmarshal(1e400) succeeded with %#v, want error", depth, out)
		}
		var outStr any
		if strErr := UnmarshalString(string(data), &outStr); strErr == nil {
			t.Fatalf("depth %d: UnmarshalString(1e400) succeeded, want error", depth)
		}
	}
}

type countingUnmarshaler struct {
	calls int
	value string
}

func (c *countingUnmarshaler) UnmarshalJSON(data []byte) error {
	c.calls++
	return json.Unmarshal(data, &c.value)
}

func TestZeroResetAndPrePopulatedOneDecodeGuarantee(t *testing.T) {
	// 1. Zero-valued struct destination: failed deep decode resets it cleanly to zero.
	deepBadArray := nestedArrayJSON(4097, `1e400`)
	deepBadObj := append(append([]byte(`{"first":"mutated","deep":`), deepBadArray...), '}')
	type doc struct {
		First string `json:"first"`
		Deep  any    `json:"deep"`
	}
	var zeroDoc doc
	if err := Unmarshal(deepBadObj, &zeroDoc); err == nil {
		t.Fatal("zero-valued struct accepted 1e400")
	}
	if zeroDoc.First != "" || zeroDoc.Deep != nil {
		t.Fatalf("zero-valued struct was left mutated after deep failure: %+v", zeroDoc)
	}

	// 2. Pre-populated destination: scan-first ensures only ONE decoder runs
	// (stdlib directly, never sonic followed by stdlib) at both 4,097 and 9,000 levels.
	for _, depth := range []int{4097, 9000} {
		payload := append(append([]byte(`{"first":"updated","deep":`), nestedArrayJSON(depth, `1e400`)...), '}')
		type trackedDoc struct {
			First countingUnmarshaler `json:"first"`
			Deep  any                 `json:"deep"`
		}
		dst := trackedDoc{First: countingUnmarshaler{value: "before"}}
		if err := Unmarshal(payload, &dst); err == nil {
			t.Fatalf("depth %d: pre-populated struct accepted 1e400", depth)
		}
		if dst.First.calls != 1 {
			t.Fatalf("depth %d: UnmarshalJSON called %d times on pre-populated destination, want exactly 1", depth, dst.First.calls)
		}
	}

	// 3. Pre-populated slice destination: scan-first decodes valid deep array cleanly.
	deepGoodArray := nestedArrayJSON(4097, `"leaf"`)
	preSlice := []any{"old"}
	if err := Unmarshal(deepGoodArray, &preSlice); err != nil {
		t.Fatalf("pre-populated slice failed on valid 4097-deep array: %v", err)
	}
	if len(preSlice) != 1 {
		t.Fatalf("pre-populated slice len = %d, want 1", len(preSlice))
	}
}

func TestUnmarshalUseNumberRejectsTrailingTokensWithDescriptiveError(t *testing.T) {
	for _, depth := range []int{4097, 9000} {
		base := nestedObjectJSON(depth, `1`)
		for _, tc := range []struct {
			name     string
			trailing string
		}{
			{"second_object", ` {}`},
			{"trailing_null", ` null`},
			{"trailing_bool", ` true`},
			{"trailing_number", ` 123`},
		} {
			payload := append(append([]byte(nil), base...), []byte(tc.trailing)...)
			var out any
			err := UnmarshalUseNumber(payload, &out)
			if err == nil {
				t.Fatalf("depth %d %s: UnmarshalUseNumber accepted trailing data", depth, tc.name)
			}
			if !strings.Contains(err.Error(), "after top-level value") {
				t.Fatalf("depth %d %s: error = %q, want descriptive after top-level value message", depth, tc.name, err.Error())
			}
		}
		// Whitespace-only suffix remains valid.
		validWithSpace := append(append([]byte(nil), base...), []byte(" \t\r\n")...)
		var okOut any
		if err := UnmarshalUseNumber(validWithSpace, &okOut); err != nil {
			t.Fatalf("depth %d: whitespace-only suffix rejected: %v", depth, err)
		}
	}
}

func TestDeepOrderedMapAndChatRequestCustomUnmarshalers(t *testing.T) {
	for _, depth := range []int{5000, 9000} {
		// Deep JSON inside OrderedMap (custom UnmarshalJSON/MarshalJSON).
		deepObj := nestedObjectJSON(depth, `"v"`)
		var om OrderedMap
		if err := Unmarshal(deepObj, &om); err != nil {
			t.Fatalf("depth %d: OrderedMap Unmarshal error = %v", depth, err)
		}
		out, err := Marshal(&om)
		if err != nil {
			t.Fatalf("depth %d: OrderedMap Marshal error = %v", depth, err)
		}
		if !bytes.Equal(out, deepObj) {
			t.Fatalf("depth %d: OrderedMap round-trip mismatch", depth)
		}

		// Deep JSON inside ChatToolParameters / ChatRequest extra payload.
		reqJSON := append(append([]byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"deep_tool","parameters":{"type":"object","properties":{"x":`), deepObj...), []byte(`}}}}]}`)...)
		var raw map[string]json.RawMessage
		if err := Unmarshal(reqJSON, &raw); err != nil {
			t.Fatalf("depth %d: raw map Unmarshal error = %v", depth, err)
		}
		var req struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
			Tools []ChatTool `json:"tools"`
		}
		if err := Unmarshal(reqJSON, &req); err != nil {
			t.Fatalf("depth %d: ChatTool Unmarshal error = %v", depth, err)
		}
		if req.Model != "gpt-4o" || len(req.Tools) != 1 || req.Tools[0].Function == nil || req.Tools[0].Function.Name != "deep_tool" {
			t.Fatalf("depth %d: unexpected decoded request: %+v", depth, req)
		}
		reencoded, err := Marshal(req)
		if err != nil {
			t.Fatalf("depth %d: ChatTool Marshal error = %v", depth, err)
		}
		if !Valid(reencoded) {
			t.Fatalf("depth %d: reencoded ChatTool is not valid JSON", depth)
		}

		// Deep json.RawMessage field inside a struct.
		rawHolder := struct {
			Payload json.RawMessage `json:"payload"`
		}{Payload: json.RawMessage(deepObj)}
		rawOut, err := Marshal(rawHolder)
		if err != nil {
			t.Fatalf("depth %d: json.RawMessage Marshal error = %v", depth, err)
		}
		if !Valid(rawOut) {
			t.Fatalf("depth %d: reencoded json.RawMessage is not valid JSON", depth)
		}
	}
}

func TestGetRawFieldMissingKeyAndDeepValueParity(t *testing.T) {
	for _, depth := range []int{32, 4096, 5000, 9000} {
		deepVal := string(nestedObjectJSON(depth, `"leaf"`))
		payload := []byte(`{"deep":` + deepVal + `}`)

		if raw, ok, err := GetRawField(payload, "missing"); err != nil || ok || raw != nil {
			t.Fatalf("depth %d: GetRawField(missing) = (%q, %v, %v), want (nil, false, nil)", depth, string(raw), ok, err)
		}
		if HasField(payload, "missing") {
			t.Fatalf("depth %d: HasField(missing) = true, want false", depth)
		}
		if HasFieldFromString(string(payload), "missing") {
			t.Fatalf("depth %d: HasFieldFromString(missing) = true, want false", depth)
		}
		if !HasField(payload, "deep") {
			t.Fatalf("depth %d: HasField(deep) = false, want true", depth)
		}
		if !HasFieldFromString(string(payload), "deep") {
			t.Fatalf("depth %d: HasFieldFromString(deep) = false, want true", depth)
		}
		if raw, ok, err := GetRawField(payload, "deep"); err != nil || !ok || len(raw) != len(deepVal) {
			t.Fatalf("depth %d: GetRawField(deep) = (len=%d, %v, %v), want (len=%d, true, nil)", depth, len(raw), ok, err, len(deepVal))
		}
	}
}

func TestUnmarshalUseNumberOverflowParity(t *testing.T) {
	for _, depth := range []int{32, 4096, 5000, 9000} {
		payload := nestedObjectJSON(depth, "1e400")
		var numVal interface{}
		if err := UnmarshalUseNumber(payload, &numVal); err != nil {
			t.Fatalf("depth %d: UnmarshalUseNumber(1e400) error = %v, want nil (json.Number preserves overflow literal on both paths)", depth, err)
		}
	}
}

func TestUnmarshalUseNumberPreservesBigIntAtDepth(t *testing.T) {
	for _, depth := range []int{32, 4096, 5000, 9000} {
		payload := append(append([]byte(`{"seed":18446744073709551616,"deep":`), nestedObjectJSON(depth, `1`)...), '}')
		var decoded map[string]any
		if err := UnmarshalUseNumber(payload, &decoded); err != nil {
			t.Fatalf("depth %d: UnmarshalUseNumber error = %v", depth, err)
		}
		num, ok := decoded["seed"].(json.Number)
		if !ok || num.String() != "18446744073709551616" {
			t.Fatalf("depth %d: seed = %T(%v), want json.Number(18446744073709551616)", depth, decoded["seed"], decoded["seed"])
		}
	}
}

func TestDeepTypeMismatchLeavesZeroDestinationEmpty(t *testing.T) {
	type target struct {
		First string `json:"first"`
		Deep  int    `json:"deep"`
	}
	payload := append(append([]byte(`{"first":"populated","deep":`), nestedObjectJSON(5000, `1`)...), '}')
	var dst target
	if err := Unmarshal(payload, &dst); err == nil {
		t.Fatal("Unmarshal accepted object into int field at depth 5000, want error")
	}
	if dst.First != "" || dst.Deep != 0 {
		t.Fatalf("zero-valued destination left partially populated on type mismatch: %+v", dst)
	}
}

func TestExceedsNestingDepthSkipsEscapedStrings(t *testing.T) {
	// Escaped quotes and backslashes inside strings must not trigger false positives.
	inString := `{"text":"` + strings.Repeat(`\\\"[[[`, 2000) + `"}`
	if exceedsNestingDepth([]byte(inString), 10) {
		t.Fatal("brackets inside escaped string triggered exceedsNestingDepth([]byte)")
	}
	if exceedsNestingDepth(inString, 10) {
		t.Fatal("brackets inside escaped string triggered exceedsNestingDepth(string)")
	}
	// Real nesting after a string ending in an escaped backslash must still be detected.
	afterEscapedBackslash := `{"text":"end\\","deep":` + string(nestedArrayJSON(12, `1`)) + `}`
	if !exceedsNestingDepth([]byte(afterEscapedBackslash), 10) {
		t.Fatal("real nesting after escaped backslash missed by exceedsNestingDepth([]byte)")
	}
	if !exceedsNestingDepth(afterEscapedBackslash, 10) {
		t.Fatal("real nesting after escaped backslash missed by exceedsNestingDepth(string)")
	}
}

func TestMarshalSortedNoEscapeHTMLDeepParity(t *testing.T) {
	for _, depth := range []int{32, 5000, 9000} {
		payload := nestedObjectJSON(depth, `"<tag>a&b</tag>"`)
		var decoded interface{}
		if err := Unmarshal(payload, &decoded); err != nil {
			t.Fatalf("depth %d: Unmarshal error = %v", depth, err)
		}
		out, err := MarshalSortedNoEscapeHTML(decoded)
		if err != nil {
			t.Fatalf("depth %d: MarshalSortedNoEscapeHTML error = %v", depth, err)
		}
		if !strings.Contains(string(out), `"<tag>a&b</tag>"`) {
			t.Fatalf("depth %d: HTML characters were escaped unexpectedly", depth)
		}
	}
}

func BenchmarkUnmarshalShallowHotPath(b *testing.B) {
	for _, size := range []struct {
		name  string
		bytes int
	}{
		{"8KiB", 8 << 10},
		{"64KiB", 64 << 10},
		{"1MiB", 1 << 20},
	} {
		payload := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"` + strings.Repeat("a", size.bytes) + `"}]}`)
		b.Run("sonic_"+size.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var out struct {
					Model    string `json:"model"`
					Messages []struct {
						Role    string `json:"role"`
						Content string `json:"content"`
					} `json:"messages"`
				}
				if err := sonic.Unmarshal(payload, &out); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("schemas_"+size.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var out struct {
					Model    string `json:"model"`
					Messages []struct {
						Role    string `json:"role"`
						Content string `json:"content"`
					} `json:"messages"`
				}
				if err := Unmarshal(payload, &out); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkUnmarshalResponsesResponseHotPath(b *testing.B) {
	for _, size := range []struct {
		name  string
		bytes int
	}{
		{"8KiB", 8 << 10},
		{"128KiB", 128 << 10},
		{"1MiB", 1 << 20},
	} {
		payload := []byte(`{"id":"resp_1","created_at":1700000000,"output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"` + strings.Repeat("a", size.bytes) + `"}]}]}`)
		b.Run("sonic_alias_"+size.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				type alias BifrostResponsesResponse
				var out alias
				if err := sonic.Unmarshal(payload, &out); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("schemas_"+size.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var out BifrostResponsesResponse
				if err := Unmarshal(payload, &out); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
