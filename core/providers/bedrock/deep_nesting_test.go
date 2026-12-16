package bedrock

import (
	"strings"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
)

func buildDeepBedrockObject(depth int) string {
	var b strings.Builder
	b.Grow(depth*6 + 8)
	for i := 0; i < depth; i++ {
		b.WriteString(`{"a":`)
	}
	b.WriteString(`1`)
	for i := 0; i < depth; i++ {
		b.WriteByte('}')
	}
	return b.String()
}

func TestDetectInvokeRequestTypeDeepNesting(t *testing.T) {
	for _, depth := range []int{5000, 9000} {
		deep := buildDeepBedrockObject(depth)

		// The target field "messages" itself is nested past sonic's 4,096 limit.
		chatBody := []byte(`{"messages":[{"role":"user","content":[{"type":"tool_use","id":"call_1","name":"deep","input":` + deep + `}]}]}`)
		if got := DetectInvokeRequestType(chatBody, "anthropic.claude-3-5-sonnet-20241022-v2:0"); got != schemas.ResponsesRequest {
			t.Fatalf("depth %d: DetectInvokeRequestType(deep messages target) = %v, want %v", depth, got, schemas.ResponsesRequest)
		}

		// Direct BedrockInvokeRequest unmarshal with deep nested tool input.
		var req BedrockInvokeRequest
		if err := schemas.Unmarshal(chatBody, &req); err != nil {
			t.Fatalf("depth %d: BedrockInvokeRequest Unmarshal error = %v", depth, err)
		}
		if len(req.Messages) != 1 {
			t.Fatalf("depth %d: len(Messages) = %d, want 1", depth, len(req.Messages))
		}
	}
}
