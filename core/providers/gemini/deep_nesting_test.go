package gemini

import (
	"strings"
	"testing"
	"time"

	"github.com/maximhq/bifrost/core/schemas"
)

func TestGeminiDecodersPreservePrefilledFields(t *testing.T) {
	// 1. GeminiGenerationRequest preserves omitted model and json:"-" internal flags.
	req := GeminiGenerationRequest{
		Model:         "path-model",
		Stream:        true,
		IsCountTokens: true,
	}
	if err := schemas.Unmarshal([]byte(`{"contents":[],"generation_config":{"max_output_tokens":10}}`), &req); err != nil {
		t.Fatalf("GeminiGenerationRequest Unmarshal error = %v", err)
	}
	if req.Model != "path-model" || !req.Stream || !req.IsCountTokens || req.GenerationConfig.MaxOutputTokens != 10 {
		t.Fatalf("GeminiGenerationRequest = (Model=%q, Stream=%v, IsCountTokens=%v, MaxOutputTokens=%d), want (path-model, true, true, 10)",
			req.Model, req.Stream, req.IsCountTokens, req.GenerationConfig.MaxOutputTokens)
	}

	// 2. FunctionCallingConfig preserves prefilled Mode.
	fcc := FunctionCallingConfig{Mode: FunctionCallingConfigModeAny}
	if err := schemas.Unmarshal([]byte(`{"allowed_function_names":["lookup"]}`), &fcc); err != nil {
		t.Fatalf("FunctionCallingConfig Unmarshal error = %v", err)
	}
	if fcc.Mode != FunctionCallingConfigModeAny || len(fcc.AllowedFunctionNames) != 1 {
		t.Fatalf("FunctionCallingConfig = %+v", fcc)
	}

	// 3. ToolConfig preserves prefilled FunctionCallingConfig.
	tc := ToolConfig{FunctionCallingConfig: &FunctionCallingConfig{Mode: FunctionCallingConfigModeAuto}}
	if err := schemas.Unmarshal([]byte(`{"include_server_side_tool_invocations":true}`), &tc); err != nil {
		t.Fatalf("ToolConfig Unmarshal error = %v", err)
	}
	if tc.FunctionCallingConfig == nil || tc.FunctionCallingConfig.Mode != FunctionCallingConfigModeAuto ||
		tc.IncludeServerSideToolInvocations == nil || !*tc.IncludeServerSideToolInvocations {
		t.Fatalf("ToolConfig = %+v", tc)
	}

	// 4. Interval preserves prefilled StartTime.
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	interval := Interval{StartTime: start}
	if err := schemas.Unmarshal([]byte(`{"end_time":"2026-01-02T00:00:00Z"}`), &interval); err != nil {
		t.Fatalf("Interval Unmarshal error = %v", err)
	}
	if !interval.StartTime.Equal(start) || interval.EndTime.IsZero() {
		t.Fatalf("Interval = %+v", interval)
	}

	// 5. SearchTypes preserves prefilled WebSearch.
	st := SearchTypes{WebSearch: &WebSearch{}}
	if err := schemas.Unmarshal([]byte(`{"image_search":{}}`), &st); err != nil {
		t.Fatalf("SearchTypes Unmarshal error = %v", err)
	}
	if st.WebSearch == nil || st.ImageSearch == nil {
		t.Fatalf("SearchTypes = %+v", st)
	}

	// 6. GoogleSearch preserves prefilled ExcludeDomains.
	gs := GoogleSearch{ExcludeDomains: []string{"example.com"}}
	if err := schemas.Unmarshal([]byte(`{"search_types":{"web_search":{}}}`), &gs); err != nil {
		t.Fatalf("GoogleSearch Unmarshal error = %v", err)
	}
	if len(gs.ExcludeDomains) != 1 || gs.ExcludeDomains[0] != "example.com" || gs.SearchTypes == nil {
		t.Fatalf("GoogleSearch = %+v", gs)
	}

	// 7. Tool preserves prefilled Retrieval.
	tool := Tool{Retrieval: &Retrieval{}}
	if err := schemas.Unmarshal([]byte(`{"function_declarations":[{"name":"ping"}]}`), &tool); err != nil {
		t.Fatalf("Tool Unmarshal error = %v", err)
	}
	if tool.Retrieval == nil || len(tool.FunctionDeclarations) != 1 {
		t.Fatalf("Tool = %+v", tool)
	}

	// 8. GenerationConfig preserves prefilled StopSequences.
	gc := GenerationConfig{StopSequences: []string{"DONE"}}
	if err := schemas.Unmarshal([]byte(`{"max_output_tokens":42}`), &gc); err != nil {
		t.Fatalf("GenerationConfig Unmarshal error = %v", err)
	}
	if len(gc.StopSequences) != 1 || gc.StopSequences[0] != "DONE" || gc.MaxOutputTokens != 42 {
		t.Fatalf("GenerationConfig = %+v", gc)
	}

	// 9. ToolCall preserves prefilled ID.
	call := ToolCall{ID: "call-1"}
	if err := schemas.Unmarshal([]byte(`{"tool_type":"GOOGLE_SEARCH_WEB"}`), &call); err != nil {
		t.Fatalf("ToolCall Unmarshal error = %v", err)
	}
	if call.ID != "call-1" || call.ToolType != "GOOGLE_SEARCH_WEB" {
		t.Fatalf("ToolCall = %+v", call)
	}

	// 10. ToolResponse preserves prefilled ID.
	tresp := ToolResponse{ID: "call-1"}
	if err := schemas.Unmarshal([]byte(`{"tool_type":"GOOGLE_SEARCH_WEB"}`), &tresp); err != nil {
		t.Fatalf("ToolResponse Unmarshal error = %v", err)
	}
	if tresp.ID != "call-1" || tresp.ToolType != "GOOGLE_SEARCH_WEB" {
		t.Fatalf("ToolResponse = %+v", tresp)
	}

	// 11. Citation preserves prefilled License.
	cit := Citation{License: "MIT"}
	if err := schemas.Unmarshal([]byte(`{"title":"Ref"}`), &cit); err != nil {
		t.Fatalf("Citation Unmarshal error = %v", err)
	}
	if cit.License != "MIT" || cit.Title != "Ref" {
		t.Fatalf("Citation = %+v", cit)
	}

	// 12. GenerateContentResponse preserves prefilled ModelVersion.
	resp := GenerateContentResponse{ModelVersion: "gemini-2.5-pro"}
	if err := schemas.Unmarshal([]byte(`{"createTime":"2026-01-02T00:00:00Z"}`), &resp); err != nil {
		t.Fatalf("GenerateContentResponse Unmarshal error = %v", err)
	}
	if resp.ModelVersion != "gemini-2.5-pro" || resp.CreateTime.IsZero() {
		t.Fatalf("GenerateContentResponse = %+v", resp)
	}
}

func TestGeminiSchemaDeepNesting(t *testing.T) {
	var b strings.Builder
	const depth = 5000
	b.Grow(depth*6 + 64)
	b.WriteString(`{"type":"OBJECT","default":`)
	for i := 0; i < depth; i++ {
		b.WriteString(`{"a":`)
	}
	b.WriteString(`1`)
	for i := 0; i < depth; i++ {
		b.WriteByte('}')
	}
	b.WriteByte('}')

	var s Schema
	if err := schemas.Unmarshal([]byte(b.String()), &s); err != nil {
		t.Fatalf("Schema deep Unmarshal error = %v", err)
	}
	if s.Type != TypeObject || s.Default == nil {
		t.Fatalf("Schema = %+v, want Type=OBJECT and non-nil Default", s)
	}
}
