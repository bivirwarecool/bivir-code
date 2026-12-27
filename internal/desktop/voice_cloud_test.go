package desktop

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bivir.local/code/internal/config"
)

func testSpeechChunk() []byte {
	b := make([]byte, 3200)
	for i := 0; i < len(b); i += 2 {
		binary.LittleEndian.PutUint16(b[i:i+2], uint16(int16(3000)))
	}
	return b
}

func testSilenceChunk() []byte { return make([]byte, 3200) }

func TestCollectUtteranceAutoStop(t *testing.T) {
	ch := make(chan []byte, 16)
	finish := make(chan struct{}, 1)
	ch <- testSpeechChunk()
	ch <- testSpeechChunk()
	ch <- testSpeechChunk()
	for i := 0; i < 10; i++ {
		ch <- testSilenceChunk()
	}
	close(ch)
	pcm, ok := collectUtterance(context.Background(), ch, finish)
	if !ok {
		t.Fatal("expected utterance")
	}
	if len(pcm) != 3*3200+7*3200 {
		t.Fatalf("unexpected pcm length %d (expected speech + 700ms silence)", len(pcm))
	}
}

func TestCollectUtteranceManualFinish(t *testing.T) {
	ch := make(chan []byte, 16)
	finish := make(chan struct{}, 1)
	ch <- testSpeechChunk()
	ch <- testSpeechChunk()
	ch <- testSpeechChunk()
	finish <- struct{}{}
	pcm, ok := collectUtterance(context.Background(), ch, finish)
	if !ok || len(pcm) == 0 {
		t.Fatalf("manual finish should return audio, ok=%v len=%d", ok, len(pcm))
	}
	// Too short: manual finish right away returns nothing to transcribe.
	ch2 := make(chan []byte, 4)
	finish2 := make(chan struct{}, 1)
	ch2 <- testSpeechChunk()
	finish2 <- struct{}{}
	if _, ok := collectUtterance(context.Background(), ch2, finish2); ok {
		t.Fatal("too short audio should not be transcribed")
	}
}

func TestCollectUtteranceCancelAndIdle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := collectUtterance(ctx, make(chan []byte), make(chan struct{})); ok {
		t.Fatal("canceled context should return no audio")
	}

	ch := make(chan []byte, 200)
	for i := 0; i < 100; i++ {
		ch <- testSilenceChunk()
	}
	close(ch)
	if _, ok := collectUtterance(context.Background(), ch, make(chan struct{})); ok {
		t.Fatal("silence only should not be transcribed")
	}
}

func TestBuildWAVHeader(t *testing.T) {
	pcm := []byte{1, 2, 3, 4}
	wav := buildWAV(pcm, 16000)
	if len(wav) != 48 {
		t.Fatalf("wav len = %d", len(wav))
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" || string(wav[36:40]) != "data" {
		t.Fatalf("bad wav markers: %q %q %q", wav[0:4], wav[8:12], wav[36:40])
	}
	if got := binary.LittleEndian.Uint32(wav[24:28]); got != 16000 {
		t.Fatalf("sample rate = %d", got)
	}
	if got := binary.LittleEndian.Uint32(wav[40:44]); got != 4 {
		t.Fatalf("data size = %d", got)
	}
}

func TestPickSTTProvider(t *testing.T) {
	customCfg := func() config.Config {
		c := config.Defaults()
		c.DefaultProvider = "custom"
		c.DefaultModel = "m"
		c.Providers["custom"] = config.ProviderConfig{APIKey: "k", BaseURL: "https://api.tokenrouter.com/v1"}
		return c
	}
	if vp, ok := pickSTTProvider(customCfg()); !ok || vp.ID != "custom" || vp.APIKey != "k" {
		t.Fatalf("expected custom provider, got %+v ok=%v", vp, ok)
	}

	c := config.Defaults()
	c.DefaultProvider = "anthropic"
	c.Providers["anthropic"] = config.ProviderConfig{APIKey: "ak"}
	if _, ok := pickSTTProvider(c); ok {
		t.Fatal("anthropic alone cannot transcribe audio")
	}
	c.Providers["groq"] = config.ProviderConfig{APIKey: "gk"}
	if vp, ok := pickSTTProvider(c); !ok || vp.ID != "groq" {
		t.Fatalf("expected groq fallback, got %+v ok=%v", vp, ok)
	}

	c = config.Defaults()
	c.Providers["groq"] = config.ProviderConfig{APIKey: "gk"}
	c.Providers["openai"] = config.ProviderConfig{APIKey: "ok"}
	c.VoiceProvider = "openai"
	c.VoiceModel = "whisper-1"
	if vp, ok := pickSTTProvider(c); !ok || vp.ID != "openai" || vp.BaseURL != "https://api.openai.com/v1" {
		t.Fatalf("voice_provider override not honored: %+v ok=%v", vp, ok)
	}
}

func TestSTTAttempts(t *testing.T) {
	router := sttProvider{ID: "custom", BaseURL: "https://api.tokenrouter.com/v1"}
	attempts := sttAttempts(router, "")
	if len(attempts) == 0 || attempts[0].Kind != "audiochat" || attempts[0].Model != "openai/gpt-audio-mini" {
		t.Fatalf("router attempts = %+v", attempts)
	}
	override := sttAttempts(router, "my/model")
	if len(override) == 0 || override[0].Kind != "audiochat" || override[0].Model != "my/model" {
		t.Fatalf("router override attempts = %+v", override)
	}
	openai := sttAttempts(sttProvider{ID: "openai", BaseURL: "https://api.openai.com/v1"}, "")
	if len(openai) != 2 || openai[0].Kind != "endpoint" || openai[0].Model != "gpt-4o-mini-transcribe" || openai[1].Model != "whisper-1" {
		t.Fatalf("openai attempts = %+v", openai)
	}
	if !isRouterBase("https://api.tokenrouter.com/v1") || isRouterBase("http://127.0.0.1:8080/v1") {
		t.Fatal("isRouterBase mismatch")
	}
}

func TestTranscribeEndpointMultipart(t *testing.T) {
	var gotModel, gotLang, gotAuth, gotText string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || !strings.HasPrefix(mediaType, "multipart/") {
			t.Errorf("content type = %q", r.Header.Get("Content-Type"))
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("multipart: %v", err)
			}
			data, _ := io.ReadAll(part)
			switch part.FormName() {
			case "model":
				gotModel = string(data)
			case "language":
				gotLang = string(data)
			case "file":
				gotText = string(data[:4])
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"text": " Привет, мир "})
	}))
	defer srv.Close()
	vp := sttProvider{ID: "openai", Name: "OpenAI", BaseURL: srv.URL + "/v1", APIKey: "secret"}
	text, err := transcribeSpeech(context.Background(), vp, "", "ru", []byte("RIFFxxxx"))
	if err != nil {
		t.Fatalf("transcribeSpeech: %v", err)
	}
	if text != "Привет, мир" {
		t.Fatalf("text = %q", text)
	}
	if gotModel != "gpt-4o-mini-transcribe" || gotLang != "ru" || gotAuth != "Bearer secret" || gotText != "RIFF" {
		t.Fatalf("request fields: model=%q lang=%q auth=%q file=%q", gotModel, gotLang, gotAuth, gotText)
	}
}

func TestTranscribeFallsBackToAudioChat(t *testing.T) {
	var chatCalls int
	var audioFormat string
	var audioData string
	var langHint string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/audio/transcriptions":
			http.Error(w, `{"error":{"message":"not supported"}}`, http.StatusNotFound)
		case "/v1/chat/completions":
			chatCalls++
			var body struct {
				Model    string `json:"model"`
				Messages []struct {
					Role    string          `json:"role"`
					Content json.RawMessage `json:"content"`
				} `json:"messages"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			for _, m := range body.Messages {
				var parts []struct {
					Type       string `json:"type"`
					Text       string `json:"text"`
					InputAudio struct {
						Data   string `json:"data"`
						Format string `json:"format"`
					} `json:"input_audio"`
				}
				if json.Unmarshal(m.Content, &parts) != nil {
					continue
				}
				for _, p := range parts {
					if p.Type == "text" {
						langHint = p.Text
					}
					if p.Type == "input_audio" {
						audioData = p.InputAudio.Data
						audioFormat = p.InputAudio.Format
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Привет из аудио"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	vp := sttProvider{ID: "custom", Name: "Custom API", BaseURL: srv.URL + "/v1", APIKey: "k"}
	wav := buildWAV(testSpeechChunk(), 16000)
	text, err := transcribeSpeech(context.Background(), vp, "", "ru", wav)
	if err != nil {
		t.Fatalf("transcribeSpeech: %v", err)
	}
	if text != "Привет из аудио" {
		t.Fatalf("text = %q", text)
	}
	if chatCalls != 1 || audioFormat != "wav" || audioData != base64.StdEncoding.EncodeToString(wav) {
		t.Fatalf("audio chat payload: calls=%d format=%q dataLen=%d", chatCalls, audioFormat, len(audioData))
	}
	if !strings.Contains(langHint, "Russian") {
		t.Fatalf("language hint missing Russian: %q", langHint)
	}
}

func TestTranscribeDoesNotFallbackOnServerError(t *testing.T) {
	var chatCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			chatCalls++
		}
		http.Error(w, `{"error":{"message":"upstream down"}}`, http.StatusInternalServerError)
	}))
	defer srv.Close()
	vp := sttProvider{ID: "custom", Name: "Custom API", BaseURL: srv.URL + "/v1", APIKey: "k"}
	if _, err := transcribeSpeech(context.Background(), vp, "", "ru", buildWAV(testSpeechChunk(), 16000)); err == nil {
		t.Fatal("expected error")
	}
	if chatCalls != 0 {
		t.Fatalf("should not fall back on HTTP 500, chatCalls=%d", chatCalls)
	}
}

func TestTranscribeAudioChatArrayContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":[{"type":"text","text":"Hello "},{"type":"text","text":"world"}]}}]}`))
	}))
	defer srv.Close()
	vp := sttProvider{ID: "custom", Name: "Custom API", BaseURL: srv.URL + "/v1", APIKey: "k"}
	text, err := transcribeAudioChat(context.Background(), vp, "openai/gpt-audio-mini", "en", buildWAV(testSpeechChunk(), 16000))
	if err != nil {
		t.Fatalf("transcribeAudioChat: %v", err)
	}
	if text != "Hello world" {
		t.Fatalf("text = %q", text)
	}
}

func TestTranscribeGemini(t *testing.T) {
	var gotKey, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.URL.Query().Get("key")
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			Contents []struct {
				Parts []struct {
					InlineData struct {
						MimeType string `json:"mime_type"`
						Data     string `json:"data"`
					} `json:"inline_data"`
				} `json:"parts"`
			} `json:"contents"`
		}
		if err := json.Unmarshal(body, &payload); err != nil || len(payload.Contents) == 0 || payload.Contents[0].Parts[0].InlineData.MimeType != "audio/wav" {
			t.Errorf("unexpected gemini payload: %s", string(body))
		}
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"Bonjour"}]}}]}`))
	}))
	defer srv.Close()
	vp := sttProvider{ID: "gemini", Name: "Google Gemini", BaseURL: srv.URL + "/v1beta", APIKey: "gkey"}
	text, err := transcribeSpeech(context.Background(), vp, "", "fr", buildWAV(testSpeechChunk(), 16000))
	if err != nil {
		t.Fatalf("transcribeSpeech: %v", err)
	}
	if text != "Bonjour" || gotKey != "gkey" || gotPath != "/v1beta/models/gemini-2.5-flash:generateContent" {
		t.Fatalf("text=%q key=%q path=%q", text, gotKey, gotPath)
	}
}

func TestLanguageCodeAndCleanTranscript(t *testing.T) {
	cases := map[string]string{"ru-RU": "ru", "en": "en", "zh-CN": "zh", "": "", "xx-YY": "xx", "12": ""}
	for in, want := range cases {
		if got := languageCode(in); got != want {
			t.Errorf("languageCode(%q) = %q, want %q", in, got, want)
		}
	}
	if got := cleanTranscript("  \"Привет\"  "); got != "Привет" {
		t.Errorf("cleanTranscript = %q", got)
	}
	if got := cleanTranscript("```\nHello\n```"); got != "Hello" {
		t.Errorf("cleanTranscript fence = %q", got)
	}
}

func TestSTTProvidersOrderAndAllLocales(t *testing.T) {
	c := config.Defaults()
	c.DefaultProvider = "custom"
	c.Providers["custom"] = config.ProviderConfig{APIKey: "ck", BaseURL: "https://api.tokenrouter.com/v1"}
	c.Providers["groq"] = config.ProviderConfig{APIKey: "gk"}
	c.Providers["openai"] = config.ProviderConfig{APIKey: "ok"}
	c.Providers["anthropic"] = config.ProviderConfig{APIKey: "ak"}
	list := sttProviders(c)
	if len(list) != 3 || list[0].ID != "custom" || list[1].ID != "groq" || list[2].ID != "openai" {
		t.Fatalf("order = %+v", list)
	}
	c.VoiceProvider = "openai"
	c.VoiceModel = "whisper-1"
	list = sttProviders(c)
	if len(list) != 3 || list[0].ID != "openai" || list[1].ID != "custom" || list[2].ID != "groq" {
		t.Fatalf("voice_provider order = %+v", list)
	}
	ov := sttOverrides(c, list)
	if ov[0] != "whisper-1" || ov[1] != "" || ov[2] != "" {
		t.Fatalf("overrides = %+v", ov)
	}
	// voice_model without voice_provider belongs to the preferred provider.
	c.VoiceProvider = ""
	ov = sttOverrides(c, list)
	if ov[0] != "whisper-1" || ov[1] != "" {
		t.Fatalf("auto overrides = %+v", ov)
	}

	// Every interface language has a speech language name and a 2-letter code.
	locales := map[string]string{
		"ru": "ru-RU", "en": "en-US", "es": "es-ES", "zh": "zh-CN", "hi": "hi-IN", "ar": "ar-SA",
		"pt": "pt-BR", "fr": "fr-FR", "de": "de-DE", "ja": "ja-JP", "ko": "ko-KR", "it": "it-IT",
		"tr": "tr-TR", "vi": "vi-VN", "id": "id-ID", "pl": "pl-PL", "uk": "uk-UA", "nl": "nl-NL",
	}
	for ui, culture := range locales {
		code := languageCode(culture)
		if code != ui {
			t.Errorf("languageCode(%q) = %q, want %q", culture, code, ui)
		}
		if voiceLanguageName(code) == "" {
			t.Errorf("voiceLanguageName(%q) is empty", code)
		}
	}
}

func TestTranscribeFallsBackToNextProvider(t *testing.T) {
	var badCalls, goodCalls int
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		badCalls++
		http.Error(w, `{"error":{"message":"invalid api key"}}`, http.StatusUnauthorized)
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		goodCalls++
		if r.URL.Path != "/v1/audio/transcriptions" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"text":"Bonjour le monde"}`))
	}))
	defer good.Close()
	list := []sttProvider{
		{ID: "custom", Name: "Custom API", BaseURL: bad.URL + "/v1", APIKey: "bad"},
		{ID: "openai", Name: "OpenAI", BaseURL: good.URL + "/v1", APIKey: "good"},
	}
	text, err := transcribeSpeechWithProviders(context.Background(), list, []string{"", ""}, "fr", buildWAV(testSpeechChunk(), 16000))
	if err != nil {
		t.Fatalf("transcribeSpeechWithProviders: %v", err)
	}
	if text != "Bonjour le monde" || badCalls == 0 || goodCalls != 1 {
		t.Fatalf("text=%q badCalls=%d goodCalls=%d", text, badCalls, goodCalls)
	}
}

func TestTranscribeFallsBackWhenAllModelsRejected(t *testing.T) {
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"message":"unknown model"}}`, http.StatusBadRequest)
	}))
	defer first.Close()
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"text":"Hallo Welt"}`))
	}))
	defer second.Close()
	list := []sttProvider{
		{ID: "together", Name: "Together", BaseURL: first.URL + "/v1", APIKey: "k"},
		{ID: "openai", Name: "OpenAI", BaseURL: second.URL + "/v1", APIKey: "k"},
	}
	text, err := transcribeSpeechWithProviders(context.Background(), list, []string{"", ""}, "de", buildWAV(testSpeechChunk(), 16000))
	if err != nil || text != "Hallo Welt" {
		t.Fatalf("text=%q err=%v", text, err)
	}
}

func TestTranscribeHedgesSlowProvider(t *testing.T) {
	oldDelay := sttHedgeDelay
	sttHedgeDelay = 40 * time.Millisecond
	defer func() { sttHedgeDelay = oldDelay }()

	slowDone := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Consume the body so the server notices when the client aborts.
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		defer func() { close(slowDone) }()
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
			_, _ = w.Write([]byte(`{"text":"too late"}`))
		}
	}))
	defer slow.Close()
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"text":"quick answer"}`))
	}))
	defer fast.Close()
	list := []sttProvider{
		{ID: "custom", Name: "Custom API", BaseURL: slow.URL + "/v1", APIKey: "k"},
		{ID: "groq", Name: "Groq", BaseURL: fast.URL + "/v1", APIKey: "k"},
	}
	start := time.Now()
	text, err := transcribeSpeechWithProviders(context.Background(), list, []string{"", ""}, "en", buildWAV(testSpeechChunk(), 16000))
	if err != nil || text != "quick answer" {
		t.Fatalf("text=%q err=%v", text, err)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("hedged call took %v", elapsed)
	}
	select {
	case <-slowDone:
	case <-time.After(2 * time.Second):
		t.Fatal("losing request was not canceled")
	}
}

func TestTranscribeRotatesRejectedKey(t *testing.T) {
	var used []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		used = append(used, auth)
		if auth == "Bearer old-inactive-key" {
			http.Error(w, `{"error":{"message":"invalid api key"}}`, http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"text":"Привет, это проверка"}`))
	}))
	defer srv.Close()
	vp := sttProvider{
		ID: "custom", Name: "Custom API", BaseURL: srv.URL + "/v1",
		APIKey: "old-inactive-key", APIKeys: []string{"old-inactive-key", "working-key"},
	}
	text, err := transcribeSpeech(context.Background(), vp, "", "ru", []byte("RIFFxxxx"))
	if err != nil {
		t.Fatalf("transcribeSpeech: %v", err)
	}
	if text != "Привет, это проверка" {
		t.Fatalf("text = %q", text)
	}
	want := []string{"Bearer old-inactive-key", "Bearer working-key"}
	if len(used) != 2 || used[0] != want[0] || used[1] != want[1] {
		t.Fatalf("auth headers = %v, want %v", used, want)
	}
}

func TestTranscribeKeyRotationStopsOnLastKey(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, `{"error":{"message":"rate limited"}}`, http.StatusTooManyRequests)
	}))
	defer srv.Close()
	vp := sttProvider{ID: "custom", Name: "Custom API", BaseURL: srv.URL + "/v1", APIKeys: []string{"k1", "k2", "k3"}}
	_, err := transcribeSpeech(context.Background(), vp, "whisper-1", "en", []byte("RIFFxxxx"))
	if err == nil {
		t.Fatal("expected an error when every key is rate-limited")
	}
	if calls != 3 {
		t.Fatalf("expected one request per key, got %d calls", calls)
	}
	var he *sttHTTPError
	if !errors.As(err, &he) || he.Status != http.StatusTooManyRequests {
		t.Fatalf("error should be the HTTP error of the last key: %v", err)
	}
}

func TestTranscribeDoesNotRotateOnServerError(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, `{"error":{"message":"boom"}}`, http.StatusInternalServerError)
	}))
	defer srv.Close()
	vp := sttProvider{ID: "custom", Name: "Custom API", BaseURL: srv.URL + "/v1", APIKeys: []string{"k1", "k2"}}
	if _, err := transcribeSpeech(context.Background(), vp, "whisper-1", "en", []byte("RIFFxxxx")); err == nil {
		t.Fatal("expected server error")
	}
	if calls != 1 {
		t.Fatalf("server errors must not burn other keys, got %d calls", calls)
	}
}

func TestSTTProvidersCarryAllConfiguredKeys(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	cfg := config.Config{
		DefaultProvider: "custom",
		Providers: map[string]config.ProviderConfig{
			"custom": {
				BaseURL: "https://gateway.example/v1",
				APIKey:  "old-key",
				APIKeys: []string{"new-key", "spare-key"},
			},
		},
	}
	list := sttProviders(cfg)
	if len(list) == 0 {
		t.Fatal("expected the custom provider")
	}
	got := sttProviderKeys(list[0])
	want := []string{"old-key", "new-key", "spare-key"}
	if len(got) != len(want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("keys = %v, want %v", got, want)
		}
	}
	if list[0].APIKey != "old-key" {
		t.Fatalf("primary key = %q", list[0].APIKey)
	}
}

func TestSTTProvidersAnonymousCustomStillWorks(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	cfg := config.Config{
		DefaultProvider: "custom",
		Providers: map[string]config.ProviderConfig{
			"custom": {BaseURL: "http://127.0.0.1:8080/v1"},
		},
	}
	list := sttProviders(cfg)
	if len(list) == 0 {
		t.Fatal("expected an anonymous custom provider")
	}
	keys := sttProviderKeys(list[0])
	if len(keys) != 1 || keys[0] != "" {
		t.Fatalf("keys = %v, want one empty key", keys)
	}
}
