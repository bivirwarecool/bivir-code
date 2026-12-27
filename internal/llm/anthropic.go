package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Anthropic implements the Anthropic Messages API with streaming and tools.
type Anthropic struct {
	baseURL string
	apiKey  string
	name    string
	client  *http.Client
}

func NewAnthropic(o Options) *Anthropic {
	name := o.Name
	if name == "" {
		name = "Anthropic"
	}
	return &Anthropic{
		baseURL: strings.TrimRight(strings.TrimSpace(o.BaseURL), "/"),
		apiKey:  strings.TrimSpace(o.APIKey),
		name:    name,
		client:  newHTTPClient(),
	}
}

const anthropicVersion = "2023-06-01"

type anMessage struct {
	Role    string `json:"role"`
	Content []any  `json:"content"`
}

type anRequest struct {
	Model       string      `json:"model"`
	MaxTokens   int         `json:"max_tokens"`
	System      string      `json:"system,omitempty"`
	Messages    []anMessage `json:"messages"`
	Tools       []anTool    `json:"tools,omitempty"`
	Stream      bool        `json:"stream"`
	Temperature *float64    `json:"temperature,omitempty"`
}

type anTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

func buildAnthropicRequest(req Request) anRequest {
	out := anRequest{
		Model:       req.Model,
		MaxTokens:   req.MaxTokens,
		System:      req.System,
		Stream:      true,
		Temperature: req.Temperature,
	}
	if out.MaxTokens <= 0 {
		out.MaxTokens = 8192
	}
	appendBlocks := func(role string, blocks []any) {
		if len(blocks) == 0 {
			return
		}
		if n := len(out.Messages); n > 0 && out.Messages[n-1].Role == role {
			out.Messages[n-1].Content = append(out.Messages[n-1].Content, blocks...)
			return
		}
		out.Messages = append(out.Messages, anMessage{Role: role, Content: blocks})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case "user":
			images := m.Images()
			if strings.TrimSpace(m.Content) == "" && len(images) == 0 {
				continue
			}
			blocks := make([]any, 0, len(images)+1)
			for _, img := range images {
				mime := img.MIME
				if mime == "" {
					mime = "image/png"
				}
				blocks = append(blocks, map[string]any{
					"type": "image",
					"source": map[string]any{
						"type": "base64", "media_type": mime, "data": img.Data,
					},
				})
			}
			if strings.TrimSpace(m.Content) != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			}
			appendBlocks("user", blocks)
		case "assistant":
			var blocks []any
			if strings.TrimSpace(m.Content) != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			}
			for _, tc := range m.ToolCalls {
				input := map[string]any{}
				if s := strings.TrimSpace(tc.Args); s != "" {
					if err := json.Unmarshal([]byte(s), &input); err != nil || input == nil {
						input = map[string]any{"_raw": tc.Args}
					}
				}
				blocks = append(blocks, map[string]any{
					"type": "tool_use", "id": tc.ID, "name": tc.Name, "input": input,
				})
			}
			appendBlocks("assistant", blocks)
		case "tool":
			content := m.Content
			if content == "" {
				content = "(no output)"
			}
			appendBlocks("user", []any{map[string]any{
				"type": "tool_result", "tool_use_id": m.ToolCallID, "content": content,
			}})
		}
	}
	for _, t := range req.Tools {
		out.Tools = append(out.Tools, anTool{Name: t.Name, Description: t.Description, InputSchema: t.Parameters})
	}
	return out
}

type anEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message *struct {
		Usage struct {
			InputTokens              int `json:"input_tokens"`
			OutputTokens             int `json:"output_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
	ContentBlock *struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"`
	Delta *struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
		Thinking    string `json:"thinking"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Usage *struct {
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

func (p *Anthropic) Stream(ctx context.Context, req Request, emit func(Event)) (Turn, error) {
	body, err := json.Marshal(buildAnthropicRequest(req))
	if err != nil {
		return Turn{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/messages", bytes.NewReader(body))
	if err != nil {
		return Turn{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("x-api-key", p.apiKey)
	httpReq.Header.Set("anthropic-version", anthropicVersion)

	resp, err := p.client.Do(httpReq)
	if err != nil {
		if isContextErr(ctx, err) {
			return Turn{}, ctx.Err()
		}
		return Turn{}, fmt.Errorf("%s: cannot reach %s: %v", p.name, p.baseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
		return Turn{}, apiErrorResp(p.name, resp, raw)
	}

	var turn Turn
	type block struct {
		typ, id, name string
		json          strings.Builder
	}
	blocks := map[int]*block{}

	streamErr := sseData(resp.Body, func(data string) (bool, error) {
		var ev anEvent
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			return false, nil
		}
		switch ev.Type {
		case "message_start":
			if ev.Message != nil {
				u := ev.Message.Usage
				turn.Usage.Input = u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
				turn.Usage.Output = u.OutputTokens
				turn.Usage.Cached = u.CacheReadInputTokens
			}
		case "content_block_start":
			if ev.ContentBlock != nil {
				b := &block{typ: ev.ContentBlock.Type, id: ev.ContentBlock.ID, name: ev.ContentBlock.Name}
				blocks[ev.Index] = b
				if b.typ == "tool_use" {
					emit(Event{Type: "tool_hint", Name: b.name})
				}
			}
		case "content_block_delta":
			if ev.Delta == nil {
				return false, nil
			}
			switch ev.Delta.Type {
			case "text_delta":
				if ev.Delta.Text != "" {
					turn.Text += ev.Delta.Text
					emit(Event{Type: "text", Text: ev.Delta.Text})
				}
			case "thinking_delta":
				if ev.Delta.Thinking != "" {
					turn.Reasoning += ev.Delta.Thinking
					emit(Event{Type: "reasoning", Text: ev.Delta.Thinking})
				}
			case "input_json_delta":
				if b, ok := blocks[ev.Index]; ok {
					b.json.WriteString(ev.Delta.PartialJSON)
				}
			}
		case "message_delta":
			if ev.Delta != nil && ev.Delta.StopReason != "" {
				turn.Stop = ev.Delta.StopReason
			}
			if ev.Usage != nil {
				turn.Usage.Output = ev.Usage.OutputTokens
			}
		case "error":
			if ev.Error != nil {
				return false, fmt.Errorf("%s: %s", p.name, ev.Error.Message)
			}
		}
		return false, nil
	})
	if streamErr != nil {
		if isContextErr(ctx, streamErr) {
			return turn, ctx.Err()
		}
		return turn, fmt.Errorf("%s: stream interrupted: %w", p.name, streamErr)
	}

	idxs := make([]int, 0, len(blocks))
	for i := range blocks {
		idxs = append(idxs, i)
	}
	sort.Ints(idxs)
	for _, i := range idxs {
		b := blocks[i]
		if b.typ != "tool_use" || b.name == "" {
			continue
		}
		args := strings.TrimSpace(b.json.String())
		if args == "" {
			args = "{}"
		}
		turn.ToolCalls = append(turn.ToolCalls, ToolCall{ID: b.id, Name: b.name, Args: args})
	}
	return turn, nil
}

func (p *Anthropic) Models(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/models?limit=1000", nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("x-api-key", p.apiKey)
	httpReq.Header.Set("anthropic-version", anthropicVersion)
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot reach %s: %v", p.name, p.baseURL, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, apiErrorResp(p.name, resp, raw)
	}
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("%s: unexpected model list from %s/models", p.name, p.baseURL)
	}
	var out []string
	for _, m := range parsed.Data {
		if m.ID != "" {
			out = append(out, m.ID)
		}
	}
	sort.Strings(out)
	return out, nil
}
