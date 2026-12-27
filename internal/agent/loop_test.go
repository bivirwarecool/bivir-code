package agent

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

	"bivir.local/code/internal/config"
	"bivir.local/code/internal/llm"
	"bivir.local/code/internal/store"
)

// loopMsg is one message of an OpenAI-compatible request as seen by the
// scripted server.
type loopMsg struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

func (m loopMsg) text() string {
	var s string
	if err := json.Unmarshal(m.Content, &s); err == nil {
		return s
	}
	return ""
}

type loopReq struct {
	Messages []loopMsg `json:"messages"`
	Raw      string
}

// scriptedLoopServer is an OpenAI-compatible SSE endpoint whose replies are
// produced by the test per request index. Every request is captured verbatim.
type scriptedLoopServer struct {
	mu    sync.Mutex
	reqs  []loopReq
	srv   *httptest.Server
	reply func(n int, req loopReq, send func(string)) bool
}

func (s *scriptedLoopServer) requests() []loopReq {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]loopReq, len(s.reqs))
	copy(out, s.reqs)
	return out
}

func newScriptedLoopServer(t *testing.T, reply func(n int, req loopReq, send func(string)) bool) *scriptedLoopServer {
	t.Helper()
	s := &scriptedLoopServer{reply: reply}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req loopReq
		_ = json.Unmarshal(body, &req)
		req.Raw = string(body)
		s.mu.Lock()
		n := len(s.reqs)
		s.reqs = append(s.reqs, req)
		s.mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		send := func(payload string) {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
			if flusher != nil {
				flusher.Flush()
			}
		}
		if s.reply(n, req, send) {
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// loopSession creates a saved session pointed at the scripted server.
func (h *harness) loopSession(t *testing.T, srv *scriptedLoopServer, ws string) *store.Session {
	t.Helper()
	if ws == "" {
		ws = h.ws
	}
	if err := h.cfg.Update(func(c *config.Config) {
		c.Providers["custom"] = config.ProviderConfig{BaseURL: srv.srv.URL + "/v1"}
	}); err != nil {
		t.Fatalf("config.Update: %v", err)
	}
	now := time.Now().UnixMilli()
	sess := &store.Session{
		ID: store.NewID("ses"), Title: "New session", CreatedAt: now, UpdatedAt: now,
		Provider: "custom", Model: "scripted-model", Workspace: ws, Messages: []llm.Msg{},
	}
	if err := h.st.Save(sess); err != nil {
		t.Fatalf("save session: %v", err)
	}
	return sess
}

func loopRun(t *testing.T, h *harness, id string, timeout time.Duration) []Event {
	t.Helper()
	ch := subscribe(t, h.mgr, id)
	events, _ := collectUntil(t, ch, timeout, "done event", func(ev Event) bool { return ev.Type == "done" })
	return events
}

const (
	loopSSEAnswer = `{"choices":[{"delta":{"content":"%s"},"finish_reason":"stop"}],"usage":{"prompt_tokens":%d,"completion_tokens":%d}}`
	loopSSELength = `{"choices":[{"delta":{"content":"%s"},"finish_reason":"length"}],"usage":{"prompt_tokens":%d,"completion_tokens":%d}}`
)

func TestReasoningOnlyTurnAutoContinues(t *testing.T) {
	h := newHarness(t)
	srv := newScriptedLoopServer(t, func(n int, req loopReq, send func(string)) bool {
		switch n {
		case 0:
			send(`{"choices":[{"delta":{"reasoning_content":"Let me think about this for a very long time."}}]}`)
			send(`{"choices":[{"delta":{"reasoning_content":" Still thinking."},"finish_reason":"length"}],"usage":{"prompt_tokens":100,"completion_tokens":500}}`)
		default:
			send(fmt.Sprintf(loopSSEAnswer, "Готово: ответ.", 120, 20))
		}
		return true
	})
	sess := h.loopSession(t, srv, "")
	if err := h.mgr.Start(sess.ID, "solve the task"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	events := loopRun(t, h, sess.ID, 5*time.Second)

	reqs := srv.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2 (reasoning-only turn must be followed by a continuation)", len(reqs))
	}
	first := reqs[0].Messages
	second := reqs[1].Messages
	if got := first[len(first)-1].text(); got != "solve the task" {
		t.Fatalf("first request last message = %q", got)
	}
	lastSecond := second[len(second)-1]
	if lastSecond.Role != "user" || !strings.Contains(lastSecond.text(), "hit the output limit") {
		t.Fatalf("second request should end with a reasoning-limit nudge, got role=%q text=%q", lastSecond.Role, lastSecond.text())
	}

	if _, err := h.st.Get(sess.ID); err != nil {
		t.Fatalf("Get: %v", err)
	}
	stored, _ := h.st.Get(sess.ID)
	if len(stored.Messages) != 2 {
		t.Fatalf("stored messages = %d, want 2 (user + final answer, no reasoning-only bubble): %+v", len(stored.Messages), stored.Messages)
	}
	if stored.Messages[0].Role != "user" || stored.Messages[1].Role != "assistant" || stored.Messages[1].Content != "Готово: ответ." {
		t.Fatalf("stored transcript = %+v", stored.Messages)
	}
	if stored.Messages[0].Content != "solve the task" {
		t.Fatalf("transient nudge leaked into the transcript: %q", stored.Messages[0].Content)
	}
	if stored.Usage.Input != 220 || stored.Usage.Output != 520 {
		t.Fatalf("usage = %+v, want in=220 out=520 (both turns counted)", stored.Usage)
	}
	if n := countEvents(events, "message"); n != 1 {
		t.Fatalf("message events = %d, want 1 (no empty assistant bubble)", n)
	}
	if n := countEvents(events, "usage"); n < 2 {
		t.Fatalf("usage events = %d, want at least 2", n)
	}
	if hasEvent(events, "error") {
		t.Fatal("unexpected error event for a recovered run")
	}
}

func TestReasoningWithStopTurnAutoContinues(t *testing.T) {
	h := newHarness(t)
	srv := newScriptedLoopServer(t, func(n int, req loopReq, send func(string)) bool {
		switch n {
		case 0:
			// Reasoning is present but the model stops without any visible text.
			send(`{"choices":[{"delta":{"reasoning_content":"I know the answer but stay silent."},"finish_reason":"stop"}],"usage":{"prompt_tokens":30,"completion_tokens":10}}`)
		default:
			send(fmt.Sprintf(loopSSEAnswer, "Answer after silence.", 40, 10))
		}
		return true
	})
	sess := h.loopSession(t, srv, "")
	if err := h.mgr.Start(sess.ID, "hello"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	events := loopRun(t, h, sess.ID, 5*time.Second)

	reqs := srv.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	msgs := reqs[1].Messages
	last := msgs[len(msgs)-1]
	if last.Role != "user" || !strings.Contains(last.text(), "no visible answer") {
		t.Fatalf("second request should end with a no-answer nudge, got role=%q text=%q", last.Role, last.text())
	}
	stored, _ := h.st.Get(sess.ID)
	if len(stored.Messages) != 2 || stored.Messages[1].Content != "Answer after silence." {
		t.Fatalf("stored transcript = %+v", stored.Messages)
	}
	if n := countEvents(events, "message"); n != 1 {
		t.Fatalf("message events = %d, want 1", n)
	}
	if stored.Usage.Input != 70 || stored.Usage.Output != 20 {
		t.Fatalf("usage = %+v", stored.Usage)
	}
}

func TestAutoContinuationExhaustedPersistsError(t *testing.T) {
	h := newHarness(t)
	srv := newScriptedLoopServer(t, func(n int, req loopReq, send func(string)) bool {
		send(`{"choices":[{"delta":{"reasoning_content":"thinking forever"},"finish_reason":"length"}],"usage":{"prompt_tokens":10,"completion_tokens":7}}`)
		return true
	})
	sess := h.loopSession(t, srv, "")
	if err := h.mgr.Start(sess.ID, "do something"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	events := loopRun(t, h, sess.ID, 5*time.Second)

	if got := len(srv.requests()); got != 1+maxAutoContinuations {
		t.Fatalf("requests = %d, want %d", got, 1+maxAutoContinuations)
	}
	if !hasEvent(events, "error") {
		t.Fatal("expected an error event after exhausting auto-continuations")
	}
	stored, _ := h.st.Get(sess.ID)
	if len(stored.Messages) != 2 {
		t.Fatalf("stored messages = %d, want user + explanation: %+v", len(stored.Messages), stored.Messages)
	}
	last := stored.Messages[1]
	if last.Role != "assistant" || !strings.Contains(last.Error, "without a visible answer") {
		t.Fatalf("final message = %+v, want explanatory error", last)
	}
	if n := countEvents(events, "message"); n != 1 {
		t.Fatalf("message events = %d, want 1", n)
	}
	if stored.Usage.Input != 10*(1+maxAutoContinuations) || stored.Usage.Output != 7*(1+maxAutoContinuations) {
		t.Fatalf("usage = %+v", stored.Usage)
	}
}

func TestTruncatedAnswerContinues(t *testing.T) {
	h := newHarness(t)
	srv := newScriptedLoopServer(t, func(n int, req loopReq, send func(string)) bool {
		switch n {
		case 0:
			send(fmt.Sprintf(loopSSELength, "Part one. ", 50, 900))
		default:
			send(fmt.Sprintf(loopSSEAnswer, "Part two.", 60, 15))
		}
		return true
	})
	sess := h.loopSession(t, srv, "")
	if err := h.mgr.Start(sess.ID, "write a long answer"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	loopRun(t, h, sess.ID, 5*time.Second)

	reqs := srv.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	last := reqs[1].Messages[len(reqs[1].Messages)-1]
	if last.Role != "user" || !strings.Contains(last.text(), "cut off") {
		t.Fatalf("second request should ask to continue, got role=%q text=%q", last.Role, last.text())
	}
	stored, _ := h.st.Get(sess.ID)
	if len(stored.Messages) != 3 {
		t.Fatalf("stored messages = %d, want user + two answer parts: %+v", len(stored.Messages), stored.Messages)
	}
	if stored.Messages[1].Content != "Part one. " || stored.Messages[2].Content != "Part two." {
		t.Fatalf("answer parts = %q / %q", stored.Messages[1].Content, stored.Messages[2].Content)
	}
}

func TestCompleteAnswerDoesNotContinue(t *testing.T) {
	h := newHarness(t)
	srv := newScriptedLoopServer(t, func(n int, req loopReq, send func(string)) bool {
		send(fmt.Sprintf(loopSSEAnswer, "All done.", 20, 5))
		return true
	})
	sess := h.loopSession(t, srv, "")
	if err := h.mgr.Start(sess.ID, "hi"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	loopRun(t, h, sess.ID, 5*time.Second)
	if got := len(srv.requests()); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
}

func TestAttachmentHydrationAndMetadataPersistence(t *testing.T) {
	h := newHarness(t)
	attDir := filepath.Join(filepath.Dir(h.st.Dir()), "attachments")
	if err := os.MkdirAll(attDir, 0o755); err != nil {
		t.Fatal(err)
	}
	png := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("fake-image-body")...)
	if err := os.WriteFile(filepath.Join(attDir, "att_image0001"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	src := "package main\n\nfunc main() {}\n"
	if err := os.WriteFile(filepath.Join(attDir, "att_text0001"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := newScriptedLoopServer(t, func(n int, req loopReq, send func(string)) bool {
		send(fmt.Sprintf(loopSSEAnswer, "I see both files.", 30, 8))
		return true
	})
	sess := h.loopSession(t, srv, "")
	atts := []llm.Attachment{
		{ID: "att_image0001", Name: "shot.png", MIME: "image/png", Size: int64(len(png)), Kind: "image"},
		{ID: "att_text0001", Name: "main.go", MIME: "text/x-go", Size: int64(len(src)), Kind: "text"},
	}
	if err := h.mgr.StartWithAttachments(sess.ID, "Look at these", atts); err != nil {
		t.Fatalf("StartWithAttachments: %v", err)
	}
	loopRun(t, h, sess.ID, 5*time.Second)

	reqs := srv.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	var user loopMsg
	for _, m := range reqs[0].Messages {
		if m.Role == "user" {
			user = m
		}
	}
	var parts []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		ImageURL struct {
			URL string `json:"url"`
		} `json:"image_url"`
	}
	if err := json.Unmarshal(user.Content, &parts); err != nil {
		t.Fatalf("user content is not a multimodal parts array: %v raw=%s", err, user.Content)
	}
	var gotImage, gotText string
	for _, p := range parts {
		switch p.Type {
		case "image_url":
			gotImage = p.ImageURL.URL
		case "text":
			gotText += p.Text
		}
	}
	wantImage := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	if gotImage != wantImage {
		t.Fatalf("image attachment missing from request content: %q (parts=%+v)", gotImage, parts)
	}
	if !strings.Contains(gotText, `<attachment name="main.go" type="text/x-go">`) || !strings.Contains(gotText, "func main()") {
		t.Fatalf("text attachment missing from request content: %q", gotText)
	}
	if !strings.Contains(gotText, "Look at these") {
		t.Fatalf("user text missing from request content: %q", gotText)
	}
	if got := reqs[0].Messages[len(reqs[0].Messages)-1]; got.Role != "user" {
		t.Fatalf("last request message role = %q, want user", got.Role)
	}

	stored, _ := h.st.Get(sess.ID)
	if len(stored.Messages) != 2 {
		t.Fatalf("stored messages = %d", len(stored.Messages))
	}
	storedAtts := stored.Messages[0].Attachments
	if len(storedAtts) != 2 {
		t.Fatalf("stored attachments = %+v", storedAtts)
	}
	for _, a := range storedAtts {
		if a.Data != "" || a.Text != "" {
			t.Fatalf("stored attachment must keep metadata only: %+v", a)
		}
	}
	if storedAtts[0].ID != "att_image0001" || storedAtts[0].Name != "shot.png" || storedAtts[0].MIME != "image/png" || storedAtts[0].Kind != "image" {
		t.Fatalf("stored image metadata = %+v", storedAtts[0])
	}
	if storedAtts[1].Kind != "text" {
		t.Fatalf("stored text metadata = %+v", storedAtts[1])
	}
}

func TestConcurrentSessionsKeepTheirOwnWorkspace(t *testing.T) {
	h := newHarness(t)
	wsA := h.ws
	wsB := t.TempDir()

	// A workspace skill in B must show up only in B's system prompt.
	skillDir := filepath.Join(wsB, ".bivir", "skills", "beta-only-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: Beta Only Skill\ndescription: Present in workspace B\n---\n\n# Body\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	alphaStarted := make(chan struct{})
	releaseAlpha := make(chan struct{})
	var alphaOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseAlpha) }) }
	t.Cleanup(release)
	if err := h.cfg.Update(func(c *config.Config) { c.PermissionMode = "auto" }); err != nil {
		t.Fatalf("config.Update: %v", err)
	}
	srv := newScriptedLoopServer(t, func(n int, req loopReq, send func(string)) bool {
		last := req.Messages[len(req.Messages)-1]
		if last.Role == "tool" {
			if strings.Contains(req.Raw, "alpha.txt") {
				send(fmt.Sprintf(loopSSEAnswer, "alpha done", 12, 4))
			} else {
				send(fmt.Sprintf(loopSSEAnswer, "beta done", 12, 4))
			}
			return true
		}
		if strings.Contains(req.Raw, "alpha task") {
			alphaOnce.Do(func() { close(alphaStarted) })
			<-releaseAlpha
			send(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_alpha","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"alpha.txt\",\"content\":\"from alpha\\n\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
			return true
		}
		send(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_beta","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"beta.txt\",\"content\":\"from beta\\n\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
		return true
	})

	sessA := h.loopSession(t, srv, wsA)
	sessB := h.loopSession(t, srv, wsB)

	if err := h.mgr.Start(sessA.ID, "alpha task"); err != nil {
		t.Fatalf("Start A: %v", err)
	}
	select {
	case <-alphaStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("alpha run never reached the model")
	}

	// While A is blocked mid-turn, run B in another workspace and also switch
	// the manager's default workspace: neither may move A's tool root.
	if err := h.mgr.Start(sessB.ID, "beta task"); err != nil {
		t.Fatalf("Start B: %v", err)
	}
	loopRun(t, h, sessB.ID, 5*time.Second)
	h.mgr.SetWorkspace(wsB)

	release()
	loopRun(t, h, sessA.ID, 5*time.Second)

	if data, err := os.ReadFile(filepath.Join(wsA, "alpha.txt")); err != nil || !strings.Contains(string(data), "from alpha") {
		t.Fatalf("alpha.txt not written in workspace A: %q err=%v", data, err)
	}
	if _, err := os.Stat(filepath.Join(wsB, "alpha.txt")); err == nil {
		t.Fatal("alpha.txt leaked into workspace B")
	}
	if data, err := os.ReadFile(filepath.Join(wsB, "beta.txt")); err != nil || !strings.Contains(string(data), "from beta") {
		t.Fatalf("beta.txt not written in workspace B: %q err=%v", data, err)
	}
	if _, err := os.Stat(filepath.Join(wsA, "beta.txt")); err == nil {
		t.Fatal("beta.txt leaked into workspace A")
	}

	sawA, sawB := false, false
	for _, req := range srv.requests() {
		if len(req.Messages) == 0 || req.Messages[0].Role != "system" {
			continue
		}
		sys := req.Messages[0].text()
		isA := strings.Contains(req.Raw, "alpha task") || strings.Contains(req.Raw, "alpha.txt")
		isB := strings.Contains(req.Raw, "beta task") || strings.Contains(req.Raw, "beta.txt")
		if isA {
			if !strings.Contains(sys, wsA) || strings.Contains(sys, wsB) {
				t.Errorf("workspace A prompt mentions wrong root: %q", sys[:min(len(sys), 400)])
			}
			if strings.Contains(sys, "beta-only-skill") {
				t.Error("workspace B skill leaked into workspace A prompt")
			}
			sawA = true
		}
		if isB {
			if !strings.Contains(sys, wsB) || strings.Contains(sys, wsA) {
				t.Errorf("workspace B prompt mentions wrong root: %q", sys[:min(len(sys), 400)])
			}
			if !strings.Contains(sys, "beta-only-skill") {
				t.Error("workspace B skill missing from workspace B prompt")
			}
			sawB = true
		}
	}
	if !sawA || !sawB {
		t.Fatalf("did not observe both workspaces in prompts (sawA=%v sawB=%v)", sawA, sawB)
	}
}

