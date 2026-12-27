package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Local speech recognition on top of whisper.cpp.
//
// The command-line runtime (whisper-cli.exe and the DLLs it loads) is embedded
// into bivir.exe and extracted to <data>/voice/whisper/bin on first use, so
// there is nothing for the user to install. The acoustic model is too large to
// embed: it is downloaded once into <data>/voice/whisper/models and then used
// completely offline. Unlike the Windows System.Speech recognizer, Whisper
// understands every interface language (Russian, English, German, …) without
// any language pack.

//go:embed whisper_bin/*
var whisperRuntimeFS embed.FS

const whisperRuntimeDir = "whisper_bin"

// whisperModelSpec describes one downloadable ggml model file.
type whisperModelSpec struct {
	Key    string
	File   string
	Size   int64
	SHA256 string
	URLs   []string
}

const (
	whisperHFBase     = "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/"
	whisperHFMirror   = "https://hf-mirror.com/ggerganov/whisper.cpp/resolve/main/"
	whisperModelBase  = "ggml-base-q5_1.bin"
	whisperModelTiny  = "ggml-tiny-q5_1.bin"
	whisperModelWait  = 6 * time.Minute
	whisperRunTimeout = 90 * time.Second
	whisperUserAgent  = "bivir-code"
)

// whisperModelSpecs is the ordered list of models: the accurate base model is
// preferred; the smaller tiny model is the fallback when base cannot be
// downloaded and the safety net when base is missing on disk.
var whisperModelSpecs = []whisperModelSpec{
	{
		Key: "base", File: whisperModelBase, Size: 59707625,
		SHA256: "422f1ae452ade6f30a004d7e5c6a43195e4433bc370bf23fac9cc591f01a8898",
		URLs:   []string{whisperHFBase + whisperModelBase, whisperHFMirror + whisperModelBase},
	},
	{
		Key: "tiny", File: whisperModelTiny, Size: 32152673,
		SHA256: "818710568da3ca15689e31a743197b520007872ff9576237bda97bd1b469c3d7",
		URLs:   []string{whisperHFBase + whisperModelTiny, whisperHFMirror + whisperModelTiny},
	},
}

// whisperJob tracks one in-flight model download. Progress is polled by
// waiters, which keeps the download independent of any single request (a
// canceled transcription must not abort the download other callers wait on).
type whisperJob struct {
	mu       sync.Mutex
	done     int64
	total    int64
	finished bool
	err      error
}

// whisperEngine owns the extracted runtime and the model directory.
type whisperEngine struct {
	dir      string
	binDir   string
	modelDir string
	tmpDir   string

	mu      sync.Mutex
	extract chan struct{}
	extErr  error
	jobs    map[string]*whisperJob
	specs   []whisperModelSpec

	clientOnce sync.Once
	client     *http.Client
}

func newWhisperEngine(dataDir string) *whisperEngine {
	root := filepath.Join(dataDir, "voice", "whisper")
	return &whisperEngine{
		dir:      root,
		binDir:   filepath.Join(root, "bin"),
		modelDir: filepath.Join(root, "models"),
		tmpDir:   filepath.Join(root, "tmp"),
		jobs:     map[string]*whisperJob{},
		specs:    whisperModelSpecs,
	}
}

func (e *whisperEngine) modelSpecs() []whisperModelSpec {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]whisperModelSpec(nil), e.specs...)
}

func (e *whisperEngine) httpClient() *http.Client {
	e.clientOnce.Do(func() {
		tr := &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
			IdleConnTimeout:       60 * time.Second,
			ForceAttemptHTTP2:     true,
		}
		e.client = &http.Client{Transport: tr}
	})
	return e.client
}

// ---------------------------------------------------------------------------
// Runtime extraction
// ---------------------------------------------------------------------------

// whisperRuntimeReady reports whether every embedded runtime file is already
// present in binDir with the expected size.
func whisperRuntimeReady(binDir string) bool {
	entries, err := fs.ReadDir(whisperRuntimeFS, whisperRuntimeDir)
	if err != nil || len(entries) == 0 {
		return false
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			return false
		}
		st, err := os.Stat(filepath.Join(binDir, ent.Name()))
		if err != nil || !st.Mode().IsRegular() || st.Size() != info.Size() {
			return false
		}
	}
	return true
}

func extractWhisperRuntime(binDir string) error {
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return fmt.Errorf("не удалось создать папку голосового движка: %v", err)
	}
	entries, err := fs.ReadDir(whisperRuntimeFS, whisperRuntimeDir)
	if err != nil {
		return fmt.Errorf("встроенный голосовой движок недоступен: %v", err)
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		data, err := whisperRuntimeFS.ReadFile(whisperRuntimeDir + "/" + ent.Name())
		if err != nil {
			return fmt.Errorf("встроенный голосовой движок недоступен: %v", err)
		}
		dst := filepath.Join(binDir, ent.Name())
		if st, err := os.Stat(dst); err == nil && st.Mode().IsRegular() && st.Size() == int64(len(data)) {
			continue
		}
		tmp := dst + fmt.Sprintf(".%d.tmp", os.Getpid())
		if err := os.WriteFile(tmp, data, 0o755); err != nil {
			_ = os.Remove(tmp)
			return fmt.Errorf("не удалось распаковать голосовой движок: %v", err)
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			// Another instance may hold the file open; it is usable when the
			// size on disk already matches what we would write.
			if st, serr := os.Stat(dst); serr != nil || st.Size() != int64(len(data)) {
				return fmt.Errorf("не удалось распаковать голосовой движок: %v", err)
			}
		}
	}
	return nil
}

// ensureRuntime extracts the embedded runtime once per process. Concurrent
// callers wait for the same extraction.
func (e *whisperEngine) ensureRuntime() (string, error) {
	e.mu.Lock()
	if whisperRuntimeReady(e.binDir) {
		e.mu.Unlock()
		return e.binDir, nil
	}
	if e.extract != nil {
		ch := e.extract
		e.mu.Unlock()
		<-ch
		e.mu.Lock()
		err := e.extErr
		e.mu.Unlock()
		if err != nil {
			return "", err
		}
		return e.binDir, nil
	}
	ch := make(chan struct{})
	e.extract = ch
	e.mu.Unlock()

	err := extractWhisperRuntime(e.binDir)

	e.mu.Lock()
	e.extErr = err
	e.extract = nil
	close(ch)
	e.mu.Unlock()
	if err != nil {
		return "", err
	}
	return e.binDir, nil
}

// ---------------------------------------------------------------------------
// Models
// ---------------------------------------------------------------------------

func (e *whisperEngine) modelPath(spec whisperModelSpec) string {
	return filepath.Join(e.modelDir, spec.File)
}

func (e *whisperEngine) modelValid(spec whisperModelSpec) bool {
	st, err := os.Stat(e.modelPath(spec))
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	if spec.Size > 0 && st.Size() != spec.Size {
		return false
	}
	return st.Size() > 0
}

// hasModel reports whether any usable model file is already on disk.
func (e *whisperEngine) hasModel() bool {
	_, _, ok := e.readyModel()
	return ok
}

// voiceModelError marks failures of the local speech model (extraction or
// download) so the UI can show the dedicated "model download failed" message.
type voiceModelError struct{ err error }

func (e *voiceModelError) Error() string { return e.err.Error() }
func (e *voiceModelError) Unwrap() error { return e.err }

// readyModel returns the path and key of the best model already on disk.
func (e *whisperEngine) readyModel() (path, key string, ok bool) {
	for _, spec := range e.modelSpecs() {
		if e.modelValid(spec) {
			return e.modelPath(spec), spec.Key, true
		}
	}
	return "", "", false
}

func (e *whisperEngine) startJob(spec whisperModelSpec) *whisperJob {
	e.mu.Lock()
	defer e.mu.Unlock()
	if j, ok := e.jobs[spec.Key]; ok {
		return j
	}
	j := &whisperJob{total: spec.Size}
	e.jobs[spec.Key] = j
	go func() {
		err := e.downloadModel(spec, j)
		j.mu.Lock()
		j.finished = true
		j.err = err
		j.mu.Unlock()
		e.mu.Lock()
		delete(e.jobs, spec.Key)
		e.mu.Unlock()
	}()
	return j
}

func (e *whisperEngine) downloadModel(spec whisperModelSpec, job *whisperJob) error {
	if err := os.MkdirAll(e.modelDir, 0o755); err != nil {
		return fmt.Errorf("не удалось создать папку моделей: %v", err)
	}
	var lastErr error
	for _, url := range spec.URLs {
		if err := e.downloadFrom(url, spec, job); err == nil {
			job.mu.Lock()
			job.done = spec.Size
			job.mu.Unlock()
			return nil
		} else {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = errors.New("нет доступных адресов загрузки")
	}
	return fmt.Errorf("не удалось скачать модель распознавания речи: %v", lastErr)
}

func (e *whisperEngine) downloadFrom(url string, spec whisperModelSpec, job *whisperJob) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", whisperUserAgent)
	resp, err := e.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	part := e.modelPath(spec) + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(part)
	}
	h := sha256.New()
	written := int64(0)
	buf := make([]byte, 256*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				cleanup()
				return werr
			}
			_, _ = h.Write(buf[:n])
			written += int64(n)
			job.mu.Lock()
			job.done = written
			job.mu.Unlock()
			if spec.Size > 0 && written > spec.Size {
				cleanup()
				return errors.New("файл модели больше ожидаемого размера")
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			cleanup()
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(part)
		return err
	}
	if spec.Size > 0 && written != spec.Size {
		_ = os.Remove(part)
		return fmt.Errorf("неполный файл: %d из %d байт", written, spec.Size)
	}
	if spec.SHA256 != "" {
		if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, spec.SHA256) {
			_ = os.Remove(part)
			return errors.New("контрольная сумма файла модели не совпадает")
		}
	}
	if err := os.Rename(part, e.modelPath(spec)); err != nil {
		_ = os.Remove(part)
		return err
	}
	return nil
}

// waitJob blocks until the download finishes, ctx is canceled, or the job
// fails. progress is called whenever the downloaded byte count changes.
func waitJob(ctx context.Context, job *whisperJob, progress func(done, total int64)) error {
	ticker := time.NewTicker(120 * time.Millisecond)
	defer ticker.Stop()
	reported := int64(-1)
	for {
		job.mu.Lock()
		done, total, finished, err := job.done, job.total, job.finished, job.err
		job.mu.Unlock()
		if progress != nil && done != reported {
			reported = done
			progress(done, total)
		}
		if finished {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// ensureModel returns the path of a usable model, starting the download of the
// base model when none is on disk yet. If base cannot be downloaded the tiny
// model is tried as a fallback. The download itself is not bound to ctx: it
// keeps running in the background when a caller gives up waiting.
func (e *whisperEngine) ensureModel(ctx context.Context, progress func(done, total int64)) (string, error) {
	if p, _, ok := e.readyModel(); ok {
		return p, nil
	}
	var lastErr error
	for _, spec := range e.modelSpecs() {
		if e.modelValid(spec) {
			return e.modelPath(spec), nil
		}
		job := e.startJob(spec)
		err := waitJob(ctx, job, progress)
		if err == nil {
			if e.modelValid(spec) {
				return e.modelPath(spec), nil
			}
			err = errors.New("файл модели распознавания речи повреждён")
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("модель распознавания речи недоступна")
	}
	return "", lastErr
}

// warmUpDisabled reports whether background warm-up (runtime extraction and
// the 60 MB model download) should be skipped, for example in unit tests.
func warmUpDisabled() bool {
	return strings.TrimSpace(os.Getenv("BIVIR_NO_VOICE_WARMUP")) != ""
}

// warmUp prepares the runtime and downloads the preferred model in the
// background so the first press of the microphone button transcribes at once.
func (e *whisperEngine) warmUp() {
	if _, err := e.ensureRuntime(); err != nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), whisperModelWait)
		defer cancel()
		_, _ = e.ensureModel(ctx, nil)
	}()
}

// ---------------------------------------------------------------------------
// Transcription
// ---------------------------------------------------------------------------

var whisperMarkerRe = regexp.MustCompile(`(?i)\[\s*(blank_audio|silence|music|applause|laughter|inaudible|noise|sound|blank)\s*\]|\(\s*(music|silence|applause|laughter|inaudible)\s*\)|♪+`)

// whisperLanguageArg maps an ISO-639-1 code to whisper-cli's -l value. An
// unknown or empty code lets Whisper detect the language itself.
func whisperLanguageArg(code string) string {
	if lang := languageCode(code); lang != "" {
		return lang
	}
	return "auto"
}

func whisperThreads() int {
	n := runtime.NumCPU()
	if n < 2 {
		n = 2
	}
	if n > 8 {
		n = 8
	}
	return n
}

// cleanWhisperText turns whisper-cli's stdout into a single clean line of
// dictated text, dropping non-speech markers such as [BLANK_AUDIO].
func cleanWhisperText(raw string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	var lines []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(whisperMarkerRe.ReplaceAllString(line, " "))
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			continue
		}
		lines = append(lines, line)
	}
	return cleanTranscript(strings.Join(lines, " "))
}

// transcribeWhisper writes the WAV to a temporary file and runs whisper-cli on
// it. It returns the recognized text (possibly empty for silence).
func transcribeWhisper(ctx context.Context, binDir, modelPath string, wav []byte, langCode, tmpDir string) (string, error) {
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return "", fmt.Errorf("не удалось подготовить распознавание речи: %v", err)
	}
	f, err := os.CreateTemp(tmpDir, "stt-*.wav")
	if err != nil {
		return "", fmt.Errorf("не удалось подготовить распознавание речи: %v", err)
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err := f.Write(wav); err != nil {
		_ = f.Close()
		return "", fmt.Errorf("не удалось подготовить распознавание речи: %v", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("не удалось подготовить распознавание речи: %v", err)
	}

	args := []string{
		"-m", modelPath,
		"-f", name,
		"-l", whisperLanguageArg(langCode),
		"-t", strconv.Itoa(whisperThreads()),
		"-nt", "-np", "-sns", "-ng",
	}
	runCtx, cancel := context.WithTimeout(ctx, whisperRunTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, filepath.Join(binDir, "whisper-cli.exe"), args...)
	cmd.Dir = binDir
	cmd.SysProcAttr = whisperSysProcAttr()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return "", errors.New("распознавание речи заняло слишком много времени")
		}
		msg := ""
		if lines := strings.Split(strings.TrimSpace(stderr.String()), "\n"); len(lines) > 0 {
			msg = clipErr(lines[len(lines)-1])
		}
		if msg != "" {
			return "", fmt.Errorf("распознавание речи не удалось: %v (%s)", err, msg)
		}
		return "", fmt.Errorf("распознавание речи не удалось: %v", err)
	}
	return cleanWhisperText(string(out)), nil
}
