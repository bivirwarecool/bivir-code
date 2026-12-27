// Package skills discovers and manages SKILL.md instruction bundles.
//
// A skill is a directory containing a SKILL.md file with YAML-style
// frontmatter (name, description) followed by Markdown instructions. Skills
// are compatible with the Agent Skills layout used by other coding agents.
package skills

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Skill is a discovered instruction bundle.
type Skill struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Source      string   `json:"source"`
	SourceLabel string   `json:"source_label"`
	Dir         string   `json:"-"`
	File        string   `json:"-"`
	Editable    bool     `json:"editable"`
	Body        string   `json:"-"`
	Files       []string `json:"files,omitempty"`
}

type root struct {
	dir      string
	source   string
	label    string
	editable bool
}

// Registry holds the skill search roots for one workspace.
type Registry struct {
	mu        sync.RWMutex
	workspace string
	dataDir   string
	home      string
	roots     []root
}

// New builds a registry for a workspace and the bivir data directory.
func New(workspace, dataDir string) *Registry {
	home, _ := os.UserHomeDir()
	r := &Registry{workspace: workspace, dataDir: dataDir, home: home}
	r.rebuildLocked()
	return r
}

func (r *Registry) rebuildLocked() {
	r.roots = nil
	add := func(dir, source, label string, editable bool) {
		if dir == "" {
			return
		}
		r.roots = append(r.roots, root{dir: dir, source: source, label: label, editable: editable})
	}
	add(filepath.Join(r.workspace, ".bivir", "skills"), "workspace", "Workspace", true)
	add(filepath.Join(r.workspace, ".agents", "skills"), "workspace-agents", "Workspace agents", false)
	add(filepath.Join(r.dataDir, "skills"), "personal", "Personal", true)
	if r.home != "" {
		add(filepath.Join(r.home, ".agents", "skills"), "agents", "Agents", false)
		add(filepath.Join(r.home, ".claude", "skills"), "claude", "Claude", false)
	}
}

// ForWorkspace returns a new registry bound to another workspace folder while
// sharing this registry's data directory and user-level roots. The receiver is
// not modified, so concurrent runs in different workspaces stay independent.
func (r *Registry) ForWorkspace(workspace string) *Registry {
	r.mu.RLock()
	dataDir, home := r.dataDir, r.home
	r.mu.RUnlock()
	child := &Registry{workspace: workspace, dataDir: dataDir, home: home}
	child.rebuildLocked()
	return child
}

// SetWorkspace switches the registry to another workspace folder. Personal and
// user-level skill roots stay the same; workspace roots are re-resolved.
func (r *Registry) SetWorkspace(workspace string) {
	r.mu.Lock()
	r.workspace = workspace
	r.rebuildLocked()
	r.mu.Unlock()
}

// Slugify turns a human name into a URL- and folder-safe id.
func Slugify(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.TrimSpace(strings.ToLower(name)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case r == '_' || r == '.':
			b.WriteRune(r)
			lastDash = false
		default:
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-.")
}

func unquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 {
		if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
			return v[1 : len(v)-1]
		}
	}
	return v
}

// splitFrontmatter parses a small YAML subset: scalar keys and folded/literal
// block values.
func splitFrontmatter(raw string) (map[string]string, string) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	meta := map[string]string{}
	if !strings.HasPrefix(raw, "---\n") {
		return meta, raw
	}
	rest := raw[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return meta, raw
	}
	head := rest[:end]
	body := rest[end+4:]
	body = strings.TrimPrefix(body, "\n")
	if strings.HasPrefix(body, "\n") {
		body = body[1:]
	}

	lines := strings.Split(head, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		colon := strings.Index(line, ":")
		if colon < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colon]))
		val := strings.TrimSpace(line[colon+1:])
		if val == ">" || val == "|" || val == ">-" || val == "|-" {
			literal := val == "|" || val == "|-"
			var parts []string
			for i+1 < len(lines) {
				next := lines[i+1]
				if strings.TrimSpace(next) == "" {
					parts = append(parts, "")
					i++
					continue
				}
				if next[0] != ' ' && next[0] != '\t' {
					break
				}
				parts = append(parts, strings.TrimSpace(next))
				i++
			}
			if literal {
				meta[key] = strings.TrimSpace(strings.Join(parts, "\n"))
			} else {
				meta[key] = strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
			}
			continue
		}
		meta[key] = unquote(val)
	}
	return meta, strings.TrimSpace(body)
}

func deriveDescription(body string) string {
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "```") || strings.HasPrefix(t, "---") {
			continue
		}
		t = strings.TrimLeft(t, ">*- ")
		runes := []rune(t)
		if len(runes) > 180 {
			t = string(runes[:177]) + "…"
		}
		return t
	}
	return ""
}

func deriveName(body, dirName string) string {
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "# ") {
			return strings.TrimSpace(strings.TrimPrefix(t, "# "))
		}
	}
	return dirName
}

func buildSkill(rt root, dirName, file, raw string) Skill {
	meta, body := splitFrontmatter(raw)
	name := meta["name"]
	if name == "" {
		name = deriveName(body, dirName)
	}
	desc := meta["description"]
	if desc == "" {
		desc = deriveDescription(body)
	}
	id := Slugify(name)
	if id == "" {
		id = Slugify(dirName)
	}
	return Skill{
		ID: id, Name: name, Description: desc,
		Source: rt.source, SourceLabel: rt.label,
		Dir: filepath.Dir(file), File: file, Editable: rt.editable, Body: body,
	}
}

func (r *Registry) scanAll() []Skill {
	r.mu.RLock()
	roots := append([]root(nil), r.roots...)
	r.mu.RUnlock()
	seen := map[string]bool{}
	var out []Skill
	for _, rt := range roots {
		entries, err := os.ReadDir(rt.dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			file := filepath.Join(rt.dir, e.Name(), "SKILL.md")
			raw, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			sk := buildSkill(rt, e.Name(), file, string(raw))
			if sk.ID == "" || seen[sk.ID] {
				continue
			}
			seen[sk.ID] = true
			sk.Files = listFiles(sk.Dir)
			out = append(out, sk)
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

func listFiles(dir string) []string {
	var files []string
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(dir, path)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == "SKILL.md" {
			return nil
		}
		files = append(files, rel)
		if len(files) >= 80 {
			return filepath.SkipAll
		}
		return nil
	})
	sort.Strings(files)
	return files
}

// List returns every discovered skill, highest-priority sources first.
func (r *Registry) List() []Skill { return r.scanAll() }

// Get returns one skill by id.
func (r *Registry) Get(id string) (Skill, bool) {
	for _, sk := range r.scanAll() {
		if sk.ID == id {
			return sk, true
		}
	}
	return Skill{}, false
}

// PromptBlock renders a skill for the `skill` tool result.
func (sk Skill) PromptBlock() string {
	var b strings.Builder
	fmt.Fprintf(&b, "<skill id=%q name=%q>\n", sk.ID, sk.Name)
	fmt.Fprintf(&b, "Base directory: %s\n\n", sk.Dir)
	b.WriteString(sk.Body)
	b.WriteString("\n")
	if len(sk.Files) > 0 {
		b.WriteString("\nBundled files (paths relative to the base directory; open them with read_file):\n")
		limit := len(sk.Files)
		if limit > 40 {
			limit = 40
		}
		for _, f := range sk.Files[:limit] {
			fmt.Fprintf(&b, "- %s\n", f)
		}
		if len(sk.Files) > limit {
			fmt.Fprintf(&b, "… and %d more\n", len(sk.Files)-limit)
		}
	}
	b.WriteString("</skill>")
	return b.String()
}

// ParseMarkdown extracts the display name, description and body from SKILL.md
// content. fallbackName is used when the file has neither frontmatter name nor
// a Markdown heading.
func ParseMarkdown(raw, fallbackName string) (name, description, body string) {
	meta, body := splitFrontmatter(raw)
	name = strings.TrimSpace(meta["name"])
	if name == "" {
		name = deriveName(body, fallbackName)
	}
	description = strings.TrimSpace(meta["description"])
	if description == "" {
		description = deriveDescription(body)
	}
	return name, description, body
}

// Install writes a downloaded skill bundle (slash-separated relative paths to
// bytes; must contain SKILL.md) into the workspace or personal skills root.
func (r *Registry) Install(files map[string][]byte, fallbackName, scope string) (Skill, error) {
	rawSkill, ok := files["SKILL.md"]
	if !ok || strings.TrimSpace(string(rawSkill)) == "" {
		return Skill{}, errors.New("SKILL.md is required")
	}
	var rt *root
	r.mu.RLock()
	for i := range r.roots {
		if r.roots[i].source == scope && r.roots[i].editable {
			copy := r.roots[i]
			rt = &copy
			break
		}
	}
	r.mu.RUnlock()
	if rt == nil {
		return Skill{}, fmt.Errorf("unknown scope %q", scope)
	}
	name, _, _ := ParseMarkdown(string(rawSkill), fallbackName)
	id := Slugify(name)
	if id == "" {
		id = Slugify(fallbackName)
	}
	if id == "" {
		return Skill{}, errors.New("cannot derive a skill id")
	}
	dir := filepath.Join(rt.dir, id)
	if _, err := os.Stat(dir); err == nil {
		return Skill{}, fmt.Errorf("a skill named %q already exists in %s", id, rt.label)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Skill{}, err
	}
	for rel, data := range files {
		if err := writeBundleFile(dir, rel, data); err != nil {
			_ = os.RemoveAll(dir)
			return Skill{}, err
		}
	}
	file := filepath.Join(dir, "SKILL.md")
	sk := buildSkill(*rt, id, file, string(rawSkill))
	sk.Files = listFiles(sk.Dir)
	return sk, nil
}

func writeBundleFile(rootDir, rel string, data []byte) error {
	rel = strings.ReplaceAll(rel, "\\", "/")
	clean := path.Clean(rel)
	if clean == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") ||
		strings.HasPrefix(clean, "/") || strings.Contains(clean, ":") || strings.ContainsRune(clean, 0) {
		return fmt.Errorf("unsafe path %q", rel)
	}
	dest := filepath.Join(rootDir, filepath.FromSlash(clean))
	check, err := filepath.Rel(rootDir, dest)
	if err != nil || check == ".." || strings.HasPrefix(check, ".."+string(filepath.Separator)) || filepath.IsAbs(check) {
		return fmt.Errorf("unsafe path %q", rel)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0o644)
}

// Create writes a new SKILL.md into the chosen scope ("workspace" or
// "personal") and returns the resulting skill.
func (r *Registry) Create(name, description, content, scope string) (Skill, error) {
	urlID := Slugify(name)
	if urlID == "" {
		return Skill{}, errors.New("skill name is required (letters or digits)")
	}
	var rt *root
	r.mu.RLock()
	for i := range r.roots {
		if r.roots[i].source == scope {
			copy := r.roots[i]
			rt = &copy
			break
		}
	}
	r.mu.RUnlock()
	if rt == nil {
		return Skill{}, fmt.Errorf("unknown scope %q", scope)
	}
	dir := filepath.Join(rt.dir, urlID)
	if _, err := os.Stat(dir); err == nil {
		return Skill{}, fmt.Errorf("a skill named %q already exists in %s", urlID, rt.label)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Skill{}, err
	}
	desc := strings.Join(strings.Fields(description), " ")
	if desc == "" {
		desc = deriveDescription(content)
	}
	if desc == "" {
		desc = "Custom skill"
	}
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "name: %s\n", urlID)
	fmt.Fprintf(&b, "description: %s\n", desc)
	b.WriteString("---\n\n")
	b.WriteString(strings.TrimSpace(content))
	b.WriteString("\n")
	file := filepath.Join(dir, "SKILL.md")
	if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
		return Skill{}, err
	}
	sk := buildSkill(*rt, urlID, file, b.String())
	sk.Files = listFiles(sk.Dir)
	return sk, nil
}

// Delete removes a user-created skill directory.
func (r *Registry) Delete(id string) error {
	sk, ok := r.Get(id)
	if !ok {
		return errors.New("skill not found")
	}
	if !sk.Editable {
		return errors.New("this skill is read-only; only skills in .bivir/skills can be removed here")
	}
	parent := filepath.Dir(sk.Dir)
	rel, err := filepath.Rel(parent, sk.Dir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.ContainsAny(rel, `/\`) {
		return errors.New("refusing to delete an unexpected path")
	}
	return os.RemoveAll(sk.Dir)
}
