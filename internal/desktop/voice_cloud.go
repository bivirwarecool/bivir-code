package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"

	"bivir.local/code/internal/config"
	"bivir.local/code/internal/llm"
)

// Cloud speech-to-text through the user's configured providers. It handles all
// interface languages (Whisper-class endpoints, router audio-chat models and
// Gemini audio input), unlike the local Windows recognizer which only knows
// the speech language packs installed in Windows.

const (
	voiceChunkMs     = 100
	voiceSpeechRMS   = 0.008
	voiceSilenceMs   = 700
	voiceMaxSpeechMs = 60000
	voiceIdleMs      = 9000
	voiceMinMs       = 250
	voiceSampleRate  = 16000
	voiceBytesPerMs  = voiceSampleRate * 2 / 1000 // 16-bit mono
)

type sttProvider struct {
	ID      string
	Name    string
	BaseURL string
	APIKey  string
	// APIKeys lists every key configured for the provider in priority order
	// (the primary stored key, extra keys and the environment variable). When
	// empty, APIKey is used as the only key.
	APIKeys []string
}

var sttProviderOrder = []string{"groq", "openai", "mistral", "together", "gemini", "openrouter", "custom"}

var sttHTTPClient = &http.Client{}

func speechCapableProvider(id string) bool {
	switch id {
	case "openai", "groq", "mistral", "together", "gemini", "openrouter", "custom":
		return true
	}
	return false
}

// sttProviders returns every configured speech-capable provider in priority
// order: an explicit voice_provider wins, then the default provider if it
// supports speech, then the remaining providers in transcription-latency
// order. Callers try them in order (and hedge slow ones), so a failing or
// misconfigured preferred provider does not break voice input.
func sttProviders(cfg config.Config) []sttProvider {
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	add(cfg.VoiceProvider)
	add(cfg.DefaultProvider)
	for _, id := range sttProviderOrder {
		add(id)
	}
	var out []sttProvider
	for _, id := range ids {
		preset, ok := llm.PresetByID(id)
		if !ok || !speechCapableProvider(id) {
			continue
		}
		pc := cfg.Providers[id]
		base, _, _ := llm.ResolveConfig(preset, pc)
		base = strings.TrimRight(strings.TrimSpace(base), "/")
		if base == "" {
			continue
		}
		var keys []string
		for _, k := range llm.ConfigKeys(preset, pc) {
			if k = strings.TrimSpace(k); k != "" {
				keys = append(keys, k)
			}
		}
		key := ""
		if len(keys) > 0 {
			key = keys[0]
		}
		if key == "" {
			// Custom OpenAI-compatible servers (for example a local Whisper
			// endpoint) may not require a key; everything else does.
			if id != "custom" || strings.TrimSpace(pc.BaseURL) == "" {
				continue
			}
		}
		out = append(out, sttProvider{ID: id, Name: llm.DisplayName(preset, pc), BaseURL: base, APIKey: key, APIKeys: keys})
	}
	return out
}

// sttProviderKeys returns the ordered keys to try for a provider. A provider
// configured without any key gets one empty key so anonymous custom endpoints
// still work.
func sttProviderKeys(vp sttProvider) []string {
	var out []string
	for _, k := range vp.APIKeys {
		if k = strings.TrimSpace(k); k != "" {
			out = append(out, k)
		}
	}
	if len(out) == 0 && strings.TrimSpace(vp.APIKey) != "" {
		out = append(out, strings.TrimSpace(vp.APIKey))
	}
	if len(out) == 0 {
		out = append(out, "")
	}
	return out
}

// sttKeyRotatable reports whether an error means the key itself was rejected
// (invalid, inactive, out of quota or rate-limited) so the next configured key
// is worth trying.
func sttKeyRotatable(err error) bool {
	var he *sttHTTPError
	if errors.As(err, &he) {
		switch he.Status {
		case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusTooManyRequests:
			return true
		}
	}
	return false
}

// pickSTTProvider chooses the preferred provider for cloud voice input.
func pickSTTProvider(cfg config.Config) (sttProvider, bool) {
	list := sttProviders(cfg)
	if len(list) == 0 {
		return sttProvider{}, false
	}
	return list[0], true
}

// sttOverrides maps the configured voice_model override to the provider it
// belongs to: the explicit voice_provider when set, otherwise the preferred
// (first) provider.
func sttOverrides(cfg config.Config, providers []sttProvider) []string {
	overrides := make([]string, len(providers))
	override := strings.TrimSpace(cfg.VoiceModel)
	if override == "" || len(providers) == 0 {
		return overrides
	}
	voiceProv := strings.TrimSpace(cfg.VoiceProvider)
	if voiceProv == "" {
		overrides[0] = override
		return overrides
	}
	for i, vp := range providers {
		if vp.ID == voiceProv {
			overrides[i] = override
			break
		}
	}
	return overrides
}

func isRouterBase(base string) bool {
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return strings.Contains(host, "tokenrouter") || strings.Contains(host, "openrouter")
}

type sttAttempt struct {
	Kind  string // endpoint | audiochat | openrouter | gemini
	Model string
}

func sttAttempts(vp sttProvider, override string) []sttAttempt {
	override = strings.TrimSpace(override)
	one := func(kind, model string) []sttAttempt {
		return []sttAttempt{{Kind: kind, Model: model}}
	}
	list := func(items ...sttAttempt) []sttAttempt { return items }
	switch vp.ID {
	case "openai":
		if override != "" {
			return one("endpoint", override)
		}
		return list(sttAttempt{"endpoint", "gpt-4o-mini-transcribe"}, sttAttempt{"endpoint", "whisper-1"})
	case "groq":
		if override != "" {
			return one("endpoint", override)
		}
		return list(sttAttempt{"endpoint", "whisper-large-v3-turbo"}, sttAttempt{"endpoint", "whisper-large-v3"})
	case "mistral":
		if override != "" {
			return one("endpoint", override)
		}
		return one("endpoint", "voxtral-mini-latest")
	case "together":
		if override != "" {
			return one("endpoint", override)
		}
		return one("endpoint", "openai/whisper-large-v3")
	case "gemini":
		if override != "" {
			return one("gemini", override)
		}
		return list(sttAttempt{"gemini", "gemini-2.5-flash"}, sttAttempt{"gemini", "gemini-2.0-flash"})
	case "openrouter":
		if override != "" {
			return one("openrouter", override)
		}
		return list(sttAttempt{"openrouter", "openai/whisper-large-v3"}, sttAttempt{"audiochat", "openai/gpt-audio-mini"})
	case "custom":
		if override != "" {
			if isRouterBase(vp.BaseURL) {
				return list(sttAttempt{"audiochat", override}, sttAttempt{"endpoint", override})
			}
			return list(sttAttempt{"endpoint", override}, sttAttempt{"audiochat", override})
		}
		if isRouterBase(vp.BaseURL) {
			return list(sttAttempt{"audiochat", "openai/gpt-audio-mini"}, sttAttempt{"endpoint", "whisper-1"})
		}
		return list(sttAttempt{"endpoint", "whisper-1"}, sttAttempt{"audiochat", "openai/gpt-audio-mini"})
	}
	return nil
}

type sttHTTPError struct {
	Status int
	Msg    string
}

func (e *sttHTTPError) Error() string { return e.Msg }

func sttShouldFallback(err error) bool {
	var he *sttHTTPError
	if errors.As(err, &he) {
		switch he.Status {
		case http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed,
			http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
			return true
		}
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{"not found", "unsupported", "not supported", "unknown model", "does not exist", "no such model", "invalid model"} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func clipErr(s string) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if len([]rune(s)) > 240 {
		s = string([]rune(s)[:240]) + "…"
	}
	return s
}

func readSTTError(resp *http.Response, name string) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	msg := strings.TrimSpace(string(raw))
	var wrap struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(raw, &wrap) == nil {
		if len(wrap.Error) > 0 {
			var obj struct {
				Message string `json:"message"`
			}
			var str string
			if json.Unmarshal(wrap.Error, &obj) == nil && obj.Message != "" {
				msg = obj.Message
			} else if json.Unmarshal(wrap.Error, &str) == nil && str != "" {
				msg = str
			}
		} else if wrap.Message != "" {
			msg = wrap.Message
		}
	}
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	return &sttHTTPError{Status: resp.StatusCode, Msg: fmt.Sprintf("%s: HTTP %d: %s", name, resp.StatusCode, clipErr(msg))}
}

func wrapSTTNetErr(name string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("%s: %v", name, err)
}

func cleanTranscript(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "\"“”«»")
	s = strings.TrimSpace(s)
	// Drop a fenced block if a chat model wrapped the transcript in one.
	if strings.HasPrefix(s, "```") && strings.HasSuffix(s, "```") {
		s = strings.TrimPrefix(s, "```")
		s = strings.TrimSuffix(s, "```")
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			first := strings.TrimSpace(s[:i])
			if !strings.ContainsAny(first, " .,!?") {
				s = s[i+1:]
			}
		}
		s = strings.TrimSpace(s)
	}
	s = strings.Trim(s, "\"“”«»")
	return strings.TrimSpace(s)
}

// transcribeSpeech sends WAV audio to the provider and returns the recognized
// text. Attempts whose route or model is unsupported fall through to the next
// attempt. A rejected key (401/402/403/429) rotates to the provider's next
// configured key before the error is returned, so one inactive key in the
// key list does not break voice input; other auth, quota and server errors are
// returned immediately.
func transcribeSpeech(ctx context.Context, vp sttProvider, override, langCode string, wav []byte) (string, error) {
	attempts := sttAttempts(vp, override)
	if len(attempts) == 0 {
		return "", fmt.Errorf("%s: распознавание речи не поддерживается", vp.Name)
	}
	keys := sttProviderKeys(vp)
	var lastErr error
	for ki, key := range keys {
		kp := vp
		kp.APIKey = key
		text, err := transcribeWithKey(ctx, kp, attempts, langCode, wav)
		if err == nil {
			return text, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if ki < len(keys)-1 && sttKeyRotatable(err) {
			continue
		}
		return "", err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("%s: распознавание речи недоступно", vp.Name)
	}
	return "", lastErr
}

// transcribeWithKey runs every attempt for a single provider key. Attempts
// whose route or model is unsupported fall through to the next attempt.
func transcribeWithKey(ctx context.Context, vp sttProvider, attempts []sttAttempt, langCode string, wav []byte) (string, error) {
	var lastErr error
	for _, a := range attempts {
		var text string
		var err error
		switch a.Kind {
		case "endpoint":
			text, err = transcribeEndpoint(ctx, vp, a.Model, langCode, wav)
		case "audiochat":
			text, err = transcribeAudioChat(ctx, vp, a.Model, langCode, wav)
		case "openrouter":
			text, err = transcribeOpenRouter(ctx, vp, a.Model, wav)
		case "gemini":
			text, err = transcribeGemini(ctx, vp, a.Model, wav)
		default:
			continue
		}
		if err == nil {
			text = cleanTranscript(text)
			if text != "" {
				return text, nil
			}
			err = fmt.Errorf("%s: пустой ответ распознавания", vp.Name)
		}
		lastErr = err
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if !sttShouldFallback(err) {
			return "", err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("%s: распознавание речи недоступно", vp.Name)
	}
	return "", lastErr
}

// sttHedgeDelay is how long the preferred provider may take before the next
// configured provider is queried in parallel. The first successful transcript
// wins and the losing request is canceled.
var sttHedgeDelay = 2500 * time.Millisecond

// transcribeSpeechWithProviders tries the ordered provider list. A failure
// falls through to the next provider immediately; a slow provider is hedged by
// starting the next one in parallel. overrides[i] is the model override for
// providers[i] (normally only the explicitly selected voice provider has one).
func transcribeSpeechWithProviders(ctx context.Context, providers []sttProvider, overrides []string, langCode string, wav []byte) (string, error) {
	if len(providers) == 0 {
		return "", errors.New("распознавание речи недоступно")
	}
	if len(providers) == 1 {
		ov := ""
		if len(overrides) > 0 {
			ov = overrides[0]
		}
		return transcribeSpeech(ctx, providers[0], ov, langCode, wav)
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	type sttResult struct {
		text string
		err  error
	}
	results := make(chan sttResult, len(providers))
	launched := 0
	launch := func() {
		i := launched
		launched++
		vp := providers[i]
		ov := ""
		if i < len(overrides) {
			ov = overrides[i]
		}
		go func() {
			text, err := transcribeSpeech(runCtx, vp, ov, langCode, wav)
			results <- sttResult{text: text, err: err}
		}()
	}
	launch()
	pending := 1
	var firstErr error
	timer := time.NewTimer(sttHedgeDelay)
	defer timer.Stop()
	for pending > 0 {
		select {
		case r := <-results:
			pending--
			if r.err == nil && strings.TrimSpace(r.text) != "" {
				return r.text, nil
			}
			if r.err != nil && firstErr == nil {
				firstErr = r.err
			}
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if launched < len(providers) {
				launch()
				pending++
			}
		case <-timer.C:
			if launched < len(providers) {
				launch()
				pending++
				timer.Reset(sttHedgeDelay)
			}
		}
	}
	if firstErr == nil {
		firstErr = errors.New("распознавание речи недоступно")
	}
	return "", firstErr
}

func postSTTJSON(ctx context.Context, vp sttProvider, path string, payload any) (*http.Response, error) {
	buf, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, vp.BaseURL+path, bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if vp.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+vp.APIKey)
	}
	if strings.Contains(vp.BaseURL, "openrouter.ai") {
		req.Header.Set("X-Title", "bivir code")
	}
	resp, err := sttHTTPClient.Do(req)
	if err != nil {
		return nil, wrapSTTNetErr(vp.Name, err)
	}
	return resp, nil
}

func transcribeEndpoint(ctx context.Context, vp sttProvider, model, langCode string, wav []byte) (string, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "speech.wav")
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(wav); err != nil {
		return "", err
	}
	_ = mw.WriteField("model", model)
	if len(langCode) == 2 {
		_ = mw.WriteField("language", langCode)
	}
	_ = mw.WriteField("response_format", "json")
	if err := mw.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, vp.BaseURL+"/audio/transcriptions", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	if vp.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+vp.APIKey)
	}
	if strings.Contains(vp.BaseURL, "openrouter.ai") {
		req.Header.Set("X-Title", "bivir code")
	}
	resp, err := sttHTTPClient.Do(req)
	if err != nil {
		return "", wrapSTTNetErr(vp.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", readSTTError(resp, vp.Name)
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("%s: некорректный ответ распознавания: %v", vp.Name, err)
	}
	return out.Text, nil
}

func voiceLanguageName(code string) string {
	names := map[string]string{
		"ru": "Russian", "en": "English", "es": "Spanish", "zh": "Chinese", "hi": "Hindi",
		"ar": "Arabic", "pt": "Portuguese", "fr": "French", "de": "German", "ja": "Japanese",
		"ko": "Korean", "it": "Italian", "tr": "Turkish", "vi": "Vietnamese", "id": "Indonesian",
		"pl": "Polish", "uk": "Ukrainian", "nl": "Dutch",
	}
	return names[code]
}

func parseChatContent(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var b strings.Builder
		for _, p := range parts {
			if p.Text != "" {
				b.WriteString(p.Text)
			}
		}
		return b.String()
	}
	return ""
}

func transcribeAudioChat(ctx context.Context, vp sttProvider, model, langCode string, wav []byte) (string, error) {
	hint := "Transcribe this audio verbatim in the language spoken. Output only the transcription."
	if name := voiceLanguageName(langCode); name != "" {
		hint = "The speaker is speaking " + name + ". Transcribe this audio verbatim in its original language. Output only the transcription."
	}
	payload := map[string]any{
		"model":  model,
		"stream": false,
		"messages": []any{
			map[string]any{
				"role":    "system",
				"content": "You are a speech-to-text engine. Output only the recognized text with no quotes, labels, commentary or translation.",
			},
			map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "text", "text": hint},
					map[string]any{
						"type":        "input_audio",
						"input_audio": map[string]any{"data": base64.StdEncoding.EncodeToString(wav), "format": "wav"},
					},
				},
			},
		},
	}
	resp, err := postSTTJSON(ctx, vp, "/chat/completions", payload)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", readSTTError(resp, vp.Name)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("%s: некорректный ответ распознавания: %v", vp.Name, err)
	}
	if out.Error != nil && out.Error.Message != "" {
		return "", fmt.Errorf("%s: %s", vp.Name, out.Error.Message)
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("%s: пустой ответ распознавания", vp.Name)
	}
	return parseChatContent(out.Choices[0].Message.Content), nil
}

func transcribeOpenRouter(ctx context.Context, vp sttProvider, model string, wav []byte) (string, error) {
	payload := map[string]any{
		"model": model,
		"input_audio": map[string]any{
			"data":   base64.StdEncoding.EncodeToString(wav),
			"format": "wav",
		},
	}
	resp, err := postSTTJSON(ctx, vp, "/audio/transcriptions", payload)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", readSTTError(resp, vp.Name)
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("%s: некорректный ответ распознавания: %v", vp.Name, err)
	}
	return out.Text, nil
}

func transcribeGemini(ctx context.Context, vp sttProvider, model string, wav []byte) (string, error) {
	endpoint := vp.BaseURL + "/models/" + url.PathEscape(model) + ":generateContent?key=" + url.QueryEscape(vp.APIKey)
	payload := map[string]any{
		"contents": []any{
			map[string]any{
				"parts": []any{
					map[string]any{"inline_data": map[string]any{"mime_type": "audio/wav", "data": base64.StdEncoding.EncodeToString(wav)}},
					map[string]any{"text": "Transcribe the speech in this audio verbatim in its original language. Output only the transcription, without quotes or commentary."},
				},
			},
		},
		"generationConfig": map[string]any{"temperature": 0},
	}
	buf, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(buf))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := sttHTTPClient.Do(req)
	if err != nil {
		return "", wrapSTTNetErr(vp.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", readSTTError(resp, vp.Name)
	}
	var out struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("%s: некорректный ответ распознавания: %v", vp.Name, err)
	}
	var b strings.Builder
	for _, c := range out.Candidates {
		for _, p := range c.Content.Parts {
			b.WriteString(p.Text)
		}
	}
	return b.String(), nil
}

// languageCode turns a UI locale such as "ru-RU" into an ISO-639-1 code.
func languageCode(culture string) string {
	c := strings.ToLower(strings.TrimSpace(culture))
	if i := strings.IndexAny(c, "-_"); i >= 0 {
		c = c[:i]
	}
	if len(c) != 2 {
		return ""
	}
	for _, r := range c {
		if r < 'a' || r > 'z' {
			return ""
		}
	}
	return c
}

// buildWAV wraps 16-bit mono PCM in a RIFF/WAVE container.
func buildWAV(pcm []byte, sampleRate int) []byte {
	if sampleRate <= 0 {
		sampleRate = voiceSampleRate
	}
	const channels = 1
	const bits = 16
	byteRate := sampleRate * channels * bits / 8
	blockAlign := channels * bits / 8
	dataSize := len(pcm)
	out := make([]byte, 44+dataSize)
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(36+dataSize))
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	binary.LittleEndian.PutUint16(out[20:22], 1)
	binary.LittleEndian.PutUint16(out[22:24], channels)
	binary.LittleEndian.PutUint32(out[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(out[28:32], uint32(byteRate))
	binary.LittleEndian.PutUint16(out[32:34], uint16(blockAlign))
	binary.LittleEndian.PutUint16(out[34:36], bits)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], uint32(dataSize))
	copy(out[44:], pcm)
	return out
}

// pcmRMS returns the normalized RMS level (0..1) of 16-bit little-endian mono
// PCM samples.
func pcmRMS(chunk []byte) float64 {
	n := len(chunk) / 2
	if n == 0 {
		return 0
	}
	var sum float64
	for i := 0; i < n; i++ {
		v := int16(binary.LittleEndian.Uint16(chunk[i*2 : i*2+2]))
		f := float64(v) / 32768.0
		sum += f * f
	}
	return math.Sqrt(sum / float64(n))
}

// pcmHasSpeech reports whether 16-bit mono PCM actually contains speech-like
// energy: at least two 100 ms windows above the speech threshold. A single
// blip (a click or pop) is not speech. Speech models (Whisper, audio chat
// LLMs) tend to invent phrases when given silence, so silent recordings are
// dropped before recognition.
func pcmHasSpeech(pcm []byte) bool {
	chunkBytes := voiceChunkMs * voiceBytesPerMs
	loud := 0
	for off := 0; off+chunkBytes <= len(pcm); off += chunkBytes {
		if pcmRMS(pcm[off:off+chunkBytes]) >= voiceSpeechRMS {
			loud++
		}
	}
	return loud >= 2
}

func chunkMs(chunk []byte) int {
	ms := len(chunk) / voiceBytesPerMs
	if ms < 1 {
		return 1
	}
	return ms
}

// collectUtterance records one spoken phrase from a stream of 100 ms PCM
// chunks. It stops after a short silence that follows speech, when finish is
// signalled, when the idle limit is reached without speech, or when the speech
// reaches the maximum length. The boolean reports whether there is enough
// audio to transcribe.
func collectUtterance(ctx context.Context, chunks <-chan []byte, finish <-chan struct{}) ([]byte, bool) {
	var pcm []byte
	speech := false
	silenceMs := 0
	speechMs := 0
	totalMs := 0
	for {
		select {
		case <-ctx.Done():
			return nil, false
		case <-finish:
			// Pick up chunks that were already buffered when the user stopped.
		drain:
			for {
				select {
				case chunk, ok := <-chunks:
					if !ok {
						break drain
					}
					if len(chunk) > 0 {
						pcm = append(pcm, chunk...)
						totalMs += chunkMs(chunk)
					}
				default:
					break drain
				}
			}
			if totalMs >= voiceMinMs {
				return pcm, true
			}
			return nil, false
		case chunk, ok := <-chunks:
			if !ok {
				if speech && totalMs >= voiceMinMs {
					return pcm, true
				}
				return nil, false
			}
			if len(chunk) == 0 {
				continue
			}
			pcm = append(pcm, chunk...)
			ms := chunkMs(chunk)
			totalMs += ms
			if pcmRMS(chunk) >= voiceSpeechRMS {
				speech = true
				speechMs += ms
				silenceMs = 0
			} else if speech {
				silenceMs += ms
			}
			if speech && (silenceMs >= voiceSilenceMs || speechMs >= voiceMaxSpeechMs) {
				return pcm, true
			}
			if !speech && totalMs >= voiceIdleMs {
				return nil, false
			}
		}
	}
}

// transcribeTimeout bounds a single cloud transcription request.
var transcribeTimeout = 45 * time.Second
