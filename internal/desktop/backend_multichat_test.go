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

	"bivir.local/code/internal/config"
)

func TestFolderChangeInAnotherChatWhileRunning(t *testing.T) {
	h := newHarness(t)
	if err := h.b.opt.Cfg.Update(func(c *config.Config) {
		c.PermissionMode = "auto"
	}); err != nil {
		t.Fatalf("config.Update: %v", err)
	}

	alphaStarted := make(chan struct{})
	releaseAlpha := make(chan struct{})
	var alphaOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseAlpha) }) }
	t.Cleanup(release)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		raw := string(body)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		send := func(payload string) {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
			if flusher != nil {
				flusher.Flush()
			}
		}
		last := req.Messages[len(req.Messages)-1]
		if last.Role == "tool" {
			if strings.Contains(raw, "alpha.txt") {
				send(`{"choices":[{"delta":{"content":"alpha done"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":4}}`)
			} else {
				send(`{"choices":[{"delta":{"content":"beta done"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":4}}`)
			}
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		if strings.Contains(raw, "alpha task") {
			alphaOnce.Do(func() { close(alphaStarted) })
			<-releaseAlpha
			send(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_alpha","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"alpha.txt\",\"content\":\"from alpha\\n\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
		} else {
			send(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_beta","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"beta.txt\",\"content\":\"from beta\\n\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
		}
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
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

	wsA := h.ws
	wsB := t.TempDir()

	// Draft moves to workspace A, then the first chat starts there.
	var setRes struct {
		Path    string      `json:"path"`
		App     appInfo     `json:"app"`
		Current CurrentView `json:"current"`
	}
	if err := h.call("app.set_workspace", map[string]any{"path": wsA}, &setRes); err != nil {
		t.Fatalf("set draft workspace A: %v", err)
	}
	if setRes.Current.Workspace != wsA {
		t.Fatalf("draft workspace = %q, want %q", setRes.Current.Workspace, wsA)
	}
	var sendA struct {
		Current CurrentView `json:"current"`
	}
	if err := h.call("chat.send", map[string]any{"text": "alpha task"}, &sendA); err != nil {
		t.Fatalf("chat.send A: %v", err)
	}
	sessionA := sendA.Current.ID
	if sendA.Current.Workspace != wsA {
		t.Fatalf("chat A workspace = %q, want %q", sendA.Current.Workspace, wsA)
	}
	select {
	case <-alphaStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("chat A never reached the model")
	}

	// While chat A is waiting on the model, open a new chat and pick another
	// project folder there. The running chat must not block this.
	var newRes struct {
		Current CurrentView `json:"current"`
	}
	if err := h.call("sessions.new", nil, &newRes); err != nil {
		t.Fatalf("sessions.new: %v", err)
	}
	if !newRes.Current.Draft || newRes.Current.Workspace != h.ws {
		t.Fatalf("new draft should start at the launch folder: %+v", newRes.Current)
	}
	if err := h.call("app.set_workspace", map[string]any{"path": wsB}, &setRes); err != nil {
		t.Fatalf("set draft workspace B while chat A runs: %v", err)
	}
	if setRes.App.Workspace != wsB || setRes.Current.Workspace != wsB || !setRes.Current.Draft {
		t.Fatalf("draft workspace after switch = app %q cur %+v", setRes.App.Workspace, setRes.Current)
	}

	// A second chat starts in workspace B and can run to completion while A is
	// still working in workspace A.
	var sendB struct {
		Current CurrentView `json:"current"`
	}
	if err := h.call("chat.send", map[string]any{"text": "beta task"}, &sendB); err != nil {
		t.Fatalf("chat.send B: %v", err)
	}
	sessionB := sendB.Current.ID
	if sessionB == sessionA || sendB.Current.Workspace != wsB {
		t.Fatalf("chat B = %+v, want workspace %q", sendB.Current, wsB)
	}
	h.waitAgentEvent(t, "done", 5*time.Second)
	if data, err := os.ReadFile(filepath.Join(wsB, "beta.txt")); err != nil || !strings.Contains(string(data), "from beta") {
		t.Fatalf("beta.txt not written in workspace B: %q err=%v", data, err)
	}
	if _, err := os.Stat(filepath.Join(wsA, "beta.txt")); err == nil {
		t.Fatal("beta.txt leaked into workspace A")
	}

	// Opening the project folder follows the open chat.
	h.mu.Lock()
	h.opened = nil
	h.mu.Unlock()
	if err := h.call("app.open_workspace", nil, nil); err != nil {
		t.Fatalf("app.open_workspace: %v", err)
	}
	h.mu.Lock()
	openedB := append([]string(nil), h.opened...)
	h.mu.Unlock()
	if len(openedB) != 1 || openedB[0] != wsB {
		t.Fatalf("open_workspace for chat B = %v, want [%s]", openedB, wsB)
	}

	// Release chat A: its tool still writes into workspace A even though the
	// open chat and the manager's default folder changed in the meantime.
	release()
	// Chat A is no longer the open chat, so its events are not pushed to the
	// UI; the run still finishes in the background and updates the store.
	deadline := time.Now().Add(5 * time.Second)
	for {
		sessA, err := h.b.opt.Store.Get(sessionA)
		if err == nil && len(sessA.Messages) > 0 && sessA.Messages[len(sessA.Messages)-1].Content == "alpha done" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("chat A did not finish in the background: %+v err=%v", sessA, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if data, err := os.ReadFile(filepath.Join(wsA, "alpha.txt")); err != nil || !strings.Contains(string(data), "from alpha") {
		t.Fatalf("alpha.txt not written in workspace A: %q err=%v", data, err)
	}
	if _, err := os.Stat(filepath.Join(wsB, "alpha.txt")); err == nil {
		t.Fatal("alpha.txt leaked into workspace B")
	}

	sessA, err := h.b.opt.Store.Get(sessionA)
	if err != nil {
		t.Fatalf("get session A: %v", err)
	}
	if sessA.Workspace != wsA {
		t.Fatalf("session A workspace = %q, want %q", sessA.Workspace, wsA)
	}
	if msgs := sessA.Messages; len(msgs) < 3 || msgs[len(msgs)-1].Content != "alpha done" {
		t.Fatalf("session A transcript = %+v", sessA.Messages)
	}
	sessB, err := h.b.opt.Store.Get(sessionB)
	if err != nil {
		t.Fatalf("get session B: %v", err)
	}
	if sessB.Workspace != wsB {
		t.Fatalf("session B workspace = %q, want %q", sessB.Workspace, wsB)
	}

	// Switching back to chat A makes its workspace current again.
	var openRes struct {
		Current CurrentView `json:"current"`
	}
	if err := h.call("sessions.open", map[string]any{"id": sessionA}, &openRes); err != nil {
		t.Fatalf("sessions.open A: %v", err)
	}
	if openRes.Current.ID != sessionA || openRes.Current.Workspace != wsA {
		t.Fatalf("opened chat A = %+v", openRes.Current)
	}
	h.mu.Lock()
	h.opened = nil
	h.mu.Unlock()
	if err := h.call("app.open_workspace", nil, nil); err != nil {
		t.Fatalf("app.open_workspace A: %v", err)
	}
	h.mu.Lock()
	openedA := append([]string(nil), h.opened...)
	h.mu.Unlock()
	if len(openedA) != 1 || openedA[0] != wsA {
		t.Fatalf("open_workspace for chat A = %v, want [%s]", openedA, wsA)
	}
}

func TestAttachmentsAddValidateAndSend(t *testing.T) {
	h := newHarness(t)
	if err := h.b.opt.Cfg.Update(func(c *config.Config) {
		c.PermissionMode = "auto"
	}); err != nil {
		t.Fatalf("config.Update: %v", err)
	}

	var mu sync.Mutex
	var reqBodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqBodies = append(reqBodies, string(body))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Got it.\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":15,\"completion_tokens\":3}}\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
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

	png := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("image-bytes")...)
	type addRes struct {
		Attachment struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			MIME string `json:"mime"`
			Size int64  `json:"size"`
			Kind string `json:"kind"`
			Data string `json:"data"`
			Text string `json:"text"`
		} `json:"attachment"`
	}

	// Image upload (with a data: URL prefix, as a browser FileReader sends it).
	var imgRes addRes
	if err := h.call("attachments.add", map[string]any{
		"name": "photo.png", "mime": "image/png",
		"data": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
	}, &imgRes); err != nil {
		t.Fatalf("attachments.add image: %v", err)
	}
	img := imgRes.Attachment
	if !strings.HasPrefix(img.ID, "att_") || img.Name != "photo.png" || img.MIME != "image/png" || img.Kind != "image" || img.Size != int64(len(png)) {
		t.Fatalf("image metadata = %+v", img)
	}
	if img.Data != "" || img.Text != "" {
		t.Fatalf("add response must not echo payloads: %+v", img)
	}

	// Text upload.
	notes := "# Notes\nhello attachment\n"
	var txtRes addRes
	if err := h.call("attachments.add", map[string]any{
		"name": "notes.md", "mime": "text/markdown",
		"data": base64.StdEncoding.EncodeToString([]byte(notes)),
	}, &txtRes); err != nil {
		t.Fatalf("attachments.add text: %v", err)
	}
	txt := txtRes.Attachment
	if txt.Kind != "text" || txt.Name != "notes.md" || txt.MIME != "text/markdown" {
		t.Fatalf("text metadata = %+v", txt)
	}

	// Validation errors.
	if err := h.call("attachments.add", map[string]any{
		"name": "archive.zip", "mime": "application/zip",
		"data": base64.StdEncoding.EncodeToString([]byte{0x50, 0x4b, 0x03, 0x04, 0x00, 0x01, 0xff, 0xfe}),
	}, nil); err == nil || !strings.Contains(err.Error(), "не поддерживается") {
		t.Fatalf("binary upload error = %v", err)
	}
	if err := h.call("attachments.add", map[string]any{
		"name": "fake.png", "mime": "image/png",
		"data": base64.StdEncoding.EncodeToString([]byte("this is plain text, not a png")),
	}, nil); err == nil || !strings.Contains(err.Error(), "не похож") {
		t.Fatalf("fake image error = %v", err)
	}
	big := strings.Repeat("a", maxAttachmentTextBytes+10)
	if err := h.call("attachments.add", map[string]any{
		"name": "big.txt", "mime": "text/plain",
		"data": base64.StdEncoding.EncodeToString([]byte(big)),
	}, nil); err == nil || !strings.Contains(err.Error(), "большой") {
		t.Fatalf("oversized text error = %v", err)
	}
	if err := h.call("attachments.add", map[string]any{"name": "empty.txt", "mime": "text/plain", "data": ""}, nil); err == nil {
		t.Fatal("empty upload should fail")
	}

	// Sending with attachments and no text is allowed, and the model receives
	// the hydrated payloads.
	var sendRes struct {
		Current CurrentView `json:"current"`
	}
	if err := h.call("chat.send", map[string]any{
		"text": "",
		"attachments": []map[string]any{
			{"id": img.ID, "name": img.Name, "mime": img.MIME, "size": img.Size, "kind": img.Kind},
			{"id": txt.ID, "name": txt.Name, "mime": txt.MIME, "size": txt.Size, "kind": txt.Kind},
		},
	}, &sendRes); err != nil {
		t.Fatalf("chat.send with attachments: %v", err)
	}
	h.waitAgentEvent(t, "done", 5*time.Second)

	mu.Lock()
	bodies := append([]string(nil), reqBodies...)
	mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("model requests = %d, want 1", len(bodies))
	}
	rawReq := bodies[0]
	if !strings.Contains(rawReq, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(png)) {
		t.Fatalf("image payload missing from model request: %s", rawReq)
	}
	if !strings.Contains(rawReq, "hello attachment") || !strings.Contains(rawReq, "attachment name=") {
		t.Fatalf("text attachment missing from model request: %s", rawReq)
	}

	// The transcript keeps metadata only.
	sess, err := h.b.opt.Store.Get(sendRes.Current.ID)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	if len(sess.Messages) == 0 {
		t.Fatal("no stored messages")
	}
	user := sess.Messages[0]
	if user.Role != "user" || len(user.Attachments) != 2 {
		t.Fatalf("stored user message = %+v", user)
	}
	for _, a := range user.Attachments {
		if a.Data != "" || a.Text != "" {
			t.Fatalf("stored attachment embeds payload: %+v", a)
		}
	}
	if user.Attachments[0].Kind != "image" || user.Attachments[1].Kind != "text" {
		t.Fatalf("stored attachment kinds = %+v", user.Attachments)
	}
	if sess.Title == "" {
		t.Fatal("attachment-only chat should still get a title")
	}

	// Preview data: image -> data URL, text -> raw text.
	var dataRes struct {
		DataURL string `json:"data_url"`
		Text    string `json:"text"`
	}
	if err := h.call("attachments.data", map[string]any{"id": img.ID}, &dataRes); err != nil {
		t.Fatalf("attachments.data image: %v", err)
	}
	if !strings.HasPrefix(dataRes.DataURL, "data:image/png;base64,") {
		t.Fatalf("image preview = %+v", dataRes)
	}
	dataRes = struct {
		DataURL string `json:"data_url"`
		Text    string `json:"text"`
	}{}
	if err := h.call("attachments.data", map[string]any{"id": txt.ID}, &dataRes); err != nil {
		t.Fatalf("attachments.data text: %v", err)
	}
	if dataRes.Text != notes {
		t.Fatalf("text preview = %q, want %q", dataRes.Text, notes)
	}
	for _, bad := range []string{"../secret", "att_missing", ""} {
		if err := h.call("attachments.data", map[string]any{"id": bad}, nil); err == nil {
			t.Fatalf("attachments.data %q should fail", bad)
		}
	}

	// Unknown attachment ids and empty messages are rejected on send.
	if err := h.call("chat.send", map[string]any{
		"text": "hi", "attachments": []map[string]any{{"id": "att_doesnotexist", "name": "x.txt", "mime": "text/plain", "kind": "text"}},
	}, nil); err == nil || !strings.Contains(err.Error(), "Вложение не найдено") {
		t.Fatalf("unknown attachment error = %v", err)
	}
	if err := h.call("chat.send", map[string]any{"text": "   "}, nil); err == nil || !strings.Contains(err.Error(), "сообщение пустое") {
		t.Fatalf("empty message error = %v", err)
	}
}
