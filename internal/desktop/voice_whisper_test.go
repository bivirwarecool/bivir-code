package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWhisperLanguageArg(t *testing.T) {
	cases := map[string]string{
		"ru-RU": "ru", "ru": "ru", "EN-us": "en", "zh-CN": "zh", "": "auto",
		"russian": "auto", "r1": "auto", "de": "de", "uk": "uk", "ja": "ja",
	}
	for in, want := range cases {
		if got := whisperLanguageArg(in); got != want {
			t.Errorf("whisperLanguageArg(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanWhisperText(t *testing.T) {
	raw := "\r\n [BLANK_AUDIO]\r\n Привет, это проверка.\nголосового ввода. [Music] ♪♪\n\n (silence)  \n"
	got := cleanWhisperText(raw)
	want := "Привет, это проверка. голосового ввода."
	if got != want {
		t.Fatalf("cleanWhisperText = %q, want %q", got, want)
	}
	if got := cleanWhisperText("\n [BLANK_AUDIO]\n"); got != "" {
		t.Fatalf("markers must clean to empty, got %q", got)
	}
	if got := cleanWhisperText(" \"Hello world\" "); got != "Hello world" {
		t.Fatalf("quotes should be trimmed, got %q", got)
	}
}

func TestPCMHasSpeech(t *testing.T) {
	if pcmHasSpeech(nil) {
		t.Fatal("empty pcm has no speech")
	}
	if pcmHasSpeech(make([]byte, 3200*10)) {
		t.Fatal("silence must not count as speech")
	}
	// One short blip is not enough.
	one := append(testSpeechChunk(), make([]byte, 3200*5)...)
	if pcmHasSpeech(one) {
		t.Fatal("a single 100 ms blip should not count as speech")
	}
	two := append(testSpeechChunk(), testSpeechChunk()...)
	two = append(two, make([]byte, 3200*5)...)
	if !pcmHasSpeech(two) {
		t.Fatal("two loud windows should count as speech")
	}
}

func TestWhisperRuntimeEmbeddedAndExtracted(t *testing.T) {
	dir := t.TempDir()
	eng := newWhisperEngine(dir)
	if whisperRuntimeReady(eng.binDir) {
		t.Fatal("runtime must not be ready before extraction")
	}
	bin, err := eng.ensureRuntime()
	if err != nil {
		t.Fatalf("ensureRuntime: %v", err)
	}
	if bin != eng.binDir {
		t.Fatalf("bin dir = %q, want %q", bin, eng.binDir)
	}
	if !whisperRuntimeReady(bin) {
		t.Fatal("runtime should be ready after extraction")
	}
	for _, name := range []string{"whisper-cli.exe", "whisper.dll", "ggml.dll", "ggml-base.dll", "ggml-cpu-x64.dll"} {
		st, err := os.Stat(filepath.Join(bin, name))
		if err != nil || st.Size() == 0 {
			t.Fatalf("extracted runtime missing %s: %v", name, err)
		}
	}
	// A truncated file triggers re-extraction.
	if err := os.WriteFile(filepath.Join(bin, "ggml.dll"), []byte("broken"), 0o755); err != nil {
		t.Fatal(err)
	}
	if whisperRuntimeReady(bin) {
		t.Fatal("truncated runtime must not be reported as ready")
	}
	if _, err := eng.ensureRuntime(); err != nil {
		t.Fatalf("re-extract: %v", err)
	}
	if !whisperRuntimeReady(bin) {
		t.Fatal("runtime should be repaired")
	}
}

func TestWhisperModelDownloadFallbackAndProgress(t *testing.T) {
	body := append([]byte("MODELDATA"), make([]byte, 91)...)
	sum := sha256.Sum256(body)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		// Stream in small pieces so the progress callback observes growth.
		for i := 0; i < len(body); i += 10 {
			_, _ = w.Write(body[i:min(i+10, len(body))])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(2 * time.Millisecond)
		}
	}))
	defer srv.Close()

	spec := whisperModelSpec{
		Key: "test", File: "ggml-test.bin", Size: int64(len(body)),
		SHA256: hex.EncodeToString(sum[:]),
		URLs:   []string{srv.URL + "/bad", srv.URL + "/ok"},
	}

	eng := newWhisperEngine(t.TempDir())
	eng.specs = []whisperModelSpec{spec}
	var progressCalls int
	var lastDone, lastTotal int64
	path, err := eng.ensureModel(context.Background(), func(done, total int64) {
		progressCalls++
		lastDone, lastTotal = done, total
	})
	if err != nil {
		t.Fatalf("ensureModel: %v", err)
	}
	if path != filepath.Join(eng.modelDir, "ggml-test.bin") {
		t.Fatalf("model path = %q", path)
	}
	if !eng.hasModel() {
		t.Fatal("downloaded model should be valid")
	}
	if progressCalls == 0 || lastDone != 100 || lastTotal != 100 {
		t.Fatalf("progress: calls=%d done=%d total=%d", progressCalls, lastDone, lastTotal)
	}
	// The temporary .part file must be gone after a successful download.
	if _, err := os.Stat(path + ".part"); !os.IsNotExist(err) {
		t.Fatalf(".part file left behind: %v", err)
	}
}

func TestWhisperModelDownloadRejectsCorruptAndFallsBackToTiny(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/base":
			_, _ = w.Write([]byte("not-the-model"))
		case "/tiny":
			_, _ = w.Write([]byte("tiny-model-bytes"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	eng := newWhisperEngine(t.TempDir())
	baseSum := sha256.Sum256([]byte("expected-base"))
	tinySum := sha256.Sum256([]byte("tiny-model-bytes"))
	eng.specs = []whisperModelSpec{
		{Key: "base", File: "ggml-base.bin", Size: int64(len("expected-base")), SHA256: hex.EncodeToString(baseSum[:]), URLs: []string{srv.URL + "/base"}},
		{Key: "tiny", File: "ggml-tiny.bin", Size: int64(len("tiny-model-bytes")), SHA256: hex.EncodeToString(tinySum[:]), URLs: []string{srv.URL + "/tiny"}},
	}
	path, err := eng.ensureModel(context.Background(), nil)
	if err != nil {
		t.Fatalf("ensureModel: %v", err)
	}
	_, key, ok := eng.readyModel()
	if !ok || key != "tiny" || !strings.HasSuffix(path, "ggml-tiny.bin") {
		t.Fatalf("expected tiny fallback, got path=%q key=%q ok=%v", path, key, ok)
	}
	if _, err := os.Stat(filepath.Join(eng.modelDir, "ggml-base.bin")); !os.IsNotExist(err) {
		t.Fatal("corrupt base model must not be kept")
	}
}

func TestWhisperModelAllSourcesFail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	eng := newWhisperEngine(t.TempDir())
	eng.specs = []whisperModelSpec{
		{Key: "base", File: "ggml-base.bin", Size: 10, URLs: []string{srv.URL + "/a"}},
	}
	_, err := eng.ensureModel(context.Background(), nil)
	if err == nil {
		t.Fatal("expected an error when every mirror fails")
	}
	if !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("error should mention the HTTP status: %v", err)
	}
}

func TestWhisperEnsureModelWaitCancelKeepsDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer srv.Close()
	eng := newWhisperEngine(t.TempDir())
	sum := sha256.Sum256([]byte("0123456789"))
	eng.specs = []whisperModelSpec{
		{Key: "base", File: "ggml-cancel.bin", Size: 10, SHA256: hex.EncodeToString(sum[:]), URLs: []string{srv.URL + "/m"}},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := eng.ensureModel(ctx, nil); err == nil {
		t.Fatal("expected context error")
	}
	// The background job keeps running and completes; a later call picks the
	// finished model up.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if eng.hasModel() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background download did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestWhisperTranscribeRealModel(t *testing.T) {
	model := strings.TrimSpace(os.Getenv("BIVIR_WHISPER_TEST_MODEL"))
	if model == "" {
		t.Skip("set BIVIR_WHISPER_TEST_MODEL to a ggml model to run the local Whisper integration test")
	}
	if _, err := os.Stat(model); err != nil {
		t.Skipf("model not found: %v", err)
	}
	wavPath := strings.TrimSpace(os.Getenv("BIVIR_WHISPER_TEST_WAV"))
	if wavPath == "" {
		t.Skip("set BIVIR_WHISPER_TEST_WAV to a 16 kHz mono WAV to run the local Whisper integration test")
	}
	wav, err := os.ReadFile(wavPath)
	if err != nil {
		t.Skipf("wav not readable: %v", err)
	}
	eng := newWhisperEngine(t.TempDir())
	bin, err := eng.ensureRuntime()
	if err != nil {
		t.Fatalf("ensureRuntime: %v", err)
	}
	lang := strings.TrimSpace(os.Getenv("BIVIR_WHISPER_TEST_LANG"))
	text, err := transcribeWhisper(context.Background(), bin, model, wav, lang, eng.tmpDir)
	if err != nil {
		t.Fatalf("transcribeWhisper: %v", err)
	}
	t.Logf("whisper (%s): %q", lang, text)
	want := strings.TrimSpace(os.Getenv("BIVIR_WHISPER_TEST_WANT"))
	if want != "" && !strings.Contains(strings.ToLower(text), strings.ToLower(want)) {
		t.Fatalf("transcript %q does not contain %q", text, want)
	}
	if text != "" && strings.ContainsAny(text, "\r\n") {
		t.Fatalf("transcript must be a single line: %q", text)
	}
}

func TestWhisperEmbeddedDirHasNoStrayFiles(t *testing.T) {
	// The runtime folder must only contain the CLI and its DLLs; build helper
	// leftovers like err.txt/out.txt must never be embedded.
	entries, err := whisperRuntimeFS.ReadDir(whisperRuntimeDir)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, e := range entries {
		names[e.Name()] = true
		if strings.HasSuffix(strings.ToLower(e.Name()), ".txt") {
			t.Fatalf("stray text file embedded: %s", e.Name())
		}
	}
	for _, want := range []string{"whisper-cli.exe", "whisper.dll", "ggml.dll", "ggml-base.dll"} {
		if !names[want] {
			t.Fatalf("runtime is missing %s", want)
		}
	}
	if len(entries) != 13 {
		t.Fatalf("expected 13 runtime files, got %d: %v", len(entries), names)
	}
}

func TestVoiceEventProgressJSON(t *testing.T) {
	// The downloading progress rides on the regular voice event payload.
	b, _ := json.Marshal(map[string]any{"type": "voice", "event": voiceEvent{State: "downloading", Engine: "whisper", Progress: 42}})
	if !bytes.Contains(b, []byte(`"progress":42`)) || !bytes.Contains(b, []byte(`"engine":"whisper"`)) {
		t.Fatalf("unexpected voice event JSON: %s", b)
	}
	// omitempty keeps other events clean.
	b, _ = json.Marshal(voiceEvent{State: "stopped"})
	if bytes.Contains(b, []byte("progress")) {
		t.Fatalf("progress should be omitted when zero: %s", b)
	}
}
