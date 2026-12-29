package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bivir.local/code/internal/config"
)

func TestCatalog(t *testing.T) {
	list := Presets()
	if len(list) < 10 {
		t.Fatalf("expected a rich provider catalog, got %d", len(list))
	}
	if list[0].ID != "anthropic" {
		t.Fatalf("anthropic should be first, got %q", list[0].ID)
	}
	for _, id := range []string{
		"anthropic", "openai", "gemini", "openrouter", "deepseek", "xai", "groq", "mistral", "together", "ollama", "lmstudio", "custom",
		"kilo", "vireonix", "flm", "dlnew", "inferaft", "tokenharbor", "aethercomputee", "orcarouter",
	} {
		p, ok := PresetByID(id)
		if !ok || p.ID != id || p.Kind == "" || p.Name == "" {
			t.Errorf("preset %q missing or incomplete: %+v ok=%v", id, p, ok)
		}
	}
	for _, id := range []string{"kilo", "vireonix", "flm"} {
		p, _ := PresetByID(id)
		if p.NeedsKey || p.BaseURL == "" || len(p.Models) == 0 {
			t.Errorf("free preset %q must be keyless with built-in models: %+v", id, p)
		}
	}
	// Weak keyless providers that were removed must stay gone.
	for _, id := range []string{"pollinations", "freeai"} {
		if _, ok := PresetByID(id); ok {
			t.Errorf("weak free preset %q should be removed", id)
		}
	}
	// Free-account providers must point at exact DeepSeek V4.1 Flash models.
	for _, id := range []string{"dlnew", "inferaft", "tokenharbor", "aethercomputee", "orcarouter"} {
		p, _ := PresetByID(id)
		if !p.NeedsKey || p.BaseURL == "" || len(p.Models) == 0 || p.Docs == "" {
			t.Errorf("free-account preset %q must be keyed with docs and built-in models: %+v", id, p)
		}
		found := false
		for _, m := range p.Models {
			if strings.Contains(strings.ToLower(m), "deepseek-v4.1-flash") {
				found = true
			}
		}
		if !found {
			t.Errorf("free-account preset %q should list DeepSeek V4.1 Flash: %+v", id, p.Models)
		}
	}
	if p, _ := PresetByID("openrouter"); len(p.Models) == 0 {
		t.Error("openrouter should include built-in free models")
	} else {
		joined := strings.Join(p.Models, ",")
		if !strings.Contains(joined, "nvidia/nemotron-3-ultra-550b-a55b:free") {
			t.Error("openrouter should include nemotron-3-ultra free")
		}
		if strings.Contains(joined, "liquid/lfm-3-1.7b:free") {
			t.Error("openrouter should not list tiny lfm-3 free model")
		}
	}
	if p, _ := PresetByID("gemini"); len(p.Models) == 0 {
		t.Error("gemini should include current models")
	} else {
		joined := strings.Join(p.Models, ",")
		if !strings.Contains(joined, "gemini-4-hydrogen") || !strings.Contains(joined, "gemini-3.8-flash") {
			t.Error("gemini should include free-tier Gemini 4 Hydrogen and 3.8 Flash")
		}
		if strings.Contains(joined, "gemini-2.5") {
			t.Error("gemini should not list legacy 2.5 models")
		}
	}
	if p, _ := PresetByID("kilo"); len(p.Models) == 0 || p.Models[0] != "kilo-auto/free" {
		t.Errorf("kilo should lead with kilo-auto/free: %+v", p.Models)
	}
	if _, ok := PresetByID("nope"); ok {
		t.Error("unknown preset should not resolve")
	}
	if _, ok := PresetByID("demo"); ok {
		t.Error("offline demo preset should be removed")
	}
	// Mutating the returned slice must not affect the catalog.
	list[0].ID = "mutated"
	if p, _ := PresetByID("anthropic"); p.ID != "anthropic" {
		t.Fatal("Presets() exposed the internal slice")
	}
}

func TestProviderDisplayName(t *testing.T) {
	custom, _ := PresetByID("custom")
	openai, _ := PresetByID("openai")
	cases := []struct {
		url  string
		want string
	}{
		{"https://api.reformboss.com/v1", "reformboss"},
		{"https://api.tokenrouter.com/v1", "tokenrouter"},
		{"https://tokenrouter.com/v1/", "tokenrouter"},
		{"https://api.reformboss.com/v1", "reformboss"},
		{"API.ReformBoss.com/v1", "reformboss"},
		{"https://openrouter.ai/api/v1", "openrouter"},
		{"https://api.openai.com/v1", "openai"},
		{"https://www.example.com/v1", "example"},
		{"https://api.example.co.uk/v1", "example"},
		{"https://dashscope-intl.aliyuncs.com/compatible-mode/v1", "dashscope-intl"},
		{"http://localhost:11434/v1", "localhost:11434"},
		{"http://127.0.0.1:18100/v1", "127.0.0.1:18100"},
		{"http://[::1]:8080/v1", "::1:8080"},
		{"", ""},
		{"   ", ""},
		{"https://", ""},
	}
	for _, tc := range cases {
		if got := ProviderNameFromURL(tc.url); got != tc.want {
			t.Errorf("ProviderNameFromURL(%q) = %q, want %q", tc.url, got, tc.want)
		}
	}

	// Built-in providers never change their name.
	if got := DisplayName(openai, config.ProviderConfig{BaseURL: "https://api.reformboss.com/v1"}); got != "OpenAI" {
		t.Errorf("built-in provider renamed to %q", got)
	}
	// The custom slot is named after the configured endpoint.
	if got := DisplayName(custom, config.ProviderConfig{BaseURL: "https://api.reformboss.com/v1"}); got != "reformboss" {
		t.Errorf("custom display name = %q, want reformboss", got)
	}
	if got := DisplayName(custom, config.ProviderConfig{}); got != "Custom API" {
		t.Errorf("unconfigured custom display name = %q, want Custom API", got)
	}
	if got := DisplayNameForURL(custom, "https://api.tokenrouter.com/v1"); got != "tokenrouter" {
		t.Errorf("custom draft display name = %q, want tokenrouter", got)
	}
	if got := DisplayNameForURL(openai, "https://api.tokenrouter.com/v1"); got != "OpenAI" {
		t.Errorf("built-in draft display name = %q, want OpenAI", got)
	}
}

func TestResolveConfig(t *testing.T) {
	preset, _ := PresetByID("openai")
	t.Setenv("OPENAI_API_KEY", "env-key")

	base, key, src := ResolveConfig(preset, config.ProviderConfig{})
	if base != "https://api.openai.com/v1" || key != "env-key" || src != "env" {
		t.Fatalf("env fallback = %q %q %q", base, key, src)
	}

	base, key, src = ResolveConfig(preset, config.ProviderConfig{APIKey: "cfg-key"})
	if key != "cfg-key" || src != "config" {
		t.Fatalf("config key should win: %q %q", key, src)
	}

	base, key, src = ResolveConfig(preset, config.ProviderConfig{
		APIKey: "  spaced  ", BaseURL: "http://localhost:1234/v1///",
	})
	if base != "http://localhost:1234/v1" {
		t.Fatalf("base = %q", base)
	}
	if key != "spaced" || src != "config" {
		t.Fatalf("key = %q src = %q", key, src)
	}

	t.Setenv("OPENAI_API_KEY", "")
	_, key, src = ResolveConfig(preset, config.ProviderConfig{})
	if key != "" || src != "" {
		t.Fatalf("no key expected: %q %q", key, src)
	}
}

func TestMergeModels(t *testing.T) {
	got := MergeModels(
		[]string{"a", "b"},
		[]string{" b ", "c", "", "d"},
		[]string{"d", "e", " a "},
	)
	want := []string{"a", "b", "c", "d", "e"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("MergeModels = %v, want %v", got, want)
	}
	if got := MergeModels(nil, nil, nil); len(got) != 0 {
		t.Fatalf("empty merge = %v", got)
	}
}

func TestReadOnlyTools(t *testing.T) {
	ro := []string{"read_file", "list_dir", "glob", "grep", "web_fetch", "skill"}
	for _, n := range ro {
		if !IsReadOnlyTool(n) {
			t.Errorf("%s should be read-only", n)
		}
	}
	for _, n := range []string{"write_file", "edit_file", "bash", "unknown"} {
		if IsReadOnlyTool(n) {
			t.Errorf("%s should not be read-only", n)
		}
	}
	all := KnownToolNames()
	if len(all) != 9 {
		t.Fatalf("KnownToolNames = %v", all)
	}
	for _, n := range all {
		if !IsReadOnlyTool(n) {
			continue
		}
		if !strings.Contains(strings.Join(all, ","), n) {
			t.Errorf("tool %q missing", n)
		}
	}
}

func TestFactory(t *testing.T) {
	for _, kind := range []string{"openai", "anthropic", "gemini"} {
		if _, err := New(kind, Options{}); err != nil {
			t.Errorf("New(%q): %v", kind, err)
		}
	}
	if _, err := New("mystery", Options{}); err == nil {
		t.Error("unknown kind should fail")
	}
	if _, err := New("demo", Options{}); err == nil {
		t.Error("demo kind should be gone")
	}
}

func TestOpenAIStream(t *testing.T) {
	var gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		var req oaRequest
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("bad request json: %v", err)
		}
		if !req.Stream || req.Model != "gpt-test" {
			t.Errorf("request = %+v", req)
		}
		if req.StreamOptions == nil || !req.StreamOptions.IncludeUsage {
			t.Errorf("stream_options missing: %+v", req.StreamOptions)
		}
		if len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[1].Role != "user" {
			t.Errorf("messages = %+v", req.Messages)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"think \"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"function\":{\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\"}}]}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"\\\"a.go\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n")
		fmt.Fprint(w, "data: {\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	p := NewOpenAI(Options{BaseURL: srv.URL, APIKey: "test-key"})
	var events []Event
	turn, err := p.Stream(context.Background(), Request{
		Model:    "gpt-test",
		System:   "sys",
		Messages: []Msg{{Role: "user", Content: "hi"}},
		Tools:    []ToolDef{{Name: "read_file", Description: "read", Parameters: map[string]any{"type": "object"}}},
	}, func(ev Event) { events = append(events, ev) })
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if gotAuth != "Bearer test-key" || gotPath != "/chat/completions" {
		t.Errorf("auth=%q path=%q", gotAuth, gotPath)
	}
	if turn.Text != "Hello" || turn.Reasoning != "think " || turn.Stop != "tool_calls" {
		t.Errorf("turn = %+v", turn)
	}
	if turn.Usage.Input != 10 || turn.Usage.Output != 5 {
		t.Errorf("usage = %+v", turn.Usage)
	}
	if len(turn.ToolCalls) != 1 {
		t.Fatalf("tool calls = %+v", turn.ToolCalls)
	}
	tc := turn.ToolCalls[0]
	if tc.ID != "call_1" || tc.Name != "read_file" || tc.Args != `{"path":"a.go"}` {
		t.Errorf("tool call = %+v", tc)
	}
	sawText, sawReasoning, sawHint := false, false, false
	for _, ev := range events {
		switch ev.Type {
		case "text":
			sawText = true
		case "reasoning":
			sawReasoning = true
		case "tool_hint":
			sawHint = sawHint || ev.Name == "read_file"
		}
	}
	if !sawText || !sawReasoning || !sawHint {
		t.Errorf("events missing kinds: %+v", events)
	}
}

func TestOpenAIStreamRetriesWithoutStreamOptions(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if calls == 1 {
			if !strings.Contains(string(body), "stream_options") {
				t.Errorf("first request should include stream_options")
			}
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"stream_options is not supported"}}`)
			return
		}
		if strings.Contains(string(body), "stream_options") {
			t.Errorf("retry should drop stream_options")
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()

	p := NewOpenAI(Options{BaseURL: srv.URL})
	turn, err := p.Stream(context.Background(), Request{
		Model:    "m",
		Messages: []Msg{{Role: "user", Content: "hi"}},
	}, func(Event) {})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if calls != 2 || turn.Text != "ok" {
		t.Fatalf("calls=%d turn=%+v", calls, turn)
	}
}

func TestOpenAIErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"bad key"}}`)
	}))
	defer srv.Close()
	p := NewOpenAI(Options{BaseURL: srv.URL, Name: "TestAI"})
	_, err := p.Stream(context.Background(), Request{
		Model:    "m",
		Messages: []Msg{{Role: "user", Content: "hi"}},
	}, func(Event) {})
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"TestAI error 401", "bad key", "check your API key"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err.Error(), want)
		}
	}
}

func TestOpenAIRequestMapping(t *testing.T) {
	req := buildOpenAIRequest(Request{
		Model:  "m",
		System: "s",
		Messages: []Msg{
			{Role: "user", Content: "hi"},
			{Role: "user", Content: "   "},
			{Role: "assistant", ToolCalls: []ToolCall{{ID: "c1", Name: "list_dir", Args: ""}}},
			{Role: "tool", ToolCallID: "c1", Content: "files"},
			{Role: "assistant", Content: "done"},
		},
		Tools: []ToolDef{{Name: "list_dir", Description: "list", Parameters: map[string]any{"type": "object"}}},
	}, true)
	if len(req.Messages) != 5 {
		t.Fatalf("messages = %+v", req.Messages)
	}
	if req.Messages[2].ToolCalls[0].Function.Arguments != "{}" {
		t.Errorf("empty args should become {}: %+v", req.Messages[2].ToolCalls[0])
	}
	if req.Messages[2].Content != nil {
		t.Errorf("assistant tool-call content should be nil, got %#v", req.Messages[2].Content)
	}
	if req.Messages[3].Role != "tool" || req.Messages[3].ToolCallID != "c1" {
		t.Errorf("tool message = %+v", req.Messages[3])
	}
	if req.Messages[4].Role != "assistant" || req.Messages[4].Content != "done" {
		t.Errorf("final assistant message = %+v", req.Messages[4])
	}
	if len(req.Tools) != 1 || req.Tools[0].Function.Name != "list_dir" {
		t.Errorf("tools = %+v", req.Tools)
	}
}

func TestAnthropicStream(t *testing.T) {
	var gotKey, gotVersion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/messages" {
			t.Errorf("path = %q", r.URL.Path)
		}
		gotKey = r.Header.Get("x-api-key")
		gotVersion = r.Header.Get("anthropic-version")
		body, _ := io.ReadAll(r.Body)
		var req anRequest
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("bad request: %v", err)
		}
		if req.MaxTokens != 8192 || !req.Stream || req.Model != "claude-test" {
			t.Errorf("request = %+v", req)
		}
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":20,\"cache_read_input_tokens\":5}}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\"}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"hmm\"}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"text\"}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi\"}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_start\",\"index\":2,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"grep\"}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"pattern\\\":\"}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"\\\"x\\\"}\"}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":7}}\n\n")
	}))
	defer srv.Close()

	p := NewAnthropic(Options{BaseURL: srv.URL, APIKey: "ak"})
	var events []Event
	turn, err := p.Stream(context.Background(), Request{
		Model:    "claude-test",
		System:   "sys",
		Messages: []Msg{{Role: "user", Content: "find x"}},
		Tools:    []ToolDef{{Name: "grep", Description: "search", Parameters: map[string]any{"type": "object"}}},
	}, func(ev Event) { events = append(events, ev) })
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if gotKey != "ak" || gotVersion != anthropicVersion {
		t.Errorf("headers: key=%q version=%q", gotKey, gotVersion)
	}
	if turn.Text != "Hi" || turn.Reasoning != "hmm" || turn.Stop != "tool_use" {
		t.Errorf("turn = %+v", turn)
	}
	if turn.Usage.Input != 25 || turn.Usage.Output != 7 {
		t.Errorf("usage = %+v", turn.Usage)
	}
	if len(turn.ToolCalls) != 1 {
		t.Fatalf("tool calls = %+v", turn.ToolCalls)
	}
	tc := turn.ToolCalls[0]
	if tc.ID != "toolu_1" || tc.Name != "grep" || tc.Args != `{"pattern":"x"}` {
		t.Errorf("tool call = %+v", tc)
	}
	hint := false
	for _, ev := range events {
		hint = hint || (ev.Type == "tool_hint" && ev.Name == "grep")
	}
	if !hint {
		t.Error("expected tool_hint event")
	}
}

func TestAnthropicRequestMapping(t *testing.T) {
	req := buildAnthropicRequest(Request{
		Model:  "m",
		System: "s",
		Messages: []Msg{
			{Role: "user", Content: "hi"},
			{Role: "assistant", Content: "calling", ToolCalls: []ToolCall{{ID: "t1", Name: "read_file", Args: `{"path":"a"}`}, {ID: "t2", Name: "glob", Args: "not json"}}},
			{Role: "tool", ToolCallID: "t1", Content: "data"},
			{Role: "tool", ToolCallID: "t2", Content: ""},
		},
		Tools: []ToolDef{{Name: "read_file", Parameters: map[string]any{"type": "object"}}},
	})
	if req.MaxTokens != 8192 {
		t.Errorf("MaxTokens = %d", req.MaxTokens)
	}
	if len(req.Messages) != 3 {
		t.Fatalf("messages = %d: %+v", len(req.Messages), req.Messages)
	}
	if req.Messages[1].Role != "assistant" || len(req.Messages[1].Content) != 3 {
		t.Errorf("assistant blocks = %+v", req.Messages[1])
	}
	if req.Messages[2].Role != "user" || len(req.Messages[2].Content) != 2 {
		t.Errorf("tool results should merge into one user turn: %+v", req.Messages[2])
	}
	second := req.Messages[2].Content[1].(map[string]any)
	if second["content"] != "(no output)" {
		t.Errorf("empty tool output fallback = %#v", second["content"])
	}
	if len(req.Tools) != 1 || req.Tools[0].Name != "read_file" {
		t.Errorf("tools = %+v", req.Tools)
	}
}

func TestGeminiStream(t *testing.T) {
	var gotKey, gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-goog-api-key")
		gotPath = r.URL.Path
		gotQuery = r.URL.Query().Get("alt")
		body, _ := io.ReadAll(r.Body)
		var req gmRequest
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("bad request: %v", err)
		}
		if req.SystemInstruction == nil || len(req.Tools) != 1 {
			t.Errorf("request = %+v", req)
		}
		fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"thinking...\",\"thought\":true}]}}],\"usageMetadata\":{\"promptTokenCount\":12,\"candidatesTokenCount\":3,\"thoughtsTokenCount\":4}}\n\n")
		fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"Answer\"}]}}]}\n\n")
		fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"functionCall\":{\"name\":\"read_file\",\"args\":{\"path\":\"x\"}}}]},\"finishReason\":\"STOP\"}]}\n\n")
	}))
	defer srv.Close()

	p := NewGemini(Options{BaseURL: srv.URL, APIKey: "gk"})
	var events []Event
	turn, err := p.Stream(context.Background(), Request{
		Model:    "models/gemini-test",
		System:   "sys",
		Messages: []Msg{{Role: "user", Content: "hi"}},
		Tools:    []ToolDef{{Name: "read_file", Description: "read", Parameters: map[string]any{"type": "object"}}},
	}, func(ev Event) { events = append(events, ev) })
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if gotKey != "gk" || gotPath != "/models/gemini-test:streamGenerateContent" || gotQuery != "sse" {
		t.Errorf("request: key=%q path=%q alt=%q", gotKey, gotPath, gotQuery)
	}
	if turn.Text != "Answer" || turn.Reasoning != "thinking..." || turn.Stop != "STOP" {
		t.Errorf("turn = %+v", turn)
	}
	if turn.Usage.Input != 12 || turn.Usage.Output != 7 {
		t.Errorf("usage = %+v", turn.Usage)
	}
	if len(turn.ToolCalls) != 1 || turn.ToolCalls[0].Name != "read_file" || turn.ToolCalls[0].Args != `{"path":"x"}` {
		t.Errorf("tool calls = %+v", turn.ToolCalls)
	}
	if turn.ToolCalls[0].ID == "" {
		t.Error("tool call should have a generated id")
	}
	sawReasoning, sawHint := false, false
	for _, ev := range events {
		if ev.Type == "reasoning" && ev.Text == "thinking..." {
			sawReasoning = true
		}
		if ev.Type == "tool_hint" && ev.Name == "read_file" {
			sawHint = true
		}
	}
	if !sawReasoning || !sawHint {
		t.Errorf("events = %+v", events)
	}

	if _, err := p.Stream(context.Background(), Request{}, func(Event) {}); err == nil {
		t.Fatal("missing model should error")
	}
}

func TestGeminiRequestMapping(t *testing.T) {
	req := buildGeminiRequest(Request{
		System: "sys",
		Messages: []Msg{
			{Role: "user", Content: "hi"},
			{Role: "assistant", Content: "calling", ToolCalls: []ToolCall{{ID: "t1", Name: "read_file", Args: `{"path":"a"}`}}},
			{Role: "tool", ToolCallID: "t1", Content: "data"},
			{Role: "tool", ToolCallID: "unknown", Content: "x"},
		},
	})
	if req.SystemInstruction == nil || len(req.Contents) != 3 {
		t.Fatalf("contents = %+v", req.Contents)
	}
	assistant := req.Contents[1]
	if assistant.Role != "model" || len(assistant.Parts) != 2 || assistant.Parts[1].FunctionCall == nil {
		t.Fatalf("assistant content = %+v", assistant)
	}
	if assistant.Parts[0].Text != "calling" || assistant.Parts[1].FunctionCall.Name != "read_file" {
		t.Errorf("assistant parts = %+v", assistant.Parts)
	}
	results := req.Contents[2]
	if results.Role != "user" || len(results.Parts) != 2 {
		t.Fatalf("tool results = %+v", results)
	}
	if results.Parts[0].FunctionResponse == nil || results.Parts[0].FunctionResponse.Name != "read_file" {
		t.Errorf("tool result name not resolved from call id: %+v", results.Parts[0])
	}
	if results.Parts[1].FunctionResponse == nil || results.Parts[1].FunctionResponse.Name != "tool" {
		t.Errorf("unknown call id should fall back to 'tool': %+v", results.Parts[1])
	}
}

func TestSSEDataHandlesNoise(t *testing.T) {
	stream := ": keepalive\n\ndata: {\"a\":1}\r\n\r\nevent: x\ndata:   \n\ndata: [DONE]\n\ndata: never\n"
	var got []string
	err := sseData(strings.NewReader(stream), func(data string) (bool, error) {
		got = append(got, data)
		return data == "[DONE]", nil
	})
	if err != nil {
		t.Fatalf("sseData: %v", err)
	}
	if len(got) != 2 || got[0] != `{"a":1}` || got[1] != "[DONE]" {
		t.Fatalf("payloads = %v", got)
	}
}
