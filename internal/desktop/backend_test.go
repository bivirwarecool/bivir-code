package desktop

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bivir.local/code/internal/agent"
	"bivir.local/code/internal/config"
	"bivir.local/code/internal/skills"
	"bivir.local/code/internal/store"
)

type backendHarness struct {
	b       *Backend
	ws      string
	dataDir string
	events  chan any
	pushLog []any

	mu           sync.Mutex
	opened       []string
	titles       []string
	openErr      error
	openCalls    int
	opacity      int
	opacityCalls int
	winAction    string
	winCalls     int
	winMax       bool
}

func newHarness(t *testing.T) *backendHarness {
	t.Helper()
	ws := t.TempDir()
	dataDir := t.TempDir()
	t.Setenv("BIVIR_HOME", dataDir)
	// Keep unit tests offline: do not extract the speech runtime or download
	// the Whisper model in the background.
	t.Setenv("BIVIR_NO_VOICE_WARMUP", "1")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	st, err := store.New(filepath.Join(dataDir, "sessions"))
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	reg := skills.New(ws, dataDir)
	mgr := agent.NewManager(ws, cfg, st, reg)

	h := &backendHarness{ws: ws, dataDir: dataDir, events: make(chan any, 512)}
	h.b = NewBackend(BackendOptions{
		Version: "test",
		Root:    ws,
		DataDir: dataDir,
		Cfg:     cfg,
		Store:   st,
		Skills:  reg,
		Mgr:     mgr,
		Push: func(v any) {
			h.mu.Lock()
			h.pushLog = append(h.pushLog, v)
			h.mu.Unlock()
			select {
			case h.events <- v:
			default:
			}
		},
		SetTitle: func(title string) {
			h.mu.Lock()
			h.titles = append(h.titles, title)
			h.mu.Unlock()
		},
		OpenURL:  h.open,
		OpenPath: h.open,
		SetOpacity: func(percent int) {
			h.mu.Lock()
			h.opacity = percent
			h.opacityCalls++
			h.mu.Unlock()
		},
		WindowControl: func(action string) (bool, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.winCalls++
			h.winAction = action
			if action == "toggle_maximize" {
				h.winMax = !h.winMax
			}
			return h.winMax, nil
		},
	})
	t.Cleanup(h.b.Close)
	return h
}

func (h *backendHarness) open(path string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.openCalls++
	if h.openErr != nil {
		return h.openErr
	}
	h.opened = append(h.opened, path)
	return nil
}

func (h *backendHarness) call(method string, payload any, out any) error {
	var raw json.RawMessage
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		raw = data
	}
	res, err := h.b.Invoke(method, raw)
	if err != nil {
		return err
	}
	if out != nil {
		data, err := json.Marshal(res)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, out); err != nil {
			return err
		}
	}
	return nil
}

func (h *backendHarness) drainEvents() {
	for {
		select {
		case <-h.events:
		default:
			return
		}
	}
}

func (h *backendHarness) waitAgentEvent(t *testing.T, want string, timeout time.Duration) wireEvent {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case msg := <-h.events:
			m, ok := msg.(map[string]any)
			if !ok || m["type"] != "agent" {
				continue
			}
			ev, ok := m["event"].(wireEvent)
			if !ok {
				continue
			}
			if ev.Type == want {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out waiting for agent event %q", want)
		}
	}
}

// startScriptedBackendLLM serves an OpenAI-compatible SSE stream that asks for
// write_file on a user turn and wraps up after the tool result.
func startScriptedBackendLLM(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role       string          `json:"role"`
				Content    json.RawMessage `json:"content"`
				ToolCallID string          `json:"tool_call_id"`
				ToolCalls  []struct {
					ID       string `json:"id"`
					Function struct {
						Name string `json:"name"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		if len(req.Messages) == 0 {
			http.Error(w, "no messages", http.StatusBadRequest)
			return
		}
		last := req.Messages[len(req.Messages)-1]
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		send := func(payload string) {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
			if flusher != nil {
				flusher.Flush()
			}
		}
		switch last.Role {
		case "tool":
			name := "tool"
			for _, m := range req.Messages {
				for _, tc := range m.ToolCalls {
					if tc.ID == last.ToolCallID {
						name = tc.Function.Name
					}
				}
			}
			send(fmt.Sprintf(`{"choices":[{"delta":{"content":"Done: %s finished."},"finish_reason":"stop"}]}`, name))
			send(`{"usage":{"prompt_tokens":12,"completion_tokens":4}}`)
		default:
			send(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_write","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"agent-note.md\",\"content\":\"# agent note\\n\"}"}}]},"finish_reason":"tool_calls"}]}`)
			send(`{"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
		}
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv
}

// useScriptedLLM points the stored default draft at the local scripted server.
func (h *backendHarness) useScriptedLLM(t *testing.T) {
	t.Helper()
	srv := startScriptedBackendLLM(t)
	if err := h.b.opt.Cfg.Update(func(c *config.Config) {
		c.Providers["custom"] = config.ProviderConfig{BaseURL: srv.URL + "/v1"}
		c.DefaultProvider = "custom"
		c.DefaultModel = "scripted-model"
	}); err != nil {
		t.Fatalf("config.Update: %v", err)
	}
	h.b.mu.Lock()
	h.b.resetDraftLocked()
	h.b.mu.Unlock()
}

func waitPush(t *testing.T, ch <-chan any, wantType string, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case msg := <-ch:
			m, ok := msg.(map[string]any)
			if ok && m["type"] == wantType {
				return m
			}
		case <-deadline:
			t.Fatalf("timed out waiting for push %q", wantType)
		}
	}
}

func TestBootstrapAndConfigRPCs(t *testing.T) {
	h := newHarness(t)

	var boot struct {
		App       appInfo         `json:"app"`
		Config    uiConfig        `json:"config"`
		Providers []ProviderView  `json:"providers"`
		Skills    []SkillView     `json:"skills"`
		Sessions  []store.Summary `json:"sessions"`
		Current   CurrentView     `json:"current"`
	}
	if err := h.call("bootstrap", nil, &boot); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if boot.App.Workspace != h.ws || boot.App.DataDir != h.dataDir || boot.App.Version != "test" || boot.App.Platform != "windows" {
		t.Fatalf("unexpected app info: %+v", boot.App)
	}
	if boot.Config.Theme != "foundry" || boot.Config.Language != "en" || boot.Config.DefaultProvider != "" || boot.Config.DefaultModel != "" {
		t.Fatalf("unexpected config: %+v", boot.Config)
	}
	if boot.Config.Opacity != 94 {
		t.Fatalf("opacity = %d, want 94", boot.Config.Opacity)
	}
	if boot.Config.Blur != 10 {
		t.Fatalf("blur = %d, want 10", boot.Config.Blur)
	}
	if boot.Config.CustomTheme.Bg != "#0b0f11" || boot.Config.CustomTheme.Accent != "#f2b45c" {
		t.Fatalf("unexpected default custom theme: %+v", boot.Config.CustomTheme)
	}
	if boot.Config.PermissionMode != "ask" || boot.Config.AlwaysAllow == nil {
		t.Fatalf("unexpected permission config: %+v", boot.Config)
	}
	if len(boot.Providers) != 20 {
		t.Fatalf("providers = %d, want 20", len(boot.Providers))
	}
	freeProviders := map[string]bool{}
	for _, p := range boot.Providers {
		if p.ID == "demo" {
			t.Fatalf("offline demo provider still listed: %+v", p)
		}
		switch p.ID {
		case "kilo", "vireonix", "flm":
			if p.NeedsKey || !p.Configured || len(p.Models) == 0 {
				t.Fatalf("free provider %s should be ready without a key: %+v", p.ID, p)
			}
			freeProviders[p.ID] = true
		case "pollinations", "freeai":
			t.Fatalf("weak free provider %s should be removed", p.ID)
		}
	}
	if len(freeProviders) != 3 {
		t.Fatalf("free providers missing: %+v", freeProviders)
	}
	if !boot.Current.Draft || boot.Current.Provider != "" || boot.Current.Model != "" {
		t.Fatalf("unexpected current view: %+v", boot.Current)
	}
	if err := h.call("chat.send", map[string]any{"text": "hello"}, nil); err == nil || !strings.Contains(err.Error(), "Модель не выбрана") {
		t.Fatalf("unconfigured chat.send error = %v", err)
	}
	if boot.Sessions == nil || len(boot.Sessions) != 0 {
		t.Fatalf("sessions should start empty, got %+v", boot.Sessions)
	}

	// Language
	var cfgRes struct {
		Config uiConfig `json:"config"`
	}
	if err := h.call("config.set_language", map[string]any{"language": "en"}, &cfgRes); err != nil {
		t.Fatalf("config.set_language: %v", err)
	}
	if cfgRes.Config.Language != "en" {
		t.Fatalf("language = %q, want en", cfgRes.Config.Language)
	}
	if err := h.call("config.set_language", map[string]any{"language": "de"}, &cfgRes); err != nil {
		t.Fatalf("config.set_language de: %v", err)
	}
	if cfgRes.Config.Language != "de" {
		t.Fatalf("language = %q, want de", cfgRes.Config.Language)
	}
	if err := h.call("config.set_language", map[string]any{"language": "en"}, &cfgRes); err != nil {
		t.Fatalf("config.set_language back to en: %v", err)
	}
	if err := h.call("config.set_language", map[string]any{"language": "xx"}, nil); err == nil || !strings.Contains(err.Error(), "неизвестный язык") {
		t.Fatalf("invalid language error = %v", err)
	}
	if err := h.call("bootstrap", nil, &boot); err != nil {
		t.Fatalf("bootstrap after language: %v", err)
	}
	if boot.Config.Language != "en" {
		t.Fatalf("language did not persist: %q", boot.Config.Language)
	}

	// Window opacity
	if err := h.call("config.set_opacity", map[string]any{"opacity": 88}, &cfgRes); err != nil {
		t.Fatalf("config.set_opacity: %v", err)
	}
	if cfgRes.Config.Opacity != 88 {
		t.Fatalf("opacity = %d, want 88", cfgRes.Config.Opacity)
	}
	h.mu.Lock()
	gotOpacity, opacityCalls := h.opacity, h.opacityCalls
	h.mu.Unlock()
	if opacityCalls != 1 || gotOpacity != 88 {
		t.Fatalf("SetOpacity calls=%d value=%d, want 1/88", opacityCalls, gotOpacity)
	}
	if err := h.call("config.set_opacity", map[string]any{"opacity": 20}, nil); err == nil || !strings.Contains(err.Error(), "прозрачность") {
		t.Fatalf("invalid opacity error = %v", err)
	}

	// Custom title-bar window controls.
	var winRes struct {
		OK        bool `json:"ok"`
		Maximized bool `json:"maximized"`
	}
	if err := h.call("window.control", map[string]any{"action": "state"}, &winRes); err != nil || !winRes.OK || winRes.Maximized {
		t.Fatalf("window state: %+v err=%v", winRes, err)
	}
	if err := h.call("window.control", map[string]any{"action": "toggle_maximize"}, &winRes); err != nil || !winRes.Maximized {
		t.Fatalf("window toggle: %+v err=%v", winRes, err)
	}
	if err := h.call("window.control", map[string]any{"action": "minimize"}, &winRes); err != nil || !winRes.Maximized {
		t.Fatalf("window minimize: %+v err=%v", winRes, err)
	}
	if err := h.call("window.control", map[string]any{"action": "explode"}, nil); err == nil || !strings.Contains(err.Error(), "неизвестное действие окна") {
		t.Fatalf("invalid window action error = %v", err)
	}

	// Blur
	if err := h.call("config.set_blur", map[string]any{"blur": 16}, &cfgRes); err != nil {
		t.Fatalf("config.set_blur: %v", err)
	}
	if cfgRes.Config.Blur != 16 {
		t.Fatalf("blur = %d, want 16", cfgRes.Config.Blur)
	}
	if err := h.call("config.set_blur", map[string]any{"blur": 40}, nil); err == nil || !strings.Contains(err.Error(), "размытие") {
		t.Fatalf("invalid blur error = %v", err)
	}

	// Custom theme colors + selecting the custom theme.
	customColors := map[string]any{
		"bg": "#101820", "panel": "#16222c", "text": "#f0f4f8", "accent": "#5ac8fa",
		"accent2": "#ffd166", "user_bubble": "#1f3240", "code_bg": "#0b1117",
	}
	if err := h.call("config.set_custom_theme", customColors, &cfgRes); err != nil {
		t.Fatalf("config.set_custom_theme: %v", err)
	}
	ct := cfgRes.Config.CustomTheme
	if ct.Bg != "#101820" || ct.Panel != "#16222c" || ct.Accent != "#5ac8fa" || ct.Accent2 != "#ffd166" || ct.CodeBg != "#0b1117" {
		t.Fatalf("custom theme not saved: %+v", ct)
	}
	if err := h.call("config.set_custom_theme", map[string]any{
		"bg": "red", "panel": "#16222c", "text": "#f0f4f8", "accent": "#5ac8fa",
		"accent2": "#ffd166", "user_bubble": "#1f3240", "code_bg": "#0b1117",
	}, nil); err == nil || !strings.Contains(err.Error(), "некорректный цвет темы") {
		t.Fatalf("invalid custom color error = %v", err)
	}
	if err := h.call("config.set_theme", map[string]any{"theme": "custom"}, &cfgRes); err != nil {
		t.Fatalf("config.set_theme custom: %v", err)
	}
	if cfgRes.Config.Theme != "custom" {
		t.Fatalf("theme = %q, want custom", cfgRes.Config.Theme)
	}

	// Background image: store, serve over loopback, read back, and clear.
	const pngDataURL = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9Wl2nDkAAAAASUVORK5CYII="
	pngBytes, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(pngDataURL, "data:image/png;base64,"))
	var bgSet struct {
		Config uiConfig `json:"config"`
		Kind   string   `json:"kind"`
		URL    string   `json:"url"`
	}
	if err := h.call("background.set", map[string]any{"data_url": pngDataURL, "name": "bg.png"}, &bgSet); err != nil {
		t.Fatalf("background.set: %v", err)
	}
	if bgSet.Kind != "image" || bgSet.URL == "" {
		t.Fatalf("background.set result mismatch: %+v", bgSet)
	}
	fetchBackground := func(rawURL string) (int, string, []byte) {
		t.Helper()
		resp, err := http.Get(rawURL)
		if err != nil {
			t.Fatalf("GET background: %v", err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read background: %v", err)
		}
		return resp.StatusCode, resp.Header.Get("Content-Type"), body
	}
	if code, ctype, body := fetchBackground(bgSet.URL); code != 200 || ctype != "image/png" || string(body) != string(pngBytes) {
		t.Fatalf("served background mismatch: code=%d type=%q len=%d", code, ctype, len(body))
	}
	// Canvas palette extraction reads pixels from the null-origin UI document,
	// so the background server must allow anonymous cross-origin fetches.
	corsReq, err := http.NewRequest("GET", bgSet.URL, nil)
	if err != nil {
		t.Fatalf("background CORS request: %v", err)
	}
	corsReq.Header.Set("Origin", "null")
	corsResp, err := http.DefaultClient.Do(corsReq)
	if err != nil {
		t.Fatalf("GET background with Origin: %v", err)
	}
	_ = corsResp.Body.Close()
	if corsResp.StatusCode != 200 || corsResp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("background CORS headers: code=%d allow-origin=%q", corsResp.StatusCode, corsResp.Header.Get("Access-Control-Allow-Origin"))
	}
	bgFile := bgSet.Config.CustomTheme.BackgroundImage
	if bgFile == "" || bgSet.Config.CustomTheme.BackgroundName != "bg.png" {
		t.Fatalf("background not saved in config: %+v", bgSet.Config.CustomTheme)
	}
	if _, err := os.Stat(filepath.Join(h.dataDir, "backgrounds", bgFile)); err != nil {
		t.Fatalf("background file missing: %v", err)
	}
	var bgGet struct {
		URL  string `json:"url"`
		Name string `json:"name"`
		Kind string `json:"kind"`
	}
	if err := h.call("background.get", nil, &bgGet); err != nil {
		t.Fatalf("background.get: %v", err)
	}
	if bgGet.URL != bgSet.URL || bgGet.Name != "bg.png" || bgGet.Kind != "image" {
		t.Fatalf("background.get mismatch: %+v", bgGet)
	}

	// Video wallpaper: MP4 is stored and streamed with the right MIME type.
	const mp4DataURL = "data:video/mp4;base64,AAAAIGZ0eXBpc29tAAACAGlzb21pc28yYXZjMW1wNDE="
	if err := h.call("background.set", map[string]any{"data_url": mp4DataURL, "name": "loop.mp4"}, &bgSet); err != nil {
		t.Fatalf("background.set mp4: %v", err)
	}
	if bgSet.Kind != "video" || bgSet.URL == "" {
		t.Fatalf("video background.set result mismatch: %+v", bgSet)
	}
	if code, ctype, body := fetchBackground(bgSet.URL); code != 200 || ctype != "video/mp4" || len(body) == 0 {
		t.Fatalf("served video mismatch: code=%d type=%q len=%d", code, ctype, len(body))
	}
	if err := h.call("background.get", nil, &bgGet); err != nil {
		t.Fatalf("background.get video: %v", err)
	}
	if bgGet.Kind != "video" || bgGet.Name != "loop.mp4" || bgGet.URL != bgSet.URL {
		t.Fatalf("video background.get mismatch: %+v", bgGet)
	}
	if _, err := os.Stat(filepath.Join(h.dataDir, "backgrounds", bgFile)); !os.IsNotExist(err) {
		t.Fatalf("replaced background file still exists: %v", err)
	}
	if resp, err := http.Get(bgSet.URL); err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("video URL status = %d", resp.StatusCode)
		}
	} else {
		t.Fatalf("GET video URL: %v", err)
	}
	// Unknown files on the background server must 404.
	tokenPrefix := bgSet.URL[:strings.LastIndex(bgSet.URL, "/")+1]
	if resp, err := http.Get(tokenPrefix + "missing.mp4"); err != nil || resp.StatusCode != 404 {
		var code int
		if resp != nil {
			code = resp.StatusCode
			_ = resp.Body.Close()
		}
		t.Fatalf("missing background status = %d err=%v", code, err)
	}
	if err := h.call("background.set", map[string]any{"data_url": "data:image/svg+xml;base64,PHN2Zz48L3N2Zz4="}, nil); err == nil || !strings.Contains(err.Error(), "PNG, JPEG, WebP, GIF, MP4 и WebM") {
		t.Fatalf("unsupported background error = %v", err)
	}
	if err := h.call("background.clear", nil, &cfgRes); err != nil {
		t.Fatalf("background.clear: %v", err)
	}
	if cfgRes.Config.CustomTheme.BackgroundImage != "" || cfgRes.Config.CustomTheme.BackgroundName != "" {
		t.Fatalf("background not cleared: %+v", cfgRes.Config.CustomTheme)
	}
	if err := h.call("background.get", nil, &bgGet); err != nil || bgGet.URL != "" || bgGet.Kind != "" {
		t.Fatalf("background.get after clear: %+v err=%v", bgGet, err)
	}

	// Theme and permission mode
	if err := h.call("config.set_theme", map[string]any{"theme": "midnight"}, &cfgRes); err != nil {
		t.Fatalf("config.set_theme: %v", err)
	}
	if cfgRes.Config.Theme != "midnight" {
		t.Fatalf("theme = %q", cfgRes.Config.Theme)
	}
	if err := h.call("config.set_theme", map[string]any{"theme": "nope"}, nil); err == nil || !strings.Contains(err.Error(), "неизвестная тема") {
		t.Fatalf("invalid theme error = %v", err)
	}
	if err := h.call("session.set_permission_mode", map[string]any{"mode": "auto"}, &cfgRes); err != nil {
		t.Fatalf("set_permission_mode: %v", err)
	}
	if cfgRes.Config.PermissionMode != "auto" {
		t.Fatalf("permission mode = %q", cfgRes.Config.PermissionMode)
	}
	if err := h.call("session.set_permission_mode", map[string]any{"mode": "yolo"}, nil); err == nil {
		t.Fatal("invalid permission mode should fail")
	}

	// Providers: custom endpoint requires a Base URL, then stores key, URL and model.
	if err := h.call("providers.save", map[string]any{"id": "custom", "api_key": "", "base_url": ""}, nil); err == nil || !strings.Contains(err.Error(), "укажите Base URL") {
		t.Fatalf("custom without base URL error = %v", err)
	}
	if err := h.call("providers.save", map[string]any{"id": "demo", "api_key": "x"}, nil); err == nil {
		t.Fatal("saving demo provider should fail")
	}
	var provRes struct {
		Providers []ProviderView `json:"providers"`
	}
	if err := h.call("providers.save", map[string]any{
		"id": "custom", "api_key": "sk-test", "base_url": "https://example.test/v1/", "model": "my-model",
	}, &provRes); err != nil {
		t.Fatalf("providers.save: %v", err)
	}
	var custom *ProviderView
	for i := range provRes.Providers {
		if provRes.Providers[i].ID == "custom" {
			custom = &provRes.Providers[i]
		}
	}
	if custom == nil {
		t.Fatal("custom provider missing from response")
	}
	if !custom.Configured || !custom.HasKey || custom.KeySource != "config" {
		t.Fatalf("custom provider not configured: %+v", custom)
	}
	if custom.BaseURL != "https://example.test/v1" {
		t.Fatalf("base URL = %q, want trimmed custom URL", custom.BaseURL)
	}
	if !containsString(custom.Models, "my-model") || !containsString(custom.CustomModels, "my-model") || len(custom.PresetModels) != 0 {
		t.Fatalf("custom models not merged: %+v", custom)
	}

	// A custom endpoint may work without a key: Base URL alone keeps it configured.
	if err := h.call("providers.clear_key", map[string]any{"id": "custom"}, &provRes); err != nil {
		t.Fatalf("providers.clear_key: %v", err)
	}
	if err := h.call("providers.save", map[string]any{
		"id": "custom", "api_key": "", "base_url": "https://example.test/v1", "model": "",
	}, &provRes); err != nil {
		t.Fatalf("providers.save without key: %v", err)
	}
	custom = nil
	for i := range provRes.Providers {
		if provRes.Providers[i].ID == "custom" {
			custom = &provRes.Providers[i]
		}
	}
	if custom == nil || !custom.Configured || custom.HasKey {
		t.Fatalf("custom without key should stay configured: %+v", custom)
	}
	if custom.BaseURL != "https://example.test/v1" || !containsString(custom.Models, "my-model") {
		t.Fatalf("custom settings lost after key removal: %+v", custom)
	}

	// Model selection on the draft persists into bootstrap.
	var curRes struct {
		Current CurrentView `json:"current"`
	}
	if err := h.call("session.set_model", map[string]any{"provider": "custom", "model": "my-model"}, &curRes); err != nil {
		t.Fatalf("session.set_model: %v", err)
	}
	if curRes.Current.Provider != "custom" || curRes.Current.Model != "my-model" {
		t.Fatalf("draft model not applied: %+v", curRes.Current)
	}
	if err := h.call("session.set_model", map[string]any{"provider": "custom", "model": ""}, nil); err == nil {
		t.Fatal("empty model should fail")
	}
	if err := h.call("bootstrap", nil, &boot); err != nil {
		t.Fatalf("bootstrap after model: %v", err)
	}
	if boot.Current.Provider != "custom" || boot.Current.Model != "my-model" {
		t.Fatalf("draft model lost: %+v", boot.Current)
	}

	// Unknown methods and malformed payloads.
	if err := h.call("does.not.exist", nil, nil); err == nil || !strings.Contains(err.Error(), "неизвестный метод") {
		t.Fatalf("unknown method error = %v", err)
	}
	raw := json.RawMessage(`{"id": 42}`)
	if _, err := h.b.Invoke("sessions.open", raw); err == nil || !strings.Contains(err.Error(), "некорректный запрос") {
		t.Fatalf("malformed payload error = %v", err)
	}
}

func TestMultipleKeysDraftSearchPersistenceAndPreview(t *testing.T) {
	h := newHarness(t)

	// Mock OpenAI-compatible model list endpoint.
	modelServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"search-model-1"},{"id":"search-model-2"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer modelServer.Close()
	baseURL := modelServer.URL + "/v1"

	// Multiple API keys for one provider.
	var provRes struct {
		Providers []ProviderView `json:"providers"`
	}
	findCustom := func(list []ProviderView) *ProviderView {
		for i := range list {
			if list[i].ID == "custom" {
				return &list[i]
			}
		}
		return nil
	}
	if err := h.call("providers.save", map[string]any{"id": "custom", "api_key": "sk-first-key-1111", "base_url": baseURL}, &provRes); err != nil {
		t.Fatalf("save custom: %v", err)
	}
	for _, key := range []string{"sk-second-key-2222", "sk-third-key-3333"} {
		if err := h.call("providers.add_key", map[string]any{"id": "custom", "api_key": key}, &provRes); err != nil {
			t.Fatalf("add_key: %v", err)
		}
	}
	custom := findCustom(provRes.Providers)
	if custom == nil || custom.KeyCount != 3 || len(custom.KeyHints) != 3 {
		t.Fatalf("keys not stored: %+v", custom)
	}
	for _, hint := range custom.KeyHints {
		if strings.Contains(hint, "sk-first-key-1111") || strings.Contains(hint, "sk-second-key-2222") {
			t.Fatalf("key hint leaks full key: %q", hint)
		}
	}
	if err := h.call("providers.add_key", map[string]any{"id": "custom", "api_key": "   "}, nil); err == nil || !strings.Contains(err.Error(), "введите API-ключ") {
		t.Fatalf("empty add_key error = %v", err)
	}
	// Remove the primary key; the next key becomes primary.
	if err := h.call("providers.remove_key", map[string]any{"id": "custom", "index": 0}, &provRes); err != nil {
		t.Fatalf("remove_key: %v", err)
	}
	custom = findCustom(provRes.Providers)
	if custom == nil || custom.KeyCount != 2 {
		t.Fatalf("key not removed: %+v", custom)
	}
	cfgNow := h.b.opt.Cfg.Get()
	if cfgNow.Providers["custom"].APIKey != "sk-second-key-2222" || len(cfgNow.Providers["custom"].APIKeys) != 1 {
		t.Fatalf("primary key promotion failed: %+v", cfgNow.Providers["custom"])
	}
	if err := h.call("providers.remove_key", map[string]any{"id": "custom", "index": 9}, nil); err == nil || !strings.Contains(err.Error(), "ключ не найден") {
		t.Fatalf("invalid remove_key error = %v", err)
	}

	// Draft model search works without saving the provider config.
	h.drainEvents()
	var searchRes struct {
		Started bool `json:"started"`
	}
	if err := h.call("providers.search", map[string]any{"id": "groq", "api_key": "sk-draft", "base_url": baseURL}, &searchRes); err != nil || !searchRes.Started {
		t.Fatalf("providers.search: started=%v err=%v", searchRes.Started, err)
	}
	push := waitPush(t, h.events, "provider_search", 5*time.Second)
	if push["id"] != "groq" || push["ok"] != true {
		t.Fatalf("unexpected provider_search push: %+v", push)
	}
	models, _ := push["models"].([]string)
	if len(models) != 2 || models[0] != "search-model-1" {
		t.Fatalf("search models = %+v", push["models"])
	}
	// The search must not save Groq's draft credentials or URL.
	cfgAfterSearch := h.b.opt.Cfg.Get()
	if _, exists := cfgAfterSearch.Providers["groq"]; exists {
		t.Fatalf("draft search modified config: %+v", cfgAfterSearch.Providers["groq"])
	}
	if err := h.call("providers.search", map[string]any{"id": "custom", "api_key": "", "base_url": ""}, nil); err != nil {
		t.Fatalf("search with stored base URL should start: %v", err)
	}
	waitPush(t, h.events, "provider_search", 5*time.Second)

	// Saving a provider with a model persists it; the test endpoint persists live models too.
	var saveRes struct {
		Providers []ProviderView `json:"providers"`
	}
	if err := h.call("providers.save", map[string]any{"id": "openai", "api_key": "sk-test", "base_url": baseURL, "model": "my-openai-model"}, &saveRes); err != nil {
		t.Fatalf("save openai with base: %v", err)
	}
	var testRes struct {
		Started   bool           `json:"started"`
		Providers []ProviderView `json:"providers"`
	}
	if err := h.call("providers.test", map[string]any{"id": "openai", "api_key": "", "base_url": baseURL}, &testRes); err != nil || !testRes.Started {
		t.Fatalf("providers.test: started=%v err=%v", testRes.Started, err)
	}
	waitPush(t, h.events, "provider_test", 5*time.Second)
	cfgSaved := h.b.opt.Cfg.Get()
	if !containsString(cfgSaved.Providers["openai"].Models, "search-model-1") || !containsString(cfgSaved.Providers["openai"].Models, "my-openai-model") {
		t.Fatalf("fetched models not persisted: %+v", cfgSaved.Providers["openai"].Models)
	}

	// Selecting a model on a draft persists it as the default and keeps it in the provider's list.
	var setRes struct {
		Current CurrentView `json:"current"`
		Config  uiConfig    `json:"config"`
	}
	if err := h.call("session.set_model", map[string]any{"provider": "custom", "model": "persisted-model"}, &setRes); err != nil {
		t.Fatalf("session.set_model: %v", err)
	}
	if setRes.Current.Provider != "custom" || setRes.Current.Model != "persisted-model" {
		t.Fatalf("draft model not applied: %+v", setRes.Current)
	}
	if setRes.Config.DefaultProvider != "custom" || setRes.Config.DefaultModel != "persisted-model" {
		t.Fatalf("draft selection not saved as default: %+v", setRes.Config)
	}
	// Reload from disk: model selection survives a restart.
	cfg2, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load reload: %v", err)
	}
	reloaded := cfg2.Get()
	if reloaded.DefaultProvider != "custom" || reloaded.DefaultModel != "persisted-model" {
		t.Fatalf("default model lost after restart: %+v", reloaded)
	}
	if !containsString(reloaded.Providers["custom"].Models, "persisted-model") {
		t.Fatalf("selected model lost from provider list: %+v", reloaded.Providers["custom"].Models)
	}
	var boot struct {
		Current CurrentView `json:"current"`
	}
	if err := h.call("bootstrap", nil, &boot); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if boot.Current.Provider != "custom" || boot.Current.Model != "persisted-model" {
		t.Fatalf("bootstrap draft model = %+v", boot.Current)
	}

	// Built-in preview server serves the current workspace and follows workspace switches.
	if err := os.WriteFile(filepath.Join(h.ws, "index.html"), []byte("<h1>First site</h1>"), 0o644); err != nil {
		t.Fatalf("write preview file: %v", err)
	}
	var previewRes struct {
		BaseURL string `json:"base_url"`
	}
	if err := h.call("preview.info", nil, &previewRes); err != nil || !strings.HasPrefix(previewRes.BaseURL, "http://127.0.0.1:") {
		t.Fatalf("preview.info: %+v err=%v", previewRes, err)
	}
	getBody := func(url string) (int, string) {
		resp, err := http.Get(url)
		if err != nil {
			t.Fatalf("GET %s: %v", url, err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data)
	}
	if code, body := getBody(previewRes.BaseURL + "index.html"); code != 200 || !strings.Contains(body, "First site") {
		t.Fatalf("preview first workspace: %d %q", code, body)
	}
	ws2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws2, "site.html"), []byte("<h1>Second site</h1>"), 0o644); err != nil {
		t.Fatalf("write second preview file: %v", err)
	}
	if err := h.call("app.set_workspace", map[string]any{"path": ws2}, nil); err != nil {
		t.Fatalf("set_workspace: %v", err)
	}
	if code, body := getBody(previewRes.BaseURL + "site.html"); code != 200 || !strings.Contains(body, "Second site") {
		t.Fatalf("preview second workspace: %d %q", code, body)
	}
	if _, body := getBody(previewRes.BaseURL + "index.html"); strings.Contains(body, "First site") {
		t.Fatalf("old workspace file should not be served: %q", body)
	}
}

func TestChatApprovalAndPersistence(t *testing.T) {
	h := newHarness(t)
	h.useScriptedLLM(t)

	if err := h.call("chat.send", map[string]any{"text": "   "}, nil); err == nil || !strings.Contains(err.Error(), "сообщение пустое") {
		t.Fatalf("empty message error = %v", err)
	}

	var sendRes struct {
		Current  CurrentView     `json:"current"`
		Sessions []store.Summary `json:"sessions"`
	}
	if err := h.call("chat.send", map[string]any{"text": "Create a note file"}, &sendRes); err != nil {
		t.Fatalf("chat.send: %v", err)
	}
	if sendRes.Current.Draft || sendRes.Current.ID == "" || sendRes.Current.Provider != "custom" || sendRes.Current.Model != "scripted-model" {
		t.Fatalf("unexpected draft send response: %+v", sendRes.Current)
	}
	if len(sendRes.Sessions) != 1 || sendRes.Sessions[0].ID != sendRes.Current.ID {
		t.Fatalf("session not listed after send: %+v", sendRes.Sessions)
	}
	sessionID := sendRes.Current.ID

	ap := h.waitAgentEvent(t, "approval_request", 5*time.Second)
	if ap.Approval == nil || ap.Approval.Name != "write_file" || ap.Approval.Summary != "agent-note.md" || ap.Approval.ID == "" {
		t.Fatalf("unexpected approval event: %+v", ap.Approval)
	}
	var openRes struct {
		Current CurrentView `json:"current"`
	}
	if err := h.call("sessions.open", map[string]any{"id": sessionID}, &openRes); err != nil {
		t.Fatalf("sessions.open during approval: %v", err)
	}
	if len(openRes.Current.Approvals) != 1 || !openRes.Current.Running {
		t.Fatalf("pending approval missing from view: running=%v approvals=%+v", openRes.Current.Running, openRes.Current.Approvals)
	}

	// Approve and wait for the run to finish.
	var approveRes struct {
		OK bool `json:"ok"`
	}
	if err := h.call("chat.approve", map[string]any{"approval_id": ap.Approval.ID, "decision": "once"}, &approveRes); err != nil || !approveRes.OK {
		t.Fatalf("chat.approve: ok=%v err=%v", approveRes.OK, err)
	}
	done := h.waitAgentEvent(t, "done", 5*time.Second)
	if done.Cancelled {
		t.Fatal("run unexpectedly cancelled")
	}
	if err := h.call("chat.approve", map[string]any{"approval_id": "missing", "decision": "once"}, nil); err == nil {
		t.Fatal("approving a missing approval should fail")
	}

	if err := h.call("sessions.open", map[string]any{"id": sessionID}, &openRes); err != nil {
		t.Fatalf("sessions.open after done: %v", err)
	}
	cur := openRes.Current
	if cur.Running || len(cur.Approvals) != 0 {
		t.Fatalf("run still active after done: %+v", cur)
	}
	if len(cur.Messages) != 4 {
		t.Fatalf("messages = %d, want 4 (user, assistant tool_call, tool result, final assistant)", len(cur.Messages))
	}
	if cur.Messages[0].Role != "user" || cur.Messages[1].Role != "assistant" || len(cur.Messages[1].ToolCalls) != 1 || cur.Messages[1].ToolCalls[0].Name != "write_file" {
		t.Fatalf("unexpected transcript head: %+v", cur.Messages[:2])
	}
	if cur.Messages[2].Role != "tool" || cur.Messages[2].ToolName != "write_file" {
		t.Fatalf("unexpected tool message: %+v", cur.Messages[2])
	}
	if cur.Usage.Input <= 0 || cur.Usage.Output <= 0 {
		t.Fatalf("usage not recorded: %+v", cur.Usage)
	}
	created, err := os.ReadFile(filepath.Join(h.ws, "agent-note.md"))
	if err != nil {
		t.Fatalf("write_file did not create the file: %v", err)
	}
	if !strings.Contains(string(created), "# agent note") {
		t.Fatalf("created file content = %q", created)
	}
	if title := lastString(h.snapshotTitles()); title != "" && !strings.Contains(title, "bivir") && !strings.Contains(title, "Create") {
		t.Fatalf("unexpected window title: %q", title)
	}

	// Rename persists and pushes the updated session list.
	h.drainEvents()
	var renameRes struct {
		Current  CurrentView     `json:"current"`
		Sessions []store.Summary `json:"sessions"`
	}
	if err := h.call("sessions.rename", map[string]any{"id": sessionID, "title": "  Renamed chat  "}, &renameRes); err != nil {
		t.Fatalf("sessions.rename: %v", err)
	}
	if renameRes.Current.Title != "Renamed chat" || len(renameRes.Sessions) != 1 || renameRes.Sessions[0].Title != "Renamed chat" {
		t.Fatalf("rename result = %+v / %+v", renameRes.Current, renameRes.Sessions)
	}
	if err := h.call("sessions.rename", map[string]any{"id": sessionID, "title": "   "}, nil); err == nil {
		t.Fatal("empty rename should fail")
	}
	m := waitPush(t, h.events, "sessions", 2*time.Second)
	sessions, _ := m["sessions"].([]store.Summary)
	if len(sessions) != 1 || sessions[0].Title != "Renamed chat" {
		t.Fatalf("sessions push = %+v", m["sessions"])
	}

	// A fresh store sees the persisted session and transcript.
	st2, err := store.New(filepath.Join(h.dataDir, "sessions"))
	if err != nil {
		t.Fatalf("store.New reload: %v", err)
	}
	reloaded, err := st2.Get(sessionID)
	if err != nil {
		t.Fatalf("stored session missing: %v", err)
	}
	if reloaded.Title != "Renamed chat" || len(reloaded.Messages) != 4 {
		t.Fatalf("reloaded session = %+v", reloaded)
	}

	// Delete returns to a fresh draft and removes the session from disk.
	var delRes struct {
		Current  CurrentView     `json:"current"`
		Sessions []store.Summary `json:"sessions"`
	}
	if err := h.call("sessions.delete", map[string]any{"id": sessionID}, &delRes); err != nil {
		t.Fatalf("sessions.delete: %v", err)
	}
	if !delRes.Current.Draft || delRes.Current.ID != "" || len(delRes.Sessions) != 0 {
		t.Fatalf("delete result: current=%+v sessions=%+v", delRes.Current, delRes.Sessions)
	}
	if _, err := st2.Get(sessionID); err == nil {
		t.Fatal("deleted session still on disk")
	}
	if err := h.call("sessions.open", map[string]any{"id": sessionID}, nil); err == nil || !strings.Contains(err.Error(), "сессия не найдена") {
		t.Fatalf("open deleted session error = %v", err)
	}
}

func TestProviderTestUnknownRejected(t *testing.T) {
	h := newHarness(t)
	if err := h.call("providers.test", map[string]any{"id": "demo"}, nil); err == nil || !strings.Contains(err.Error(), "неизвестный провайдер") {
		t.Fatalf("removed demo provider should be rejected, err = %v", err)
	}
}

func TestOpenURLRestrictions(t *testing.T) {
	h := newHarness(t)

	for _, raw := range []string{"https://example.com/docs", "http://example.com", "mailto:user@example.com"} {
		var res struct {
			OK bool `json:"ok"`
		}
		if err := h.call("app.open_url", map[string]any{"url": raw}, &res); err != nil || !res.OK {
			t.Fatalf("open_url %q: ok=%v err=%v", raw, res.OK, err)
		}
	}
	if err := h.call("app.open_workspace", nil, nil); err != nil {
		t.Fatalf("open_workspace: %v", err)
	}
	h.mu.Lock()
	opened := append([]string{}, h.opened...)
	h.mu.Unlock()
	want := []string{"https://example.com/docs", "http://example.com", "mailto:user@example.com", h.ws}
	if len(opened) != len(want) {
		t.Fatalf("opened = %v, want %v", opened, want)
	}
	for i := range want {
		if opened[i] != want[i] {
			t.Fatalf("opened[%d] = %q, want %q", i, opened[i], want[i])
		}
	}

	bad := []struct {
		url string
		err string
	}{
		{"javascript:alert(1)", "поддерживаются только http, https и mailto"},
		{"file:///C:/Windows/win.ini", "поддерживаются только http, https и mailto"},
		{"", "поддерживаются только http, https и mailto"},
		{"https://example.com/" + strings.Repeat("a", 2100), "слишком длинная ссылка"},
	}
	for _, tc := range bad {
		err := h.call("app.open_url", map[string]any{"url": tc.url}, nil)
		if err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Fatalf("open_url %q error = %v, want %q", tc.url, err, tc.err)
		}
	}
	h.mu.Lock()
	calls := h.openCalls
	h.mu.Unlock()
	if calls != len(want) {
		t.Fatalf("rejected URLs reached the OS handler: calls = %d, want %d", calls, len(want))
	}
}

func TestWorkspaceListingSwitchAndTools(t *testing.T) {
	h := newHarness(t)
	h.useScriptedLLM(t)
	ws2 := t.TempDir()

	// A workspace skill and a couple of folders in the second location.
	skillDir := filepath.Join(ws2, ".bivir", "skills", "new-ws-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir skill: %v", err)
	}
	skillMD := "---\nname: New WS Skill\ndescription: Belongs to the second workspace\n---\n\n# Body\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillMD), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}
	for _, name := range []string{"alpha", "beta"} {
		if err := os.MkdirAll(filepath.Join(ws2, name), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws2, "note.txt"), []byte("not a folder"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	// Directory browser: drive roots, quick places and folder listing.
	var listing dirListing
	if err := h.call("fs.list_dirs", map[string]any{"path": ""}, &listing); err != nil {
		t.Fatalf("fs.list_dirs roots: %v", err)
	}
	if len(listing.Roots) == 0 {
		t.Fatal("no drive roots returned")
	}
	if len(listing.Places) == 0 || listing.Places[0].ID != "home" || listing.Places[0].Path == "" {
		t.Fatalf("quick places missing: %+v", listing.Places)
	}
	if listing.Path != "" || len(listing.Dirs) != 0 {
		t.Fatalf("root listing should not have a path or dirs: %+v", listing)
	}
	if err := h.call("fs.list_dirs", map[string]any{"path": ws2}, &listing); err != nil {
		t.Fatalf("fs.list_dirs workspace: %v", err)
	}
	if listing.Path != ws2 || listing.Name != filepath.Base(ws2) || listing.Parent != filepath.Dir(ws2) {
		t.Fatalf("listing metadata = %+v", listing)
	}
	names := make([]string, 0, len(listing.Dirs))
	for _, d := range listing.Dirs {
		names = append(names, d.Name)
		if !filepath.IsAbs(d.Path) {
			t.Errorf("dir path is not absolute: %q", d.Path)
		}
	}
	for _, want := range []string{".bivir", "alpha", "beta"} {
		if !containsString(names, want) {
			t.Errorf("dir listing missing %q: %v", want, names)
		}
	}
	if containsString(names, "note.txt") {
		t.Errorf("files should not be listed as folders: %v", names)
	}
	if err := h.call("fs.list_dirs", map[string]any{"path": filepath.Join(ws2, "does-not-exist")}, nil); err == nil || !strings.Contains(err.Error(), "папка не найдена") {
		t.Fatalf("missing folder listing error = %v", err)
	}

	// Folder creation inside the browsed folder.
	var created struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := h.call("fs.create_dir", map[string]any{"path": ws2, "name": "fresh project"}, &created); err != nil {
		t.Fatalf("fs.create_dir: %v", err)
	}
	if created.Name != "fresh project" || created.Path != filepath.Join(ws2, "fresh project") {
		t.Fatalf("fs.create_dir result = %+v", created)
	}
	if st, err := os.Stat(created.Path); err != nil || !st.IsDir() {
		t.Fatalf("created folder missing: %v", err)
	}
	if err := h.call("fs.list_dirs", map[string]any{"path": ws2}, &listing); err != nil {
		t.Fatalf("fs.list_dirs after create: %v", err)
	}
	foundNew := false
	for _, d := range listing.Dirs {
		if d.Name == "fresh project" {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatalf("created folder not listed: %+v", listing.Dirs)
	}
	for _, bad := range []string{"", "   ", ".", "..", "a/b", `a\b`, "bad:name", "CON", "trail."} {
		if err := h.call("fs.create_dir", map[string]any{"path": ws2, "name": bad}, nil); err == nil {
			t.Fatalf("fs.create_dir accepted invalid name %q", bad)
		}
	}
	if err := h.call("fs.create_dir", map[string]any{"path": ws2, "name": "fresh project"}, nil); err == nil || !strings.Contains(err.Error(), "существует") {
		t.Fatalf("duplicate folder error = %v", err)
	}
	if err := h.call("fs.create_dir", map[string]any{"path": filepath.Join(ws2, "nope"), "name": "x"}, nil); err == nil || !strings.Contains(err.Error(), "не найдена") {
		t.Fatalf("missing parent error = %v", err)
	}

	type switchRes struct {
		OK       bool            `json:"ok"`
		Path     string          `json:"path"`
		App      appInfo         `json:"app"`
		Skills   []SkillView     `json:"skills"`
		Sessions []store.Summary `json:"sessions"`
		Current  CurrentView     `json:"current"`
	}
	var res switchRes

	// Switching the workspace updates app info, skills, draft and the tool root.
	if err := h.call("app.set_workspace", map[string]any{"path": ws2}, &res); err != nil {
		t.Fatalf("app.set_workspace: %v", err)
	}
	if !res.OK || res.App.Workspace != ws2 || res.App.WorkspaceName != filepath.Base(ws2) {
		t.Fatalf("set_workspace result = %+v", res)
	}
	if res.Path != ws2 || !res.Current.Draft || res.Current.ID != "" || res.Current.Workspace != ws2 {
		t.Fatalf("draft did not adopt the new workspace: %+v / %+v", res.Path, res.Current)
	}
	foundSkill := false
	for _, sk := range res.Skills {
		if sk.ID == "new-ws-skill" {
			foundSkill = true
		}
	}
	if !foundSkill {
		t.Fatalf("new workspace skill missing: %+v", res.Skills)
	}

	// Missing folder validation.
	if err := h.call("app.set_workspace", map[string]any{"path": filepath.Join(ws2, "does-not-exist")}, nil); err == nil || !strings.Contains(err.Error(), "папка не найдена") {
		t.Fatalf("missing workspace error = %v", err)
	}

	// Sending in the new workspace uses the new tool root and records it on the session.
	var sendRes struct {
		Current CurrentView `json:"current"`
	}
	if err := h.call("chat.send", map[string]any{"text": "Create a note file"}, &sendRes); err != nil {
		t.Fatalf("chat.send in new workspace: %v", err)
	}
	sess, err := h.b.opt.Store.Get(sendRes.Current.ID)
	if err != nil {
		t.Fatalf("stored session: %v", err)
	}
	if sess.Workspace != ws2 {
		t.Fatalf("session workspace = %q, want %q", sess.Workspace, ws2)
	}
	ap := h.waitAgentEvent(t, "approval_request", 5*time.Second)
	if ap.Approval == nil {
		t.Fatal("approval missing")
	}

	// Switching while a run is waiting for approval must be refused.
	if err := h.call("app.set_workspace", map[string]any{"path": h.ws}, nil); err == nil || !strings.Contains(err.Error(), "дождитесь завершения ответа") {
		t.Fatalf("busy workspace switch error = %v", err)
	}
	if err := h.call("chat.approve", map[string]any{"approval_id": ap.Approval.ID, "decision": "once"}, nil); err != nil {
		t.Fatalf("approve: %v", err)
	}
	h.waitAgentEvent(t, "done", 5*time.Second)
	if _, err := os.Stat(filepath.Join(ws2, "agent-note.md")); err != nil {
		t.Fatalf("tool did not write into the new workspace: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.ws, "agent-note.md")); err == nil {
		t.Fatal("tool wrote into the old workspace after switching")
	}

	// After the run finishes the switch is allowed again. The open chat stays
	// open and moves to the new folder.
	if err := h.call("app.set_workspace", map[string]any{"path": h.ws}, &res); err != nil {
		t.Fatalf("set_workspace after done: %v", err)
	}
	if res.App.Workspace != h.ws {
		t.Fatalf("workspace after set = %q, want %q", res.App.Workspace, h.ws)
	}
	if res.Current.ID != sendRes.Current.ID || res.Current.Workspace != h.ws || res.Current.Draft {
		t.Fatalf("current chat after switch = %+v", res.Current)
	}
	if sess2, err := h.b.opt.Store.Get(sendRes.Current.ID); err != nil || sess2.Workspace != h.ws {
		t.Fatalf("stored session workspace after switch = %q err=%v", sess2.Workspace, err)
	}
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func lastString(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[len(list)-1]
}

func (h *backendHarness) snapshotTitles() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.titles...)
}
