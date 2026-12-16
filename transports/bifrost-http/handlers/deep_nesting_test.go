package handlers

import (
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
	for _, depth := range []int{5000, 9000} {
		deep := buildDeepJSONObject(depth)
		body := []byte(`{"model":"openai/gpt-4o","messages":[{"role":"user","content":"hello"}],"tools":[{"type":"function","function":{"name":"deep_tool","parameters":{"type":"object","properties":{"nested":` + deep + `}}}}],"custom_deep":` + deep + `}`)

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
}
