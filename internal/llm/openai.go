package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

func newHTTPClient() *http.Client {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          20,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 120 * time.Second,
	}
	return &http.Client{Transport: tr}
}

// APIError is a non-2xx HTTP error returned by a provider. It keeps the status
// code and Retry-After delay so callers can rotate API keys or back off.
type APIError struct {
	Provider   string
	Status     int
	Message    string
	Code       string
	RetryAfter time.Duration
}

func (e *APIError) Error() string { return e.Message }

// IsRateLimit reports whether err is an HTTP 429 rate-limit error.
func IsRateLimit(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusTooManyRequests
}

// IsUpstreamThrottle reports a 429 caused by an overloaded upstream pool rather
// than by the user's own RPM/TPM/quota limits. Gateways such as TokenRouter
// return "Too many requests. Please try again later." with
// code=bad_response_status_code while the user's quota is untouched.
func IsUpstreamThrottle(err error) bool {
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusTooManyRequests {
		return false
	}
	code := strings.ToLower(strings.TrimSpace(ae.Code))
	switch code {
	case "rate_limit_exceeded", "budget_exceeded", "monthly_quota_exceeded", "insufficient_quota":
		return false
	}
	msg := strings.ToLower(ae.Message)
	if strings.Contains(code, "bad_response_status_code") {
		return true
	}
	if strings.Contains(msg, "please try again later") || strings.Contains(msg, "temporarily") || strings.Contains(msg, "overloaded") {
		return true
	}
	return false
}

// IsKeyFailure reports whether retrying the same request with another API key
// is worthwhile: rate limits, invalid/revoked keys or exhausted quotas.
func IsKeyFailure(err error) bool {
	var ae *APIError
	if !errors.As(err, &ae) {
		return false
	}
	switch ae.Status {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusTooManyRequests:
		return true
	}
	return false
}

// RetryAfterOf returns the server-provided retry delay, if any.
func RetryAfterOf(err error) time.Duration {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.RetryAfter
	}
	return 0
}

func parseRetryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.ParseFloat(v, 64); err == nil {
		if secs <= 0 {
			return 0
		}
		if secs > 600 {
			secs = 600
		}
		return time.Duration(secs * float64(time.Second))
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

// apiErrorResp builds an APIError and picks up the Retry-After header.
func apiErrorResp(name string, resp *http.Response, raw []byte) error {
	var wait time.Duration
	status := 0
	if resp != nil {
		status = resp.StatusCode
		wait = parseRetryAfter(resp.Header.Get("Retry-After"))
	}
	return apiErrorWithRetry(name, status, raw, wait)
}

// apiError turns a non-2xx response body into a readable error.
func apiError(name string, status int, raw []byte) error {
	return apiErrorWithRetry(name, status, raw, 0)
}

func apiErrorWithRetry(name string, status int, raw []byte, retryAfter time.Duration) error {
	msg := ""
	code := ""
	var parsed struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Detail  string          `json:"detail"`
	}
	if json.Unmarshal(raw, &parsed) == nil {
		if len(parsed.Error) > 0 {
			var obj struct {
				Message string `json:"message"`
				Code    any    `json:"code"`
				Type    string `json:"type"`
			}
			if json.Unmarshal(parsed.Error, &obj) == nil {
				msg = obj.Message
				if obj.Type != "" {
					code = obj.Type
				}
				if s, ok := obj.Code.(string); ok && s != "" {
					code = s
				}
			} else {
				var s string
				if json.Unmarshal(parsed.Error, &s) == nil {
					msg = s
				}
			}
		}
		if msg == "" {
			msg = parsed.Message
		}
		if msg == "" {
			msg = parsed.Detail
		}
	}
	if msg == "" {
		msg = strings.TrimSpace(string(raw))
	}
	if len(msg) > 500 {
		msg = msg[:500] + "…"
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	base := fmt.Sprintf("%s error %d: %s", name, status, msg)
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		base += " — check your API key in Settings → Providers"
	case http.StatusNotFound:
		base += " — check the base URL and model name"
	}
	return &APIError{Provider: name, Status: status, Message: base, Code: code, RetryAfter: retryAfter}
}

// sseData calls fn for every `data:` payload in a server-sent event stream
// until fn returns stop=true, the stream ends, or an error occurs.
func sseData(r io.Reader, fn func(data string) (stop bool, err error)) error {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			if strings.HasPrefix(line, "data:") {
				data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				if data != "" {
					stop, ferr := fn(data)
					if ferr != nil {
						return ferr
					}
					if stop {
						return nil
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func isContextErr(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// ---------------------------------------------------------------------------
// OpenAI-compatible provider (OpenAI, OpenRouter, DeepSeek, Groq, xAI,
// Mistral, Together, Ollama, LM Studio, custom endpoints).
// ---------------------------------------------------------------------------

type OpenAI struct {
	baseURL string
	apiKey  string
	name    string
	client  *http.Client
}

func NewOpenAI(o Options) *OpenAI {
	name := o.Name
	if name == "" {
		name = "OpenAI"
	}
	return &OpenAI{
		baseURL: strings.TrimRight(strings.TrimSpace(o.BaseURL), "/"),
		apiKey:  strings.TrimSpace(o.APIKey),
		name:    name,
		client:  newHTTPClient(),
	}
}

type oaToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type oaMessage struct {
	Role       string       `json:"role"`
	Content    any          `json:"content"`
	ToolCalls  []oaToolCall `json:"tool_calls,omitempty"`
	ToolCallID string       `json:"tool_call_id,omitempty"`
}

type oaRequest struct {
	Model         string      `json:"model"`
	Messages      []oaMessage `json:"messages"`
	Tools         []oaTool    `json:"tools,omitempty"`
	Stream        bool        `json:"stream"`
	Temperature   *float64    `json:"temperature,omitempty"`
	MaxTokens     int         `json:"max_completion_tokens,omitempty"`
	StreamOptions *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options,omitempty"`
}

type oaTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

func buildOpenAIRequest(req Request, includeUsage bool) oaRequest {
	out := oaRequest{Model: req.Model, Stream: true, Temperature: req.Temperature, MaxTokens: req.MaxTokens}
	if includeUsage {
		out.StreamOptions = &struct {
			IncludeUsage bool `json:"include_usage"`
		}{IncludeUsage: true}
	}
	if req.System != "" {
		out.Messages = append(out.Messages, oaMessage{Role: "system", Content: req.System})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case "user":
			images := m.Images()
			if strings.TrimSpace(m.Content) == "" && len(images) == 0 {
				continue
			}
			if len(images) == 0 {
				out.Messages = append(out.Messages, oaMessage{Role: "user", Content: m.Content})
				break
			}
			parts := make([]any, 0, len(images)+1)
			for _, img := range images {
				parts = append(parts, map[string]any{
					"type":      "image_url",
					"image_url": map[string]any{"url": img.ImageDataURL()},
				})
			}
			if strings.TrimSpace(m.Content) != "" {
				parts = append(parts, map[string]any{"type": "text", "text": m.Content})
			}
			out.Messages = append(out.Messages, oaMessage{Role: "user", Content: parts})
		case "assistant":
			om := oaMessage{Role: "assistant", Content: m.Content}
			if len(m.ToolCalls) > 0 {
				if m.Content == "" {
					om.Content = nil
				}
				for _, tc := range m.ToolCalls {
					var otc oaToolCall
					otc.ID = tc.ID
					otc.Type = "function"
					otc.Function.Name = tc.Name
					otc.Function.Arguments = tc.Args
					if otc.Function.Arguments == "" {
						otc.Function.Arguments = "{}"
					}
					om.ToolCalls = append(om.ToolCalls, otc)
				}
			} else if m.Content == "" {
				continue
			}
			out.Messages = append(out.Messages, om)
		case "tool":
			out.Messages = append(out.Messages, oaMessage{
				Role: "tool", ToolCallID: m.ToolCallID, Content: m.Content,
			})
		}
	}
	for _, t := range req.Tools {
		var ot oaTool
		ot.Type = "function"
		ot.Function.Name = t.Name
		ot.Function.Description = t.Description
		ot.Function.Parameters = t.Parameters
		out.Tools = append(out.Tools, ot)
	}
	return out
}

func (p *OpenAI) post(ctx context.Context, path string, body any) (*http.Response, error) {
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+path, bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if p.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	}
	if strings.Contains(p.baseURL, "openrouter.ai") {
		httpReq.Header.Set("X-Title", "bivir code")
	}
	resp, err := p.client.Do(httpReq)
	if err != nil {
		if isContextErr(ctx, err) {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%s: cannot reach %s: %v", p.name, p.baseURL, err)
	}
	return resp, nil
}

type oaChunk struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			Reasoning        string `json:"reasoning"`
			ReasoningContent string `json:"reasoning_content"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		// DeepSeek reports prompt_cache_hit_tokens directly; OpenAI-compatible
		// servers put the same number under prompt_tokens_details.cached_tokens.
		PromptCacheHitTokens int `json:"prompt_cache_hit_tokens"`
		CachedTokens         int `json:"cached_tokens"`
		PromptTokensDetails  *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (p *OpenAI) Stream(ctx context.Context, req Request, emit func(Event)) (Turn, error) {
	build := func(withUsage bool) oaRequest {
		r := buildOpenAIRequest(req, withUsage)
		// Token limits differ wildly across compatible servers; only send the
		// cap when the caller explicitly asked for one.
		return r
	}
	resp, err := p.post(ctx, "/chat/completions", build(true))
	if err != nil {
		return Turn{}, err
	}
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
		resp.Body.Close()
		// Some OpenAI-compatible servers reject stream_options; retry without.
		if bytes.Contains(raw, []byte("stream_options")) || bytes.Contains(raw, []byte("include_usage")) {
			resp2, err2 := p.post(ctx, "/chat/completions", build(false))
			if err2 != nil {
				return Turn{}, err2
			}
			if resp2.StatusCode == http.StatusOK {
				resp = resp2
			} else {
				raw2, _ := io.ReadAll(io.LimitReader(resp2.Body, 32<<10))
				resp2.Body.Close()
				return Turn{}, apiErrorResp(p.name, resp2, raw2)
			}
		} else {
			return Turn{}, apiErrorResp(p.name, resp, raw)
		}
	}
	defer resp.Body.Close()

	var turn Turn
	type acc struct {
		id, name, args string
		hinted         bool
	}
	calls := map[int]*acc{}
	var order []int

	streamErr := sseData(resp.Body, func(data string) (bool, error) {
		if data == "[DONE]" {
			return true, nil
		}
		var c oaChunk
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			return false, nil // ignore keep-alives and non-JSON noise
		}
		if c.Error != nil && c.Error.Message != "" {
			return false, fmt.Errorf("%s: %s", p.name, c.Error.Message)
		}
		if c.Usage != nil {
			turn.Usage.Input = c.Usage.PromptTokens
			turn.Usage.Output = c.Usage.CompletionTokens
			cached := c.Usage.PromptCacheHitTokens
			if c.Usage.PromptTokensDetails != nil && c.Usage.PromptTokensDetails.CachedTokens > 0 {
				cached = c.Usage.PromptTokensDetails.CachedTokens
			}
			if cached == 0 {
				cached = c.Usage.CachedTokens
			}
			if cached < 0 {
				cached = 0
			}
			if turn.Usage.Input > 0 && cached > turn.Usage.Input {
				cached = turn.Usage.Input
			}
			turn.Usage.Cached = cached
		}
		for _, ch := range c.Choices {
			d := ch.Delta
			if d.Content != "" {
				turn.Text += d.Content
				emit(Event{Type: "text", Text: d.Content})
			}
			reasoning := d.ReasoningContent
			if reasoning == "" {
				reasoning = d.Reasoning
			}
			if reasoning != "" {
				turn.Reasoning += reasoning
				emit(Event{Type: "reasoning", Text: reasoning})
			}
			for _, tc := range d.ToolCalls {
				a, ok := calls[tc.Index]
				if !ok {
					a = &acc{}
					calls[tc.Index] = a
					order = append(order, tc.Index)
				}
				if tc.ID != "" {
					a.id = tc.ID
				}
				if tc.Function.Name != "" {
					switch {
					case a.name == "":
						a.name = tc.Function.Name
					case tc.Function.Name == a.name:
						// repeated cumulative name — ignore
					case strings.HasPrefix(tc.Function.Name, a.name):
						a.name = tc.Function.Name
					default:
						a.name += tc.Function.Name
					}
					if !a.hinted && a.name != "" {
						a.hinted = true
						emit(Event{Type: "tool_hint", Name: a.name})
					}
				}
				a.args += tc.Function.Arguments
			}
			if ch.FinishReason != nil && *ch.FinishReason != "" {
				turn.Stop = *ch.FinishReason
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

	sort.Ints(order)
	for i, idx := range order {
		a := calls[idx]
		if a.name == "" {
			continue
		}
		id := a.id
		if id == "" {
			id = fmt.Sprintf("call_%d_%d_%d", time.Now().UnixMilli(), i, idx)
		}
		args := strings.TrimSpace(a.args)
		if args == "" {
			args = "{}"
		}
		turn.ToolCalls = append(turn.ToolCalls, ToolCall{ID: id, Name: a.name, Args: args})
	}
	return turn, nil
}

func (p *OpenAI) Models(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	if p.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	}
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot reach %s: %v", p.name, p.baseURL, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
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
