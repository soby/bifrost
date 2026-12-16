package anthropic

import (
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/maximhq/bifrost/core/schemas"
)

func BenchmarkUnmarshalAnthropicMessageRequestHotPath(b *testing.B) {
	for _, size := range []struct {
		name  string
		bytes int
	}{
		{"8KiB", 8 << 10},
		{"128KiB", 128 << 10},
		{"1MiB", 1 << 20},
	} {
		part := strings.Repeat("a", size.bytes/3)
		payload := []byte(`{"model":"claude-sonnet-4-5-20250929","max_tokens":1024,"messages":[` +
			`{"role":"user","content":[{"type":"text","text":"` + part + `"}]},` +
			`{"role":"assistant","content":[{"type":"text","text":"` + part + `"}]},` +
			`{"role":"user","content":[{"type":"text","text":"` + part + `"}]}]}`)
		b.Run("sonic_"+size.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var out AnthropicMessageRequest
				if err := sonic.Unmarshal(payload, &out); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("schemas_"+size.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var out AnthropicMessageRequest
				if err := schemas.Unmarshal(payload, &out); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
