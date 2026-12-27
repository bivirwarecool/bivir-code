package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bivir.local/code/internal/projects"
)

// projectsList returns every project (never nil so the JSON is always []).
func (b *Backend) projectsList() []projects.Project {
	if b.projects == nil {
		return []projects.Project{}
	}
	return b.projects.List()
}

func (b *Backend) projectsExists(id string) bool {
	if b.projects == nil {
		return false
	}
	_, ok := b.projects.Get(id)
	return ok
}

// projectError turns store-level project errors into user-facing messages.
func projectError(err error, name string) error {
	switch {
	case errors.Is(err, projects.ErrEmptyName):
		return errors.New("название проекта не может быть пустым")
	case errors.Is(err, projects.ErrNameTooLong):
		return fmt.Errorf("название проекта длиннее %d символов", projects.MaxNameRunes)
	case errors.Is(err, projects.ErrDuplicateName):
		return fmt.Errorf("проект «%s» уже существует", name)
	case errors.Is(err, projects.ErrNotFound):
		return errors.New("проект не найден")
	}
	return err
}

// normalizeProjectPath validates a user-entered project folder. An empty
// string stays empty (caller decides the default).
func normalizeProjectPath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", nil
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("укажите полный путь к папке проекта")
	}
	return filepath.Clean(path), nil
}

// ensureProjectDir creates the folder when it is missing and verifies it is a
// directory afterwards.
func ensureProjectDir(path string) error {
	if st, err := os.Stat(path); err == nil {
		if !st.IsDir() {
			return fmt.Errorf("путь занят файлом, а не папкой: %s", path)
		}
		return nil
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		return fmt.Errorf("не удалось создать папку проекта: %v", err)
	}
	st, err := os.Stat(path)
	if err != nil || !st.IsDir() {
		return fmt.Errorf("не удалось создать папку проекта: %s", path)
	}
	return nil
}

func (b *Backend) rpcProjectsList() (any, error) {
	return map[string]any{"projects": b.projectsList()}, nil
}

func (b *Backend) rpcProjectsCreate(payload json.RawMessage) (any, error) {
	var in struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if b.projects == nil {
		return nil, errors.New("хранилище проектов недоступно")
	}
	name, err := projects.ValidateName(in.Name)
	if err != nil {
		return nil, projectError(err, name)
	}
	path, err := normalizeProjectPath(in.Path)
	if err != nil {
		return nil, err
	}
	if path == "" {
		// No folder chosen: the project uses the current workspace.
		path = strings.TrimSpace(b.currentWorkspace())
		if path == "" {
			path = b.root
		}
	}
	// Check the name before touching the file system so a duplicate name never
	// creates a stray folder.
	for _, p := range b.projects.List() {
		if strings.EqualFold(p.Name, name) {
			return nil, fmt.Errorf("проект «%s» уже существует", name)
		}
	}
	if err := ensureProjectDir(path); err != nil {
		return nil, err
	}
	p, err := b.projects.Create(name, path)
	if err != nil {
		return nil, projectError(err, name)
	}
	list := b.projectsList()
	b.push(map[string]any{"type": "projects", "projects": list})
	return map[string]any{"project": p, "projects": list}, nil
}

func (b *Backend) rpcProjectsUpdate(payload json.RawMessage) (any, error) {
	var in struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if b.projects == nil {
		return nil, errors.New("хранилище проектов недоступно")
	}
	cur, ok := b.projects.Get(strings.TrimSpace(in.ID))
	if !ok {
		return nil, errors.New("проект не найден")
	}
	name, err := projects.ValidateName(in.Name)
	if err != nil {
		return nil, projectError(err, name)
	}
	path, err := normalizeProjectPath(in.Path)
	if err != nil {
		return nil, err
	}
	// An empty folder field keeps the current folder.
	if path == "" {
		path = cur.Path
	} else if !samePathFold(path, cur.Path) {
		if err := ensureProjectDir(path); err != nil {
			return nil, err
		}
	}
	p, err := b.projects.Update(cur.ID, name, path)
	if err != nil {
		return nil, projectError(err, name)
	}
	list := b.projectsList()
	b.push(map[string]any{"type": "projects", "projects": list})
	return map[string]any{"project": p, "projects": list}, nil
}

// samePathFold compares two paths case-insensitively on Windows.
func samePathFold(a, b string) bool {
	if a == b {
		return true
	}
	if a == "" || b == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func (b *Backend) rpcProjectsDelete(payload json.RawMessage) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if b.projects == nil {
		return nil, errors.New("хранилище проектов недоступно")
	}
	id := strings.TrimSpace(in.ID)
	if _, ok := b.projects.Get(id); !ok {
		return nil, errors.New("проект не найден")
	}
	if err := b.projects.Delete(id); err != nil {
		if errors.Is(err, projects.ErrNotFound) {
			return nil, errors.New("проект не найден")
		}
		return nil, fmt.Errorf("не удалось удалить проект: %v", err)
	}
	// Chats are kept: they simply become ungrouped.
	if b.opt.Store != nil {
		for _, s := range b.opt.Store.List() {
			if s.ProjectID != id {
				continue
			}
			sess, err := b.opt.Store.Get(s.ID)
			if err != nil {
				continue
			}
			sess.ProjectID = ""
			_ = b.opt.Store.Save(sess)
		}
	}
	b.mu.Lock()
	if b.draftProject == id {
		b.draftProject = ""
	}
	cur := b.currentViewLocked()
	sessions := b.opt.Store.List()
	projList := b.projectsList()
	b.mu.Unlock()
	b.push(map[string]any{"type": "projects", "projects": projList})
	b.push(map[string]any{"type": "sessions", "sessions": sessions})
	return map[string]any{"current": cur, "sessions": sessions, "projects": projList}, nil
}

// rpcProjectsNewChat opens a fresh draft chat attached to a project: the chat
// inherits the project's folder (unless the user overrides it in the composer)
// and is grouped under the project once the first message is sent.
func (b *Backend) rpcProjectsNewChat(payload json.RawMessage) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if b.projects == nil {
		return nil, errors.New("хранилище проектов недоступно")
	}
	p, ok := b.projects.Get(strings.TrimSpace(in.ID))
	if !ok {
		return nil, errors.New("проект не найден")
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, errors.New("приложение закрывается")
	}
	b.unsubscribeLocked()
	b.currentID = ""
	b.resetDraftLocked()
	b.draftProject = p.ID
	if ws := strings.TrimSpace(p.Path); ws != "" {
		b.draftWorkspace = ws
	} else if strings.TrimSpace(b.root) != "" {
		b.draftWorkspace = b.root
	}
	cur := b.currentViewLocked()
	ws := b.currentWorkspaceLocked()
	resp := map[string]any{
		"current":    cur,
		"sessions":   b.opt.Store.List(),
		"projects":   b.projectsList(),
		"app":        b.appInfoLocked(),
		"skills":     b.skillsListFor(ws),
		"jailbreaks": b.jailbreaksListFor(ws),
	}
	b.mu.Unlock()
	b.updateTitle("")
	return resp, nil
}
