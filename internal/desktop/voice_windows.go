//go:build windows

package desktop

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"

	"bivir.local/code/internal/config"
)

// voiceManager handles voice input on top of native WinMM microphone capture:
//
//   - local: a persistent, pre-warmed Windows speech helper (System.Speech)
//     for languages whose recognizer is installed in Windows. It starts
//     instantly, streams interim hypotheses and works offline.
//   - whisper: local Whisper speech recognition (whisper.cpp embedded in the
//     app, model downloaded once). It understands every interface language
//     and runs offline, so voice input works in all languages even without a
//     Windows language pack and without a cloud provider.
//   - cloud: transcription through the configured AI provider. Used as a
//     fallback when the local model fails or is not downloaded yet.
type voiceManager struct {
	mu      sync.Mutex
	push    func(v any)
	cfg     *config.Store
	whisper *whisperEngine

	gen    int
	mode   string // "" | "local" | "cloud"
	closed bool

	// Persistent local helper (PowerShell + compiled C# helper).
	helperCmd       *exec.Cmd
	helperIn        io.WriteCloser
	helperReady     chan struct{}
	helperDone      chan struct{}
	helperInstalled []voiceRecognizer
	helperStarting  bool
	localRequested  string

	// Active cloud run.
	cloudCancel context.CancelFunc
	cloudFinish chan struct{}
	cloudPhase  string // "recording" | "transcribing"
}

type voiceRecognizer struct {
	Culture string `json:"culture"`
	ID      string `json:"id"`
}

type voiceEvent struct {
	State      string            `json:"state"`
	Gen        int               `json:"gen,omitempty"`
	Engine     string            `json:"engine,omitempty"`
	Text       string            `json:"text,omitempty"`
	Culture    string            `json:"culture,omitempty"`
	Requested  string            `json:"requested,omitempty"`
	Recognizer string            `json:"recognizer,omitempty"`
	Fallback   bool              `json:"fallback,omitempty"`
	Code       string            `json:"code,omitempty"`
	Message    string            `json:"message,omitempty"`
	Confidence float64           `json:"confidence,omitempty"`
	Installed  []voiceRecognizer `json:"installed,omitempty"`
	Progress   int               `json:"progress,omitempty"`
}

func newVoiceManager(push func(v any), cfg *config.Store, dataDir string) *voiceManager {
	m := &voiceManager{push: push, cfg: cfg}
	if strings.TrimSpace(dataDir) != "" {
		m.whisper = newWhisperEngine(dataDir)
		if !warmUpDisabled() {
			// Extract the embedded runtime and fetch the speech model in the
			// background so the first mic click transcribes immediately.
			go m.whisper.warmUp()
		}
	}
	m.ensureHelper()
	return m
}

func (m *voiceManager) send(ev voiceEvent) {
	if m.push == nil {
		return
	}
	m.push(map[string]any{"type": "voice", "event": ev})
}

// emitFor delivers a cloud event only if it belongs to the current run.
func (m *voiceManager) emitFor(gen int, ev voiceEvent) bool {
	m.mu.Lock()
	ok := !m.closed && gen == m.gen
	if ok && ev.State == "stopped" && m.mode == "cloud" {
		m.mode = ""
	}
	m.mu.Unlock()
	if !ok {
		return false
	}
	m.send(ev)
	return true
}

func (m *voiceManager) handleLocalEvent(ev voiceEvent) {
	m.mu.Lock()
	if m.closed || ev.Gen != m.gen {
		m.mu.Unlock()
		return
	}
	if ev.State == "listening" {
		ev.Requested = m.localRequested
		if m.localRequested != "" && !strings.EqualFold(ev.Culture, m.localRequested) {
			ev.Fallback = true
		}
	}
	if ev.State == "stopped" || ev.State == "error" {
		if m.mode == "local" {
			m.mode = ""
		}
	}
	m.mu.Unlock()
	m.send(ev)
}

func (m *voiceManager) ensureHelper() {
	m.mu.Lock()
	if m.closed || m.helperStarting || m.helperCmd != nil {
		m.mu.Unlock()
		return
	}
	m.helperStarting = true
	ready := make(chan struct{})
	done := make(chan struct{})
	m.helperReady = ready
	m.helperInstalled = nil
	var readyOnce sync.Once
	closeReady := func() { readyOnce.Do(func() { close(ready) }) }
	m.mu.Unlock()

	fail := func() {
		m.mu.Lock()
		m.helperStarting = false
		if m.helperReady == ready {
			m.helperReady = nil
		}
		m.mu.Unlock()
		closeReady()
	}

	script := strings.ReplaceAll(voiceHelperPS, "__CSHARP__", voiceHelperCS)
	script = strings.ReplaceAll(script, "__PARENT__", fmt.Sprintf("%d", os.Getpid()))
	encoded := encodePowerShell(script)
	cmd := exec.Command(
		"powershell.exe",
		"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", encoded,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		fail()
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		fail()
		return
	}
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		fail()
		return
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		fail()
		return
	}
	m.helperCmd = cmd
	m.helperIn = stdin
	m.helperDone = done
	m.helperStarting = false
	m.mu.Unlock()

	go func() {
		defer func() {
			closeReady()
			_ = cmd.Wait()
			m.mu.Lock()
			if m.helperCmd == cmd {
				m.helperCmd = nil
				m.helperIn = nil
				m.helperReady = nil
				m.helperInstalled = nil
				if m.mode == "local" {
					m.mode = ""
				}
			}
			m.mu.Unlock()
			_ = stdin.Close()
			close(done)
		}()
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if len(line) == 0 || line[0] != '{' {
				continue
			}
			var ev voiceEvent
			if json.Unmarshal([]byte(line), &ev) != nil || ev.State == "" {
				continue
			}
			if ev.State == "ready" {
				m.mu.Lock()
				if m.helperReady == ready {
					m.helperInstalled = append([]voiceRecognizer(nil), ev.Installed...)
				}
				m.mu.Unlock()
				closeReady()
				continue
			}
			m.handleLocalEvent(ev)
		}
	}()
}

// waitInstalled blocks until the helper reports its installed recognizers (or
// the timeout expires) and returns them.
func (m *voiceManager) waitInstalled(timeout time.Duration) []voiceRecognizer {
	m.mu.Lock()
	ready := m.helperReady
	m.mu.Unlock()
	if ready == nil {
		return nil
	}
	select {
	case <-ready:
	case <-time.After(timeout):
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]voiceRecognizer(nil), m.helperInstalled...)
}

// matchRecognizer picks an installed recognizer for the requested locale:
// an exact match first, otherwise a recognizer with the same language.
func matchRecognizer(installed []voiceRecognizer, want string) (culture, id string, fallback, ok bool) {
	if want == "" {
		if len(installed) > 0 {
			return installed[0].Culture, installed[0].ID, true, true
		}
		return "", "", false, false
	}
	for _, r := range installed {
		if strings.EqualFold(r.Culture, want) {
			return r.Culture, r.ID, false, true
		}
	}
	lang := languageCode(want)
	if lang == "" {
		return "", "", false, false
	}
	for _, r := range installed {
		rc := strings.ToLower(r.Culture)
		if rc == lang || strings.HasPrefix(rc, lang+"-") {
			return r.Culture, r.ID, true, true
		}
	}
	return "", "", false, false
}

// hardStopLocked cancels every active engine. The caller must hold m.mu.
func (m *voiceManager) hardStopLocked() {
	if m.mode == "local" && m.helperIn != nil {
		_, _ = io.WriteString(m.helperIn, fmt.Sprintf("stop %d\n", m.gen))
	}
	if m.cloudCancel != nil {
		m.cloudCancel()
		m.cloudCancel = nil
	}
	m.cloudFinish = nil
	m.cloudPhase = ""
	m.mode = ""
}

// Start begins voice input for the requested locale (for example "ru-RU"). It
// uses the local Windows recognizer when the language is installed there and
// otherwise records audio natively and transcribes it through the configured
// provider.
func (m *voiceManager) Start(culture string) error {
	culture = sanitizeCulture(culture)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("голосовой ввод недоступен")
	}
	m.hardStopLocked()
	m.gen++
	gen := m.gen
	m.mu.Unlock()

	m.ensureHelper()
	if culture != "" {
		// The helper is pre-warmed at startup, so this normally returns at
		// once. If it is still compiling, don't make the click wait: fall back
		// to cloud recording quickly instead of blocking for seconds.
		if installed := m.waitInstalled(300 * time.Millisecond); len(installed) > 0 {
			if matched, _, _, ok := matchRecognizer(installed, culture); ok {
				m.mu.Lock()
				canStart := m.gen == gen && !m.closed && m.helperIn != nil
				var stdin io.WriteCloser
				if canStart {
					m.mode = "local"
					m.localRequested = culture
					stdin = m.helperIn
				}
				m.mu.Unlock()
				if canStart {
					if _, err := io.WriteString(stdin, fmt.Sprintf("start %d %s\n", gen, matched)); err == nil {
						return nil
					}
					m.mu.Lock()
					if m.gen == gen && m.mode == "local" {
						m.mode = ""
					}
					m.mu.Unlock()
				}
			}
		}
	}
	m.startCloud(gen, culture)
	return nil
}

func (m *voiceManager) startCloud(gen int, culture string) {
	ctx, cancel := context.WithCancel(context.Background())
	finish := make(chan struct{}, 1)
	m.mu.Lock()
	if m.gen != gen || m.closed {
		m.mu.Unlock()
		cancel()
		return
	}
	m.mode = "cloud"
	m.cloudCancel = cancel
	m.cloudFinish = finish
	m.cloudPhase = "recording"
	m.mu.Unlock()
	go m.runCloud(ctx, cancel, gen, culture, finish)
}

// providerConfigs returns every configured speech-capable provider in priority
// order plus the per-provider voice_model overrides.
func (m *voiceManager) providerConfigs() ([]sttProvider, []string) {
	if m.cfg == nil {
		return nil, nil
	}
	cfg := m.cfg.Get()
	list := sttProviders(cfg)
	if len(list) == 0 {
		return nil, nil
	}
	return list, sttOverrides(cfg, list)
}

func voicePercent(done, total int64) int {
	if total <= 0 {
		return 0
	}
	p := int(done * 100 / total)
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

// runCloud records one phrase with native microphone capture and then
// recognizes it. The local Whisper model is preferred when it is on disk,
// cloud providers (configured keys) serve as fallback and as a parallel race
// while the model is still downloading. Without any cloud provider the phrase
// waits for the model download and is recognized locally.
func (m *voiceManager) runCloud(ctx context.Context, cancel context.CancelFunc, gen int, culture string, finish <-chan struct{}) {
	defer cancel()
	lang := languageCode(culture)
	providers, overrides := m.providerConfigs()
	engine := m.whisper
	if engine == nil && len(providers) == 0 {
		m.emitFor(gen, voiceEvent{State: "error", Code: "no_recognizer", Culture: culture})
		return
	}
	rec, err := startPCMRecorder()
	if err != nil {
		m.emitFor(gen, voiceEvent{State: "error", Code: "no_microphone", Message: err.Error()})
		return
	}
	defer rec.Close()
	chunks := rec.Stream()
	if !m.emitFor(gen, voiceEvent{State: "listening", Engine: "cloud", Culture: culture}) {
		return
	}
	pcm, hasAudio := collectUtterance(ctx, chunks, finish)
	if !hasAudio {
		m.emitFor(gen, voiceEvent{State: "stopped"})
		return
	}
	m.mu.Lock()
	if m.gen != gen || m.closed {
		m.mu.Unlock()
		return
	}
	m.cloudPhase = "transcribing"
	m.mu.Unlock()
	if !pcmHasSpeech(pcm) {
		// Only silence was captured (the button was pressed and stopped
		// without speech): skip recognition, speech models invent text on
		// empty audio.
		m.emitFor(gen, voiceEvent{State: "stopped"})
		return
	}
	wav := buildWAV(pcm, voiceSampleRate)
	modelReady := engine != nil && engine.hasModel()
	startEngine := "cloud"
	if modelReady {
		startEngine = "whisper"
	}
	if !m.emitFor(gen, voiceEvent{State: "transcribing", Engine: startEngine, Culture: culture}) {
		return
	}
	text, used, err := m.recognize(ctx, gen, engine, modelReady, providers, overrides, culture, lang, wav)
	if err != nil {
		if ctx.Err() != nil || m.gen != gen {
			m.emitFor(gen, voiceEvent{State: "stopped"})
		} else {
			code := "failed"
			var me *voiceModelError
			if errors.As(err, &me) {
				code = "model_download_failed"
			}
			m.emitFor(gen, voiceEvent{State: "error", Code: code, Message: clipErr(err.Error())})
		}
		return
	}
	if text != "" {
		if !m.emitFor(gen, voiceEvent{State: "result", Engine: used, Culture: culture, Text: text}) {
			return
		}
	}
	m.emitFor(gen, voiceEvent{State: "stopped"})
}

// recognize picks the engine for a recorded phrase and returns the recognized
// text plus the engine that produced it.
func (m *voiceManager) recognize(ctx context.Context, gen int, engine *whisperEngine, modelReady bool, providers []sttProvider, overrides []string, culture, lang string, wav []byte) (string, string, error) {
	hasCloud := len(providers) > 0

	// Preferred case: the local Whisper model is already on disk.
	if engine != nil && modelReady {
		text, err := m.runWhisper(ctx, engine, nil, nil, lang, wav)
		if err == nil {
			return text, "whisper", nil
		}
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		if !hasCloud {
			return "", "", err
		}
		ctext, cerr := m.runCloudText(ctx, providers, overrides, lang, wav)
		if cerr == nil {
			return ctext, "cloud", nil
		}
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		return "", "", cerr
	}

	// No local engine (unit tests or unsupported platform): cloud only.
	if engine == nil {
		ctext, cerr := m.runCloudText(ctx, providers, overrides, lang, wav)
		if cerr != nil {
			return "", "", cerr
		}
		return ctext, "cloud", nil
	}

	// The model is missing but a cloud provider is configured: transcribe via
	// the cloud while the model downloads in the background and use the local
	// model if the cloud fails (or never finishes) and the download succeeds.
	if hasCloud {
		return m.raceWhisperAndCloud(ctx, gen, engine, providers, overrides, culture, lang, wav)
	}

	// Offline, model not downloaded yet: wait for the download while showing
	// its progress, then recognize locally.
	ready := func() {
		m.emitFor(gen, voiceEvent{State: "transcribing", Engine: "whisper", Culture: culture})
	}
	text, err := m.runWhisper(ctx, engine, func(done, total int64) {
		m.emitFor(gen, voiceEvent{State: "downloading", Engine: "whisper", Culture: culture, Progress: voicePercent(done, total)})
	}, ready, lang, wav)
	if err != nil {
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		return "", "", err
	}
	return text, "whisper", nil
}

// runWhisper extracts the embedded runtime, makes sure a model is present and
// transcribes the WAV locally. progress (optional) receives download progress;
// ready (optional) is called once the model is ready and recognition starts.
func (m *voiceManager) runWhisper(ctx context.Context, engine *whisperEngine, progress func(done, total int64), ready func(), lang string, wav []byte) (string, error) {
	binDir, err := engine.ensureRuntime()
	if err != nil {
		return "", &voiceModelError{err}
	}
	modelPath, err := engine.ensureModel(ctx, progress)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", &voiceModelError{err}
	}
	if ready != nil {
		ready()
	}
	return transcribeWhisper(ctx, binDir, modelPath, wav, lang, engine.tmpDir)
}

func (m *voiceManager) runCloudText(ctx context.Context, providers []sttProvider, overrides []string, lang string, wav []byte) (string, error) {
	tctx, cancel := context.WithTimeout(ctx, transcribeTimeout)
	defer cancel()
	return transcribeSpeechWithProviders(tctx, providers, overrides, lang, wav)
}

// raceWhisperAndCloud runs cloud transcription and local model preparation at
// the same time. The first successful transcript wins. If the cloud fails
// first, download progress is streamed to the UI while waiting for Whisper.
func (m *voiceManager) raceWhisperAndCloud(ctx context.Context, gen int, engine *whisperEngine, providers []sttProvider, overrides []string, culture, lang string, wav []byte) (string, string, error) {
	type outcome struct {
		text   string
		engine string
		err    error
	}
	type progress struct{ done, total int64 }

	wctx, wcancel := context.WithCancel(ctx)
	defer wcancel()

	var cloudFailed atomic.Bool
	wch := make(chan outcome, 1)
	pch := make(chan progress, 1)
	go func() {
		ready := func() {
			// Only signalled when the cloud already failed and the local model
			// is taking over; while the cloud request is running the UI shows
			// the cloud spinner.
			if cloudFailed.Load() {
				m.emitFor(gen, voiceEvent{State: "transcribing", Engine: "whisper", Culture: culture})
			}
		}
		text, err := m.runWhisper(wctx, engine, func(done, total int64) {
			select {
			case pch <- progress{done, total}:
			default:
			}
		}, ready, lang, wav)
		wch <- outcome{text: text, engine: "whisper", err: err}
	}()

	cch := make(chan outcome, 1)
	go func() {
		text, err := m.runCloudText(ctx, providers, overrides, lang, wav)
		cch <- outcome{text: text, engine: "cloud", err: err}
	}()

	var cloudErr, whisperErr error
	cloudDone, whisperDone := false, false
	lastProgress := -1
	showProgress := func(p progress) {
		if pct := voicePercent(p.done, p.total); pct != lastProgress {
			lastProgress = pct
			m.emitFor(gen, voiceEvent{State: "downloading", Engine: "whisper", Culture: culture, Progress: pct})
		}
	}
	var latest progress
	for {
		select {
		case r := <-cch:
			cloudDone = true
			if r.err == nil {
				wcancel()
				return r.text, "cloud", nil
			}
			cloudErr = r.err
			cloudFailed.Store(true)
			// The cloud was the fast path and failed: keep the user informed
			// that the local model is still being prepared.
			showProgress(latest)
		case r := <-wch:
			whisperDone = true
			if r.err == nil {
				return r.text, "whisper", nil
			}
			whisperErr = r.err
		case p := <-pch:
			latest = p
			if cloudDone {
				showProgress(p)
			}
			continue
		case <-ctx.Done():
			return "", "", ctx.Err()
		}
		if cloudDone && whisperDone {
			break
		}
	}
	// Both engines failed. Prefer the cloud error unless the local model could
	// not be prepared at all, which is the more actionable problem.
	var me *voiceModelError
	if errors.As(whisperErr, &me) {
		return "", "", whisperErr
	}
	if cloudErr != nil {
		return "", "", cloudErr
	}
	if whisperErr != nil {
		return "", "", whisperErr
	}
	return "", "", errors.New("распознавание речи недоступно")
}

// Stop finishes the active voice session. For the local engine it stops
// listening; for cloud recording it finalizes the phrase and starts
// transcription; during transcription it cancels the request.
func (m *voiceManager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch m.mode {
	case "local":
		if m.helperIn != nil {
			_, _ = io.WriteString(m.helperIn, fmt.Sprintf("stop %d\n", m.gen))
		}
		m.mode = ""
	case "cloud":
		if m.cloudPhase == "recording" && m.cloudFinish != nil {
			select {
			case m.cloudFinish <- struct{}{}:
			default:
			}
		} else if m.cloudCancel != nil {
			m.cloudCancel()
		}
		m.mode = ""
	}
}

// Active reports whether a voice session is running.
func (m *voiceManager) Active() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mode != ""
}

// Close releases the helper process and any cloud request when the app shuts down.
func (m *voiceManager) Close() {
	m.mu.Lock()
	m.hardStopLocked()
	m.closed = true
	m.gen++
	cmd := m.helperCmd
	in := m.helperIn
	done := m.helperDone
	m.mu.Unlock()
	if in != nil {
		_, _ = io.WriteString(in, "quit\n")
		_ = in.Close()
	}
	if cmd != nil && cmd.Process != nil {
		if done != nil {
			select {
			case <-done:
			case <-time.After(900 * time.Millisecond):
				_ = cmd.Process.Kill()
			}
		} else {
			_ = cmd.Process.Kill()
		}
	}
}

func encodePowerShell(script string) string {
	u16 := utf16.Encode([]rune(script))
	buf := make([]byte, len(u16)*2)
	for i, v := range u16 {
		buf[i*2] = byte(v)
		buf[i*2+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

func sanitizeCulture(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 16 {
		s = s[:16]
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// voiceHelperPS compiles the C# helper once and runs its command loop. The
// helper reports installed recognizers, then handles "start <gen> <culture>",
// "stop <gen>" and "quit" commands on stdin while streaming JSON events.
const voiceHelperPS = `$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$src = @'
__CSHARP__
'@
Add-Type -AssemblyName System.Speech
Add-Type -TypeDefinition $src -ReferencedAssemblies System.Speech
[BivirVoiceHelper]::Run(__PARENT__)
`

const voiceHelperCS = `using System;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using System.Speech.Recognition;
using System.Text;

public static class BivirVoiceHelper
{
    static readonly object OutLock = new object();
    static SpeechRecognitionEngine Engine;
    static string CurrentCulture = "";
    static volatile bool Listening = false;
    static int CurrentGen = 0;

    static void Emit(string json)
    {
        lock (OutLock)
        {
            try { Console.Out.WriteLine(json); Console.Out.Flush(); } catch { }
        }
    }

    static string Json(string s)
    {
        if (s == null) s = "";
        var b = new StringBuilder();
        foreach (char c in s)
        {
            switch (c)
            {
                case '\\': b.Append("\\\\"); break;
                case '"': b.Append("\\\""); break;
                case '\n': b.Append("\\n"); break;
                case '\r': b.Append("\\r"); break;
                case '\t': b.Append("\\t"); break;
                default:
                    if (c < 32) b.Append("\\u").Append(((int)c).ToString("x4"));
                    else b.Append(c);
                    break;
            }
        }
        return b.ToString();
    }

    static string InstalledJson()
    {
        var parts = new List<string>();
        try
        {
            foreach (var r in SpeechRecognitionEngine.InstalledRecognizers())
            {
                parts.Add("{\"culture\":\"" + Json(r.Culture.Name) + "\",\"id\":\"" + Json(r.Id) + "\"}");
            }
        }
        catch { }
        return "[" + string.Join(",", parts.ToArray()) + "]";
    }

    static void OnHyp(object sender, SpeechHypothesizedEventArgs e)
    {
        if (!Listening || e.Result == null) return;
        string t = (e.Result.Text ?? "").Trim();
        if (t.Length == 0) return;
        int gen = CurrentGen;
        Emit("{\"state\":\"interim\",\"gen\":" + gen + ",\"text\":\"" + Json(t) + "\"}");
    }

    static void OnRecognized(object sender, SpeechRecognizedEventArgs e)
    {
        if (!Listening || e.Result == null) return;
        string t = (e.Result.Text ?? "").Trim();
        if (t.Length == 0) return;
        double conf = 0;
        try { conf = e.Result.Confidence; } catch { }
        int gen = CurrentGen;
        Emit("{\"state\":\"result\",\"gen\":" + gen + ",\"text\":\"" + Json(t) + "\",\"confidence\":" + conf.ToString("0.###", CultureInfo.InvariantCulture) + "}");
    }

    static void DisposeEngine()
    {
        if (Engine == null) return;
        try { Engine.RecognizeAsyncCancel(); } catch { }
        try { Engine.SetInputToNull(); } catch { }
        try { Engine.Dispose(); } catch { }
        Engine = null;
        CurrentCulture = "";
    }

    static bool EnsureEngine(string want)
    {
        if (Engine != null && string.Equals(CurrentCulture, want, StringComparison.OrdinalIgnoreCase)) return true;
        Listening = false;
        DisposeEngine();
        RecognizerInfo rec = null;
        foreach (var r in SpeechRecognitionEngine.InstalledRecognizers())
        {
            if (string.Equals(r.Culture.Name, want, StringComparison.OrdinalIgnoreCase)) { rec = r; break; }
        }
        if (rec == null) return false;
        var e = new SpeechRecognitionEngine(rec);
        e.LoadGrammar(new DictationGrammar());
        e.SpeechHypothesized += OnHyp;
        e.SpeechRecognized += OnRecognized;
        try { e.SetInputToDefaultAudioDevice(); }
        catch { try { e.Dispose(); } catch { } throw; }
        Engine = e;
        CurrentCulture = rec.Culture.Name;
        return true;
    }

    public static void Run(int parentPid)
    {
        try { Console.OutputEncoding = new UTF8Encoding(false); } catch { }
        Emit("{\"state\":\"ready\",\"installed\":" + InstalledJson() + "}");
        string line;
        while ((line = Console.In.ReadLine()) != null)
        {
            line = line.Trim();
            if (line.Length == 0) continue;
            if (line == "quit") break;
            if (line.StartsWith("start "))
            {
                int gen = 0;
                string rest = line.Substring(6).Trim();
                int sp = rest.IndexOf(' ');
                string want = rest;
                if (sp > 0)
                {
                    int.TryParse(rest.Substring(0, sp), out gen);
                    want = rest.Substring(sp + 1).Trim();
                }
                CurrentGen = gen;
                try
                {
                    if (!EnsureEngine(want))
                    {
                        Emit("{\"state\":\"error\",\"gen\":" + gen + ",\"code\":\"no_local\",\"culture\":\"" + Json(want) + "\"}");
                        continue;
                    }
                    Listening = true;
                    Engine.RecognizeAsync(RecognizeMode.Multiple);
                    Emit("{\"state\":\"listening\",\"gen\":" + gen + ",\"engine\":\"local\",\"culture\":\"" + Json(CurrentCulture) + "\"}");
                }
                catch (Exception ex)
                {
                    Listening = false;
                    Emit("{\"state\":\"error\",\"gen\":" + gen + ",\"code\":\"no_microphone\",\"message\":\"" + Json(ex.Message) + "\"}");
                }
            }
            else if (line.StartsWith("stop"))
            {
                int gen = CurrentGen;
                string[] parts = line.Split(' ');
                if (parts.Length > 1) { int g; if (int.TryParse(parts[1], out g)) gen = g; }
                Listening = false;
                try
                {
                    if (Engine != null)
                    {
                        Engine.RecognizeAsyncCancel();
                        try { Engine.SetInputToNull(); } catch { }
                    }
                }
                catch { }
                Emit("{\"state\":\"stopped\",\"gen\":" + gen + "}");
            }
        }
        Listening = false;
        DisposeEngine();
    }
}
`
