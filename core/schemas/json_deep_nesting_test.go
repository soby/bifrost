package schemas

import (
	"bytes"
	"encoding/json"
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
		t.Run("array_depth_"+string(rune('0'+depth/1000)), func(t *testing.T) {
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

		t.Run("object_depth_"+string(rune('0'+depth/1000)), func(t *testing.T) {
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

			// Top-level field lookups past a deeply nested sibling field.
			wrapped := append(append([]byte(`{"deep":`), obj...), []byte(`,"usage":{"prompt_tokens":7},"error":{"message":"boom"}}`)...)
			if !HasField(wrapped, "usage") || !HasFieldFromString(string(wrapped), "error") {
				t.Fatalf("depth %d: HasField missed field past deep sibling", depth)
			}
			if HasField(wrapped, "missing") {
				t.Fatalf("depth %d: HasField reported absent field", depth)
			}
			raw, exists, err := GetRawField(wrapped, "usage")
			if err != nil || !exists || string(raw) != `{"prompt_tokens":7}` {
				t.Fatalf("depth %d: GetRawField = (%q, %v, %v)", depth, string(raw), exists, err)
			}
		})
	}
}

func TestDeepNestingOverStdlibLimitReturnsError(t *testing.T) {
	tooDeep := nestedArrayJSON(10001, `1`)
	if Valid(tooDeep) {
		t.Fatal("depth 10001: Valid = true, want false")
	}
	var out any
	if err := Unmarshal(tooDeep, &out); err == nil {
		t.Fatal("depth 10001: Unmarshal succeeded, want error")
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

func TestFloatOverflow1e400PolicyConsistentAcrossDepths(t *testing.T) {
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

func TestZeroAndPrePopulatedDestinationsOnDeepFailure(t *testing.T) {
	// 4,097 nested arrays ending in 1e400 inside a map/object/slice payload.
	deepBadArray := nestedArrayJSON(4097, `1e400`)
	deepBadObj := append(append([]byte(`{"first":"mutated","deep":`), deepBadArray...), '}')

	// 1. Zero-valued struct destination: failed deep decode leaves it cleanly zero.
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

	// 2. Pre-populated map destination: scan-first ensures only one decoder runs
	// (stdlib directly, never sonic followed by stdlib).
	preMap := map[string]any{"keep": "original"}
	if err := Unmarshal(deepBadObj, &preMap); err == nil {
		t.Fatal("pre-populated map accepted 1e400")
	}
	if preMap["keep"] != "original" {
		t.Fatalf("pre-populated map lost existing key: %+v", preMap)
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

	// 4. Pre-populated pointer destination: scan-first handles deep error cleanly.
	existing := "before"
	prePtr := &existing
	type ptrDoc struct {
		First *string `json:"first"`
		Deep  any     `json:"deep"`
	}
	pd := ptrDoc{First: prePtr}
	if err := Unmarshal(deepBadObj, &pd); err == nil {
		t.Fatal("pre-populated pointer struct accepted 1e400")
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
		payload := []byte(`{"deep":` + deepVal + `,"present":{"k":1}}`)

		if raw, ok, err := GetRawField(payload, "missing"); err != nil || ok || raw != nil {
			t.Fatalf("depth %d: GetRawField(missing) = (%q, %v, %v), want (nil, false, nil)", depth, string(raw), ok, err)
		}
		if HasField(payload, "missing") {
			t.Fatalf("depth %d: HasField(missing) = true, want false", depth)
		}
		if HasFieldFromString(string(payload), "missing") {
			t.Fatalf("depth %d: HasFieldFromString(missing) = true, want false", depth)
		}
		if raw, ok, err := GetRawField(payload, "present"); err != nil || !ok || string(raw) != `{"k":1}` {
			t.Fatalf("depth %d: GetRawField(present) = (%q, %v, %v), want (`{\"k\":1}`, true, nil)", depth, string(raw), ok, err)
		}
		if raw, ok, err := GetRawField(payload, "deep"); err != nil || !ok || len(raw) != len(deepVal) {
			t.Fatalf("depth %d: GetRawField(deep) = (len=%d, %v, %v), want (len=%d, true, nil)", depth, len(raw), ok, err, len(deepVal))
		}
	}
}

func TestUnmarshalUseNumberPolicyParity(t *testing.T) {
	for _, depth := range []int{32, 4096, 5000, 9000} {
		payload := nestedObjectJSON(depth, "1e400")
		var numVal interface{}
		if err := UnmarshalUseNumber(payload, &numVal); err != nil {
			t.Fatalf("depth %d: UnmarshalUseNumber(1e400) error = %v, want nil (json.Number preserves overflow literal on both paths)", depth, err)
		}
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
