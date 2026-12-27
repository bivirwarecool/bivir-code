package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"bivir.local/code/internal/config"
	"bivir.local/code/internal/llm"
)

func sseAnswer(text string) string {
	return fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\ndata: [DONE]\n\n", text)
}

func TestPoolRotatesKeysOnRateLimit(t *testing.T) {
	var mu sync.Mutex
	var keys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		keys = append(keys, key)
		mu.Unlock()
		if key == "bad-key" {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"Too many requests. Please try again later."}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(sseAnswer("ok")))
	}))
	defer srv.Close()

	h := newHarness(t)
	if err := h.cfg.Update(func(c *config.Config) {
		c.Providers["custom"] = config.ProviderConfig{
			APIKey: "bad-key", APIKeys: []string{"good-key"}, BaseURL: srv.URL,
		}
	}); err != nil {
		t.Fatal(err)
	}

	p, _, err := h.mgr.ResolveProvider("custom")
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	var events []llm.Event
	turn, err := p.Stream(context.Background(), llm.Request{Model: "m"}, func(ev llm.Event) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("Stream failed after key rotation: %v", err)
	}
	if turn.Text != "ok" || len(events) != 1 || events[0].Text != "ok" {
		t.Fatalf("turn = %+v, events = %+v", turn, events)
	}
	mu.Lock()
	gotKeys := append([]string(nil), keys...)
	mu.Unlock()
	if len(gotKeys) != 2 || gotKeys[0] != "bad-key" || gotKeys[1] != "good-key" {
		t.Fatalf("requests used keys %v, want [bad-key good-key]", gotKeys)
	}

	// The next request starts with the last working key.
	p2, _, err := h.mgr.ResolveProvider("custom")
	if err != nil {
		t.Fatalf("ResolveProvider #2: %v", err)
	}
	if _, err := p2.Stream(context.Background(), llm.Request{Model: "m"}, func(llm.Event) {}); err != nil {
		t.Fatalf("second Stream: %v", err)
	}
	mu.Lock()
	gotKeys = append([]string(nil), keys...)
	mu.Unlock()
	if len(gotKeys) != 3 || gotKeys[2] != "good-key" {
		t.Fatalf("requests after rotation = %v, want third request with good-key", gotKeys)
	}
}

func TestPoolRotatesInvalidKey(t *testing.T) {
	var mu sync.Mutex
	var keys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		keys = append(keys, key)
		mu.Unlock()
		if key == "revoked-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(sseAnswer("hello")))
	}))
	defer srv.Close()

	h := newHarness(t)
	if err := h.cfg.Update(func(c *config.Config) {
		c.Providers["custom"] = config.ProviderConfig{
			APIKey: "revoked-key", APIKeys: []string{"fresh-key"}, BaseURL: srv.URL,
		}
	}); err != nil {
		t.Fatal(err)
	}
	p, _, err := h.mgr.ResolveProvider("custom")
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	turn, err := p.Stream(context.Background(), llm.Request{Model: "m"}, func(llm.Event) {})
	if err != nil || turn.Text != "hello" {
		t.Fatalf("Stream = %+v, %v", turn, err)
	}
	mu.Lock()
	gotKeys := append([]string(nil), keys...)
	mu.Unlock()
	if len(gotKeys) != 2 || gotKeys[0] != "revoked-key" || gotKeys[1] != "fresh-key" {
		t.Fatalf("request keys = %v", gotKeys)
	}
}

func TestPoolAllKeysRateLimited(t *testing.T) {
	oldMin := poolMinRetryWait
	poolMinRetryWait = 10 * time.Millisecond
	defer func() { poolMinRetryWait = oldMin }()

	var mu sync.Mutex
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "0.01")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"Rate limit reached for requests","type":"rate_limit_exceeded","code":"rate_limit_exceeded"}}`))
	}))
	defer srv.Close()

	h := newHarness(t)
	if err := h.cfg.Update(func(c *config.Config) {
		c.Providers["custom"] = config.ProviderConfig{
			APIKey: "key-1", APIKeys: []string{"key-2"}, BaseURL: srv.URL,
		}
	}); err != nil {
		t.Fatal(err)
	}
	p, _, err := h.mgr.ResolveProvider("custom")
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	_, err = p.Stream(context.Background(), llm.Request{Model: "m"}, func(llm.Event) {})
	if err == nil {
		t.Fatal("expected rate limit error")
	}
	msg := err.Error()
	wantName := strings.TrimPrefix(srv.URL, "http://") // custom endpoint is named after its host
	for _, want := range []string{"all 2 API keys failed", "429", wantName} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error = %q, want %q", msg, want)
		}
	}
	if strings.Contains(msg, "Custom API") {
		t.Fatalf("custom provider should be named after its endpoint, got %q", msg)
	}
	if strings.Contains(msg, "check your API key") {
		t.Fatalf("rate limit error should not talk about an invalid key: %q", msg)
	}
	mu.Lock()
	got := requests
	mu.Unlock()
	if got != 4 {
		t.Fatalf("requests = %d, want 4 (2 keys × 2 rounds)", got)
	}
}

func TestPoolRetriesUpstreamThrottle(t *testing.T) {
	oldMin, oldBase, oldMax := poolMinRetryWait, poolTransientBaseWait, poolTransientMaxWait
	poolMinRetryWait, poolTransientBaseWait, poolTransientMaxWait = 5*time.Millisecond, 10*time.Millisecond, 40*time.Millisecond
	defer func() {
		poolMinRetryWait, poolTransientBaseWait, poolTransientMaxWait = oldMin, oldBase, oldMax
	}()

	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		// Same shape as TokenRouter's upstream throttle: no Retry-After and a
		// proxy error code instead of the user's own rate_limit_exceeded.
		_, _ = w.Write([]byte(`{"error":{"message":"Too many requests. Please try again later.","type":"bad_response_status_code","param":"","code":"bad_response_status_code"}}`))
	}))
	defer srv.Close()

	h := newHarness(t)
	if err := h.cfg.Update(func(c *config.Config) {
		c.Providers["custom"] = config.ProviderConfig{APIKey: "key-1", BaseURL: srv.URL}
	}); err != nil {
		t.Fatal(err)
	}
	p, _, err := h.mgr.ResolveProvider("custom")
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	_, err = p.Stream(context.Background(), llm.Request{Model: "m"}, func(llm.Event) {})
	if err == nil {
		t.Fatal("expected overloaded error")
	}
	msg := err.Error()
	wantName := strings.TrimPrefix(srv.URL, "http://") // custom endpoint is named after its host
	for _, want := range []string{"temporarily overloaded", "quota was not charged", wantName} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error = %q, want %q", msg, want)
		}
	}
	if requests != 4 {
		t.Fatalf("requests = %d, want 4 transient retry rounds", requests)
	}
	// The raw APIError must be classified as upstream throttling, while an
	// explicit rate_limit_exceeded must stay a real user rate limit.
	throttle := &llm.APIError{Provider: "reformboss", Status: 429, Code: "bad_response_status_code", Message: "Too many requests. Please try again later."}
	if !llm.IsUpstreamThrottle(throttle) || !llm.IsRateLimit(throttle) {
		t.Fatalf("upstream throttle misclassified")
	}
	genuine := &llm.APIError{Provider: "reformboss", Status: 429, Code: "rate_limit_exceeded", Message: "Rate limit reached"}
	if llm.IsUpstreamThrottle(genuine) || !llm.IsRateLimit(genuine) {
		t.Fatalf("genuine rate limit misclassified as upstream throttle")
	}
}

func TestConfigKeysAndRetryAfterParsing(t *testing.T) {
	t.Setenv("CUSTOM_TEST_KEY", "env-key")
	preset, _ := llm.PresetByID("openai")
	if preset.EnvKey != "OPENAI_API_KEY" {
		t.Fatalf("unexpected preset %+v", preset)
	}
	keys := llm.ConfigKeys(llm.Preset{EnvKey: "CUSTOM_TEST_KEY"}, config.ProviderConfig{
		APIKey: "primary", APIKeys: []string{"secondary", "primary", " ", "env-key"},
	})
	if strings.Join(keys, ",") != "primary,secondary,env-key" {
		t.Fatalf("ConfigKeys = %v", keys)
	}
}
