// Package jailbreaks stores reusable system-prompt presets ("jailbreaks").
//
// A jailbreak is a flat Markdown file with optional YAML-style frontmatter
// (name, description) followed by the instructions injected into the system
// prompt. Files live in <workspace>/.bivir/jailbreaks and <dataDir>/jailbreaks.
package jailbreaks

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"bivir.local/code/internal/skills"
)

// Jailbreak is one prompt preset discovered in a registry root.
type Jailbreak struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`       // workspace | personal
	SourceLabel string `json:"source_label"` // Workspace | Personal
	File        string `json:"file,omitempty"`
	Editable    bool   `json:"editable"`
	Body        string `json:"-"`
}

type root struct {
	dir    string
	source string
	label  string
}

// Registry holds the jailbreak search roots for one workspace.
type Registry struct {
	mu        sync.RWMutex
	workspace string
	dataDir   string
	roots     []root
}

// New builds a registry for a workspace and the bivir data directory.
func New(workspace, dataDir string) *Registry {
	r := &Registry{workspace: workspace, dataDir: dataDir}
	r.rebuildLocked()
	return r
}

func (r *Registry) rebuildLocked() {
	r.roots = nil
	if strings.TrimSpace(r.workspace) != "" {
		r.roots = append(r.roots, root{
			dir:    filepath.Join(r.workspace, ".bivir", "jailbreaks"),
			source: "workspace", label: "Workspace",
		})
	}
	if strings.TrimSpace(r.dataDir) != "" {
		r.roots = append(r.roots, root{
			dir:    filepath.Join(r.dataDir, "jailbreaks"),
			source: "personal", label: "Personal",
		})
	}
}

// ForWorkspace returns a new registry bound to another workspace folder while
// sharing this registry's data directory. The receiver is not modified.
func (r *Registry) ForWorkspace(workspace string) *Registry {
	r.mu.RLock()
	dataDir := r.dataDir
	r.mu.RUnlock()
	child := &Registry{workspace: workspace, dataDir: dataDir}
	child.rebuildLocked()
	return child
}

// SetWorkspace switches the registry to another workspace folder. Personal
// jailbreaks stay available; workspace entries are re-resolved.
func (r *Registry) SetWorkspace(workspace string) {
	r.mu.Lock()
	r.workspace = workspace
	r.rebuildLocked()
	r.mu.Unlock()
}

func (r *Registry) rootFor(scope string) (root, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, rt := range r.roots {
		if rt.source == scope {
			return rt, true
		}
	}
	return root{}, false
}

func validMarkdownFile(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") {
		return false
	}
	return strings.EqualFold(filepath.Ext(name), ".md")
}

func buildJailbreak(rt root, fileName, raw string) Jailbreak {
	stem := strings.TrimSuffix(fileName, filepath.Ext(fileName))
	name, desc, body := skills.ParseMarkdown(raw, stem)
	if name == "" {
		name = stem
	}
	id := skills.Slugify(stem)
	if id == "" {
		id = skills.Slugify(name)
	}
	return Jailbreak{
		ID: id, Name: name, Description: desc, Body: body,
		Source: rt.source, SourceLabel: rt.label,
		File: filepath.Join(rt.dir, fileName), Editable: true,
	}
}

func (r *Registry) scanAll() []Jailbreak {
	r.mu.RLock()
	roots := append([]root(nil), r.roots...)
	r.mu.RUnlock()
	seen := map[string]bool{}
	var out []Jailbreak
	for _, rt := range roots {
		entries, err := os.ReadDir(rt.dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !validMarkdownFile(e.Name()) {
				continue
			}
			file := filepath.Join(rt.dir, e.Name())
			raw, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			jb := buildJailbreak(rt, e.Name(), string(raw))
			if jb.ID == "" || seen[jb.ID] {
				continue
			}
			seen[jb.ID] = true
			out = append(out, jb)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a == b {
			return out[i].Source < out[j].Source
		}
		return a < b
	})
	return out
}

// List returns every discovered jailbreak.
func (r *Registry) List() []Jailbreak { return r.scanAll() }

// Get returns one jailbreak by id.
func (r *Registry) Get(id string) (Jailbreak, bool) {
	want := skills.Slugify(id)
	if want == "" {
		want = strings.TrimSpace(id)
	}
	for _, jb := range r.scanAll() {
		if jb.ID == want {
			return jb, true
		}
	}
	return Jailbreak{}, false
}

func singleLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func formatMarkdown(name, description, content string) string {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "name: %s\n", singleLine(name))
	fmt.Fprintf(&b, "description: %s\n", singleLine(description))
	b.WriteString("---\n\n")
	b.WriteString(strings.TrimSpace(content))
	b.WriteString("\n")
	return b.String()
}

func writeNewJailbreak(rt root, name, description, content string) (Jailbreak, error) {
	name = singleLine(name)
	id := skills.Slugify(name)
	if id == "" {
		return Jailbreak{}, errors.New("укажите название джейлбрейка (буквы или цифры)")
	}
	if err := os.MkdirAll(rt.dir, 0o755); err != nil {
		return Jailbreak{}, err
	}
	file := filepath.Join(rt.dir, id+".md")
	if _, err := os.Stat(file); err == nil {
		return Jailbreak{}, fmt.Errorf("джейлбрейк «%s» уже существует в %s", id, rt.label)
	}
	desc := singleLine(description)
	if desc == "" {
		desc = singleLine(skillsDerive(content))
	}
	if desc == "" {
		desc = "Custom jailbreak"
	}
	raw := formatMarkdown(name, desc, content)
	if err := os.WriteFile(file, []byte(raw), 0o644); err != nil {
		return Jailbreak{}, err
	}
	return buildJailbreak(rt, filepath.Base(file), raw), nil
}

// skillsDerive extracts a short description from content using ParseMarkdown.
func skillsDerive(content string) string {
	_, desc, _ := skills.ParseMarkdown(content, "")
	return desc
}

// Create writes a new jailbreak into the chosen scope ("workspace" or
// "personal") and returns it.
func (r *Registry) Create(name, description, content, scope string) (Jailbreak, error) {
	if strings.TrimSpace(name) == "" {
		return Jailbreak{}, errors.New("укажите название джейлбрейка")
	}
	if strings.TrimSpace(content) == "" {
		return Jailbreak{}, errors.New("добавьте инструкции для джейлбрейка")
	}
	rt, ok := r.rootFor(scope)
	if !ok {
		return Jailbreak{}, errors.New("неизвестное место сохранения")
	}
	return writeNewJailbreak(rt, name, description, content)
}

// Install saves externally fetched Markdown (for example from GitHub) as a
// flat <slug>.md file in the chosen scope.
func (r *Registry) Install(raw []byte, fallbackName, scope string) (Jailbreak, error) {
	if strings.TrimSpace(string(raw)) == "" {
		return Jailbreak{}, errors.New("файл джейлбрейка пуст")
	}
	rt, ok := r.rootFor(scope)
	if !ok {
		return Jailbreak{}, errors.New("неизвестное место сохранения")
	}
	name, desc, body := skills.ParseMarkdown(string(raw), fallbackName)
	if strings.TrimSpace(name) == "" {
		name = fallbackName
	}
	if strings.TrimSpace(body) == "" {
		return Jailbreak{}, errors.New("в файле нет инструкций джейлбрейка")
	}
	return writeNewJailbreak(rt, name, desc, body)
}

// Delete removes a jailbreak file from a registry root.
func (r *Registry) Delete(id string) error {
	jb, ok := r.Get(id)
	if !ok {
		return errors.New("джейлбрейк не найден")
	}
	if !jb.Editable {
		return errors.New("этот джейлбрейк нельзя удалить")
	}
	parent := filepath.Dir(jb.File)
	rel, err := filepath.Rel(parent, jb.File)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.ContainsAny(rel, `/\`) {
		return errors.New("не удалось удалить файл джейлбрейка")
	}
	if !validMarkdownFile(rel) {
		return errors.New("не удалось удалить файл джейлбрейка")
	}
	return os.Remove(jb.File)
}
