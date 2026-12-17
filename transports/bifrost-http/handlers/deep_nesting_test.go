package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
	"github.com/valyala/fasthttp"
)

func buildDeepJSONObject(depth int) string {
	var b strings.Builder
	b.Grow(depth*6 + 8)
	for i := 0; i < depth; i++ {
		b.WriteString(`{"a":`)
	}
	b.WriteString(`"leaf"`)
	for i := 0; i < depth; i++ {
		b.WriteByte('}')
	}
	return b.String()
}

func TestPrepareChatRequestAndExtraParamsDeepNesting(t *testing.T) {
	for _, depth := range []int{4096, 5000, 9000} {
		deep := buildDeepJSONObject(depth)
		body := []byte(`{"model":"openai/gpt-4o","messages":[{"role":"user","content":"hello"}],"tools":[{"type":"function","function":{"name":"deep_tool","parameters":{"type":"object","properties":{"nested":` + deep + `}}}}],"custom_deep":` + deep + `,"big_seed":18446744073709551616}`)

		ctx := &fasthttp.RequestCtx{}
		ctx.Request.SetBody(body)

		req, base, err := prepareRequest[ChatRequest](ctx, nil, chatParamsKnownFields)
		if err != nil {
			t.Fatalf("depth %d: prepareRequest[ChatRequest] error = %v", depth, err)
		}
		if req.Model != "openai/gpt-4o" {
			t.Fatalf("depth %d: Model = %q, want %q", depth, req.Model, "openai/gpt-4o")
		}
		if len(req.Tools) != 1 || req.Tools[0].Function == nil || req.Tools[0].Function.Name != "deep_tool" {
			t.Fatalf("depth %d: unexpected Tools: %+v", depth, req.Tools)
		}
		if _, ok := base.ExtraParams["custom_deep"]; !ok {
			t.Fatalf("depth %d: custom_deep missing from extracted extra params", depth)
		}
		if num, ok := base.ExtraParams["big_seed"].(json.Number); !ok || num.String() != "18446744073709551616" {
			t.Fatalf("depth %d: big_seed = %T(%v), want json.Number(18446744073709551616)", depth, base.ExtraParams["big_seed"], base.ExtraParams["big_seed"])
		}
		if _, err := schemas.Marshal(base.ExtraParams); err != nil {
			t.Fatalf("depth %d: schemas.Marshal(base.ExtraParams) error = %v", depth, err)
		}

		reencoded, err := schemas.Marshal(req)
		if err != nil {
			t.Fatalf("depth %d: schemas.Marshal(req) error = %v", depth, err)
		}
		if !schemas.Valid(reencoded) {
			t.Fatalf("depth %d: reencoded ChatRequest is not valid JSON", depth)
		}
	}

	// Depth 10,001 exceeds encoding/json's nesting limit and returns the standard invalid-payload error.
	tooDeep := buildDeepJSONObject(10001)
	ctx := &fasthttp.RequestCtx{}
	ctx.Request.SetBody([]byte(`{"model":"openai/gpt-4o","messages":[{"role":"user","content":"hello"}],"custom_deep":` + tooDeep + `}`))
	if _, _, err := prepareRequest[ChatRequest](ctx, nil, chatParamsKnownFields); err == nil {
		t.Fatal("depth 10001: prepareRequest[ChatRequest] succeeded, want error")
	} else if !strings.Contains(err.Error(), "Invalid request payload") {
		t.Fatalf("depth 10001: error = %q, want message containing Invalid request payload", err.Error())
	}
}

func TestMCPClientRequestPreservesPrefilledFields(t *testing.T) {
	var req MCPClientRequest
	req.Name = "preset-client"
	if err := json.Unmarshal([]byte(`{"allow_by_default":true}`), &req); err != nil {
		t.Fatalf("MCPClientRequest Unmarshal error = %v", err)
	}
	if req.Name != "preset-client" || !req.AllowByDefault {
		t.Fatalf("MCPClientRequest = (Name=%q, AllowByDefault=%v), want (preset-client, true)", req.Name, req.AllowByDefault)
	}
}
