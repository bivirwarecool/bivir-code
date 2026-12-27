package desktop

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bivir.local/code/internal/config"
	"bivir.local/code/internal/projects"
)

// simpleChatServer streams a single text answer. When block is non-nil the
// first model call waits for it to be closed (so the "working" state can be
// observed) before answering.
func simpleChatServer(t *testing.T, block <-chan struct{}) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if block != nil && strings.Contains(string(body), "slow question") {
			<-block
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"all done"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`+"\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv
}

func configureChatProvider(t *testing.T, h *backendHarness, srv *httptest.Server) {
	t.Helper()
	if err := h.b.opt.Cfg.Update(func(c *config.Config) {
		c.Providers["custom"] = config.ProviderConfig{BaseURL: srv.URL + "/v1"}
		c.DefaultProvider = "custom"
		c.DefaultModel = "scripted-model"
		c.PermissionMode = "auto"
	}); err != nil {
		t.Fatalf("config.Update: %v", err)
	}
	h.b.mu.Lock()
	h.b.resetDraftLocked()
	h.b.mu.Unlock()
}

func (h *backendHarness) eventsOfType(kind string) []map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []map[string]any
	for _, ev := range h.pushLog {
		m, ok := ev.(map[string]any)
		if ok && m["type"] == kind {
			out = append(out, m)
		}
	}
	return out
}

type projectListResp struct {
	Project  projects.Project   `json:"project"`
	Projects []projects.Project `json:"projects"`
}

func TestProjectsLifecycle(t *testing.T) {
	h := newHarness(t)
	srv := simpleChatServer(t, nil)
	configureChatProvider(t, h, srv)

	// --- create with a folder that does not exist yet ------------------------
	alphaPath := filepath.Join(t.TempDir(), "nested", "alpha")
	var created projectListResp
	if err := h.call("projects.create", map[string]any{"name": "  Alpha   App ", "path": alphaPath}, &created); err != nil {
		t.Fatalf("projects.create: %v", err)
	}
	alpha := created.Project
	if !strings.HasPrefix(alpha.ID, "prj_") || alpha.Name != "Alpha App" || alpha.Path != alphaPath {
		t.Fatalf("created project = %+v", alpha)
	}
	if st, err := os.Stat(alphaPath); err != nil || !st.IsDir() {
		t.Fatalf("project folder was not created: %v", err)
	}
	if len(created.Projects) != 1 {
		t.Fatalf("projects after create = %+v", created.Projects)
	}

	// --- default folder = current workspace ---------------------------------
	var defaulted projectListResp
	if err := h.call("projects.create", map[string]any{"name": "Default Folder"}, &defaulted); err != nil {
		t.Fatalf("projects.create default folder: %v", err)
	}
	if defaulted.Project.Path != h.ws {
		t.Fatalf("default project path = %q, want workspace %q", defaulted.Project.Path, h.ws)
	}

	// --- validation ---------------------------------------------------------
	dupPath := filepath.Join(t.TempDir(), "must-not-be-created")
	if err := h.call("projects.create", map[string]any{"name": "alpha app", "path": dupPath}, nil); err == nil || !strings.Contains(err.Error(), "уже существует") {
		t.Fatalf("duplicate name error = %v", err)
	}
	if _, err := os.Stat(dupPath); err == nil {
		t.Fatal("duplicate project name must not create its folder")
	}
	if err := h.call("projects.create", map[string]any{"name": "   "}, nil); err == nil || !strings.Contains(err.Error(), "не может быть пустым") {
		t.Fatalf("empty name error = %v", err)
	}
	if err := h.call("projects.create", map[string]any{"name": "Rel", "path": "relative\\dir"}, nil); err == nil || !strings.Contains(err.Error(), "полный путь") {
		t.Fatalf("relative path error = %v", err)
	}
	if err := h.call("projects.create", map[string]any{"name": strings.Repeat("я", projects.MaxNameRunes+1)}, nil); err == nil || !strings.Contains(err.Error(), "длиннее") {
		t.Fatalf("long name error = %v", err)
	}

	// --- list ---------------------------------------------------------------
	var listed projectListResp
	if err := h.call("projects.list", nil, &listed); err != nil || len(listed.Projects) != 2 {
		t.Fatalf("projects.list = %+v err=%v", listed, err)
	}
	if got := h.eventsOfType("projects"); len(got) == 0 {
		t.Fatal("projects.create did not push the projects list")
	}

	// --- update: rename keeps folder when path is empty ---------------------
	var updated projectListResp
	if err := h.call("projects.update", map[string]any{"id": alpha.ID, "name": "Alpha Renamed", "path": ""}, &updated); err != nil {
		t.Fatalf("projects.update: %v", err)
	}
	if updated.Project.Name != "Alpha Renamed" || updated.Project.Path != alphaPath {
		t.Fatalf("updated project = %+v", updated.Project)
	}
	if err := h.call("projects.update", map[string]any{"id": alpha.ID, "name": "Default Folder"}, nil); err == nil || !strings.Contains(err.Error(), "уже существует") {
		t.Fatalf("rename to duplicate error = %v", err)
	}
	if err := h.call("projects.update", map[string]any{"id": "prj_missing", "name": "X"}, nil); err == nil || !strings.Contains(err.Error(), "не найден") {
		t.Fatalf("update missing error = %v", err)
	}
	// Moving a project to a new folder creates that folder.
	movedPath := filepath.Join(t.TempDir(), "moved-alpha")
	if err := h.call("projects.update", map[string]any{"id": alpha.ID, "name": "Alpha Renamed", "path": movedPath}, &updated); err != nil {
		t.Fatalf("projects.update move: %v", err)
	}
	if updated.Project.Path != movedPath {
		t.Fatalf("moved project path = %q", updated.Project.Path)
	}
	if st, err := os.Stat(movedPath); err != nil || !st.IsDir() {
		t.Fatalf("moved project folder was not created: %v", err)
	}
	// Move back for the rest of the test.
	if err := h.call("projects.update", map[string]any{"id": alpha.ID, "name": "Alpha Renamed", "path": alphaPath}, &updated); err != nil {
		t.Fatalf("projects.update move back: %v", err)
	}

	// --- "+" on a project starts a new chat in that project ------------------
	var newChat struct {
		Current CurrentView `json:"current"`
		App     appInfo     `json:"app"`
	}
	if err := h.call("projects.new_chat", map[string]any{"id": alpha.ID}, &newChat); err != nil {
		t.Fatalf("projects.new_chat: %v", err)
	}
	if !newChat.Current.Draft || newChat.Current.ProjectID != alpha.ID || newChat.Current.Workspace != alphaPath {
		t.Fatalf("project draft = %+v", newChat.Current)
	}
	if newChat.App.Workspace != alphaPath {
		t.Fatalf("app workspace for project draft = %q, want %q", newChat.App.Workspace, alphaPath)
	}
	if err := h.call("projects.new_chat", map[string]any{"id": "prj_missing"}, nil); err == nil || !strings.Contains(err.Error(), "не найден") {
		t.Fatalf("new_chat missing error = %v", err)
	}

	// The first message turns the draft into a session grouped under the project.
	var sent struct {
		Current  CurrentView `json:"current"`
		Sessions []struct {
			ID        string `json:"id"`
			ProjectID string `json:"project_id"`
		} `json:"sessions"`
	}
	if err := h.call("chat.send", map[string]any{"text": "hello project"}, &sent); err != nil {
		t.Fatalf("chat.send: %v", err)
	}
	sessionID := sent.Current.ID
	if sessionID == "" || sent.Current.ProjectID != alpha.ID || sent.Current.Workspace != alphaPath {
		t.Fatalf("project chat = %+v", sent.Current)
	}
	h.waitAgentEvent(t, "done", 5*time.Second)
	sess, err := h.b.opt.Store.Get(sessionID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if sess.ProjectID != alpha.ID || sess.Workspace != alphaPath {
		t.Fatalf("stored session project=%q workspace=%q", sess.ProjectID, sess.Workspace)
	}
	var summaries []struct {
		ID        string `json:"id"`
		ProjectID string `json:"project_id"`
	}
	if err := h.call("sessions.list", nil, &struct {
		Sessions *[]struct {
			ID        string `json:"id"`
			ProjectID string `json:"project_id"`
		} `json:"sessions"`
	}{Sessions: &summaries}); err != nil {
		t.Fatalf("sessions.list: %v", err)
	}
	found := false
	for _, s := range summaries {
		if s.ID == sessionID {
			found = true
			if s.ProjectID != alpha.ID {
				t.Fatalf("summary project_id = %q, want %q", s.ProjectID, alpha.ID)
			}
		}
	}
	if !found {
		t.Fatalf("session %s missing from summaries", sessionID)
	}

	// --- sessions.new gives an ungrouped draft at the launch folder ----------
	var fresh struct {
		Current CurrentView `json:"current"`
	}
	if err := h.call("sessions.new", nil, &fresh); err != nil {
		t.Fatalf("sessions.new: %v", err)
	}
	if !fresh.Current.Draft || fresh.Current.ProjectID != "" || fresh.Current.Workspace != h.ws {
		t.Fatalf("sessions.new draft = %+v", fresh.Current)
	}

	// --- reopening the chat restores its project and folder ------------------
	var reopened struct {
		Current CurrentView `json:"current"`
	}
	if err := h.call("sessions.open", map[string]any{"id": sessionID}, &reopened); err != nil {
		t.Fatalf("sessions.open: %v", err)
	}
	if reopened.Current.ProjectID != alpha.ID || reopened.Current.Workspace != alphaPath {
		t.Fatalf("reopened project chat = %+v", reopened.Current)
	}

	// --- deleting a project keeps its chats, now ungrouped -------------------
	var deleted struct {
		Current  CurrentView `json:"current"`
		Projects []struct {
			ID string `json:"id"`
		} `json:"projects"`
		Sessions []struct {
			ID        string `json:"id"`
			ProjectID string `json:"project_id"`
		} `json:"sessions"`
	}
	if err := h.call("projects.delete", map[string]any{"id": alpha.ID}, &deleted); err != nil {
		t.Fatalf("projects.delete: %v", err)
	}
	if len(deleted.Projects) != 1 || deleted.Projects[0].ID != defaulted.Project.ID {
		t.Fatalf("projects after delete = %+v", deleted.Projects)
	}
	kept := false
	for _, s := range deleted.Sessions {
		if s.ID == sessionID {
			kept = true
			if s.ProjectID != "" {
				t.Fatalf("chat of deleted project still grouped: %+v", s)
			}
		}
	}
	if !kept {
		t.Fatal("deleting a project must keep its chats")
	}
	if deleted.Current.ID != sessionID || deleted.Current.ProjectID != "" {
		t.Fatalf("current view after project delete = %+v", deleted.Current)
	}
	sess, err = h.b.opt.Store.Get(sessionID)
	if err != nil || sess.ProjectID != "" {
		t.Fatalf("stored session after project delete: project=%q err=%v", sess.ProjectID, err)
	}
	// The folder on disk is untouched.
	if st, err := os.Stat(alphaPath); err != nil || !st.IsDir() {
		t.Fatalf("deleting a project must not delete its folder: %v", err)
	}
	if err := h.call("projects.delete", map[string]any{"id": alpha.ID}, nil); err == nil || !strings.Contains(err.Error(), "не найден") {
		t.Fatalf("second delete error = %v", err)
	}
}

func TestProjectsDeletedWhileDraftingClearsDraftProject(t *testing.T) {
	h := newHarness(t)
	srv := simpleChatServer(t, nil)
	configureChatProvider(t, h, srv)
	projDir := filepath.Join(t.TempDir(), "proj")
	var created projectListResp
	if err := h.call("projects.create", map[string]any{"name": "Proj", "path": projDir}, &created); err != nil {
		t.Fatalf("create: %v", err)
	}
	var newChat struct {
		Current CurrentView `json:"current"`
	}
	if err := h.call("projects.new_chat", map[string]any{"id": created.Project.ID}, &newChat); err != nil {
		t.Fatalf("new_chat: %v", err)
	}
	if newChat.Current.ProjectID != created.Project.ID {
		t.Fatalf("draft project = %q", newChat.Current.ProjectID)
	}
	var deleted struct {
		Current CurrentView `json:"current"`
	}
	if err := h.call("projects.delete", map[string]any{"id": created.Project.ID}, &deleted); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if !deleted.Current.Draft || deleted.Current.ProjectID != "" {
		t.Fatalf("draft after project delete = %+v", deleted.Current)
	}
	// Sending now creates an ungrouped chat even though a project folder was chosen.
	var sent struct {
		Current CurrentView `json:"current"`
	}
	if err := h.call("chat.send", map[string]any{"text": "after delete"}, &sent); err != nil {
		t.Fatalf("chat.send: %v", err)
	}
	if sent.Current.ProjectID != "" {
		t.Fatalf("chat created after project delete has project %q", sent.Current.ProjectID)
	}
	h.waitAgentEvent(t, "done", 5*time.Second)
}

func TestCustomProviderDisplayNameInBootstrap(t *testing.T) {
	h := newHarness(t)
	srv := simpleChatServer(t, nil)
	configureChatProvider(t, h, srv)
	type providersResp struct {
		Providers []ProviderView `json:"providers"`
	}
	customName := func() (string, map[string]string) {
		t.Helper()
		var boot providersResp
		if err := h.call("bootstrap", nil, &boot); err != nil {
			t.Fatalf("bootstrap: %v", err)
		}
		names := map[string]string{}
		for _, p := range boot.Providers {
			names[p.ID] = p.Name
		}
		return names["custom"], names
	}

	// The test server lives on 127.0.0.1:<port>, so the custom slot is named
	// after that host instead of the generic "Custom API".
	name, names := customName()
	want := strings.TrimPrefix(srv.URL, "http://")
	if name != want {
		t.Fatalf("custom provider name = %q, want %q", name, want)
	}
	if names["openai"] != "OpenAI" || names["anthropic"] != "Anthropic" {
		t.Fatalf("built-in providers were renamed: openai=%q anthropic=%q", names["openai"], names["anthropic"])
	}

	for base, expect := range map[string]string{
		"https://api.reformboss.com/v1":   "reformboss",
		"https://api.tokenrouter.com/v1":  "tokenrouter",
		"https://gateway.example.org/v1/": "example",
	} {
		if err := h.b.opt.Cfg.Update(func(c *config.Config) {
			pc := c.Providers["custom"]
			pc.BaseURL = base
			c.Providers["custom"] = pc
		}); err != nil {
			t.Fatalf("config.Update: %v", err)
		}
		if got, _ := customName(); got != expect {
			t.Fatalf("custom provider name for %s = %q, want %q", base, got, expect)
		}
	}
}
