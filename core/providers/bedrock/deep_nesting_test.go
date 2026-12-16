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

		chatBody := []byte(`{"deep":` + deep + `,"messages":[{"role":"user","content":"hi"}]}`)
		if got := DetectInvokeRequestType(chatBody, "anthropic.claude-3-5-sonnet-20241022-v2:0"); got != schemas.ResponsesRequest {
			t.Fatalf("depth %d: DetectInvokeRequestType(messages) = %v, want %v", depth, got, schemas.ResponsesRequest)
		}

		embedBody := []byte(`{"deep":` + deep + `,"inputText":"hello"}`)
		if got := DetectInvokeRequestType(embedBody, "amazon.titan-embed-text-v2:0"); got != schemas.EmbeddingRequest {
			t.Fatalf("depth %d: DetectInvokeRequestType(inputText) = %v, want %v", depth, got, schemas.EmbeddingRequest)
		}
	}
}
