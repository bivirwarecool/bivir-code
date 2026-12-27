package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Gemini implements Google's Generative Language API (streamGenerateContent).
type Gemini struct {
	baseURL string
	apiKey  string
	name    string
	client  *http.Client
}

func NewGemini(o Options) *Gemini {
	name := o.Name
	if name == "" {
		name = "Google Gemini"
	}
	return &Gemini{
		baseURL: strings.TrimRight(strings.TrimSpace(o.BaseURL), "/"),
		apiKey:  strings.TrimSpace(o.APIKey),
		name:    name,
		client:  newHTTPClient(),
	}
}

type gmPart struct {
	Text             string              `json:"text,omitempty"`
	InlineData       *gmInlineData       `json:"inlineData,omitempty"`
	FunctionCall     *gmFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *gmFunctionResponse `json:"functionResponse,omitempty"`
}

type gmInlineData struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type gmFunctionCall struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args,omitempty"`
}

type gmFunctionResponse struct {
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

type gmContent struct {
	Role  string   `json:"role,omitempty"`
	Parts []gmPart `json:"parts"`
}

type gmTool struct {
	FunctionDeclarations []gmFuncDecl `json:"functionDeclarations"`
}

type gmFuncDecl struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type gmConfig struct {
	Temperature     *float64 `json:"temperature,omitempty"`
	MaxOutputTokens int      `json:"maxOutputTokens,omitempty"`
}

type gmRequest struct {
	SystemInstruction *gmContent  `json:"systemInstruction,omitempty"`
	Contents          []gmContent `json:"contents"`
	Tools             []gmTool    `json:"tools,omitempty"`
	GenerationConfig  *gmConfig   `json:"generationConfig,omitempty"`
}

func buildGeminiRequest(req Request) gmRequest {
	out := gmRequest{}
	if strings.TrimSpace(req.System) != "" {
		out.SystemInstruction = &gmContent{Parts: []gmPart{{Text: req.System}}}
	}
	toolNames := map[string]string{}
	appendContent := func(role string, parts []gmPart) {
		if len(parts) == 0 {
			return
		}
		if n := len(out.Contents); n > 0 && out.Contents[n-1].Role == role {
			out.Contents[n-1].Parts = append(out.Contents[n-1].Parts, parts...)
			return
		}
		out.Contents = append(out.Contents, gmContent{Role: role, Parts: parts})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case "user":
			images := m.Images()
			if strings.TrimSpace(m.Content) == "" && len(images) == 0 {
				continue
			}
			if len(images) == 0 {
				appendContent("user", []gmPart{{Text: m.Content}})
				break
			}
			parts := make([]gmPart, 0, len(images)+1)
			for _, img := range images {
				mime := img.MIME
				if mime == "" {
					mime = "image/png"
				}
				parts = append(parts, gmPart{InlineData: &gmInlineData{MimeType: mime, Data: img.Data}})
			}
			if strings.TrimSpace(m.Content) != "" {
				parts = append(parts, gmPart{Text: m.Content})
			}
			appendContent("user", parts)
		case "assistant":
			var parts []gmPart
			if strings.TrimSpace(m.Content) != "" {
				parts = append(parts, gmPart{Text: m.Content})
			}
			for _, tc := range m.ToolCalls {
				args := map[string]any{}
				if s := strings.TrimSpace(tc.Args); s != "" {
					if err := json.Unmarshal([]byte(s), &args); err != nil || args == nil {
						args = map[string]any{"_raw": tc.Args}
					}
				}
				parts = append(parts, gmPart{FunctionCall: &gmFunctionCall{Name: tc.Name, Args: args}})
				toolNames[tc.ID] = tc.Name
			}
			appendContent("model", parts)
		case "tool":
			name := m.ToolName
			if name == "" {
				name = toolNames[m.ToolCallID]
			}
			if name == "" {
				name = "tool"
			}
			content := m.Content
			if content == "" {
				content = "(no output)"
			}
			appendContent("user", []gmPart{{FunctionResponse: &gmFunctionResponse{
				Name: name, Response: map[string]any{"result": content},
			}}})
		}
	}
	if len(req.Tools) > 0 {
		tool := gmTool{}
		for _, t := range req.Tools {
			tool.FunctionDeclarations = append(tool.FunctionDeclarations, gmFuncDecl{
				Name: t.Name, Description: t.Description, Parameters: t.Parameters,
			})
		}
		out.Tools = []gmTool{tool}
	}
	if req.Temperature != nil || req.MaxTokens > 0 {
		out.GenerationConfig = &gmConfig{Temperature: req.Temperature, MaxOutputTokens: req.MaxTokens}
	}
	return out
}

type gmResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text         string `json:"text"`
				Thought      bool   `json:"thought"`
				FunctionCall *struct {
					Name string          `json:"name"`
					Args json.RawMessage `json:"args"`
				} `json:"functionCall"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata *struct {
		PromptTokenCount        int `json:"promptTokenCount"`
		CandidatesTokenCount    int `json:"candidatesTokenCount"`
		ThoughtsTokenCount      int `json:"thoughtsTokenCount"`
		CachedContentTokenCount int `json:"cachedContentTokenCount"`
	} `json:"usageMetadata"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

func (p *Gemini) Stream(ctx context.Context, req Request, emit func(Event)) (Turn, error) {
	model := strings.TrimPrefix(strings.TrimSpace(req.Model), "models/")
	if model == "" {
		return Turn{}, fmt.Errorf("%s: no model selected", p.name)
	}
	body, err := json.Marshal(buildGeminiRequest(req))
	if err != nil {
		return Turn{}, err
	}
	endpoint := p.baseURL + "/models/" + url.PathEscape(model) + ":streamGenerateContent?alt=sse"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return Turn{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("x-goog-api-key", p.apiKey)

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
	callIndex := 0
	streamErr := sseData(resp.Body, func(data string) (bool, error) {
		var r gmResponse
		if err := json.Unmarshal([]byte(data), &r); err != nil {
			return false, nil
		}
		if r.Error != nil && r.Error.Message != "" {
			code := r.Error.Code
			if code == 0 {
				code = http.StatusBadRequest
			}
			return false, apiError(p.name, code, []byte(data))
		}
		if r.UsageMetadata != nil {
			turn.Usage.Input = r.UsageMetadata.PromptTokenCount
			turn.Usage.Output = r.UsageMetadata.CandidatesTokenCount + r.UsageMetadata.ThoughtsTokenCount
			cached := r.UsageMetadata.CachedContentTokenCount
			if cached < 0 {
				cached = 0
			}
			if turn.Usage.Input > 0 && cached > turn.Usage.Input {
				cached = turn.Usage.Input
			}
			turn.Usage.Cached = cached
		}
		for _, cand := range r.Candidates {
			if cand.FinishReason != "" {
				turn.Stop = cand.FinishReason
			}
			for _, part := range cand.Content.Parts {
				if part.FunctionCall != nil && part.FunctionCall.Name != "" {
					args := strings.TrimSpace(string(part.FunctionCall.Args))
					if args == "" || args == "null" {
						args = "{}"
					} else {
						var compact bytes.Buffer
						if json.Compact(&compact, []byte(args)) == nil {
							args = compact.String()
						}
					}
					turn.ToolCalls = append(turn.ToolCalls, ToolCall{
						ID:   fmt.Sprintf("call_%d_%d", time.Now().UnixMilli(), callIndex),
						Name: part.FunctionCall.Name,
						Args: args,
					})
					callIndex++
					emit(Event{Type: "tool_hint", Name: part.FunctionCall.Name})
					continue
				}
				if part.Text == "" {
					continue
				}
				if part.Thought {
					turn.Reasoning += part.Text
					emit(Event{Type: "reasoning", Text: part.Text})
				} else {
					turn.Text += part.Text
					emit(Event{Type: "text", Text: part.Text})
				}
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
	return turn, nil
}

func (p *Gemini) Models(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/models?pageSize=1000", nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("x-goog-api-key", p.apiKey)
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
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("%s: unexpected model list from %s/models", p.name, p.baseURL)
	}
	var out []string
	for _, m := range parsed.Models {
		id := strings.TrimPrefix(m.Name, "models/")
		lower := strings.ToLower(id)
		if id == "" || strings.Contains(lower, "embedding") || strings.Contains(lower, "aqa") ||
			strings.Contains(lower, "imagen") || strings.Contains(lower, "veo") || strings.Contains(lower, "learnlm") {
			continue
		}
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}
