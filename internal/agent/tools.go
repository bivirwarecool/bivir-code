package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"bivir.local/code/internal/llm"
	"bivir.local/code/internal/skills"
)

// maxToolOutput caps what a single tool may return to the model.
const maxToolOutput = 32000

// Executor runs bivir's workspace tools on behalf of the agent.
type Executor struct {
	Root   string
	Skills *skills.Registry
	Client *http.Client
}

// NewExecutor creates a tool executor rooted at the workspace directory.
func NewExecutor(root string, reg *skills.Registry) *Executor {
	abs, err := filepath.Abs(root)
	if err == nil {
		root = abs
	}
	return &Executor{
		Root:   root,
		Skills: reg,
		Client: &http.Client{Timeout: 25 * time.Second},
	}
}

// ForRoot returns a copy of the executor rooted at another workspace folder.
// It shares the HTTP client with the receiver and never mutates it, so a
// running agent loop keeps its own root when other chats switch folders.
func (e *Executor) ForRoot(root string, reg *skills.Registry) *Executor {
	abs, err := filepath.Abs(root)
	if err == nil {
		root = abs
	}
	var client *http.Client
	if e != nil {
		client = e.Client
	}
	if client == nil {
		client = &http.Client{Timeout: 25 * time.Second}
	}
	return &Executor{Root: root, Skills: reg, Client: client}
}

var ignoredDirs = map[string]bool{
	".git": true, "node_modules": true, "dist": true, "build": true, "out": true, "target": true,
	".next": true, ".nuxt": true, "__pycache__": true, ".venv": true, "venv": true, ".idea": true,
	".cache": true, "coverage": true, ".turbo": true, "vendor": true, "obj": true,
	".pytest_cache": true, ".mypy_cache": true, ".gradle": true, ".parcel-cache": true, ".svelte-kit": true,
}

func schemaObj(props map[string]any, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func prop(typ, desc string) map[string]any {
	return map[string]any{"type": typ, "description": desc}
}

// Defs returns the tool definitions advertised to the model.
func (e *Executor) Defs() []llm.ToolDef {
	return []llm.ToolDef{
		{
			Name:        "read_file",
			Description: "Read a text file from the workspace. Returns content with line numbers. Use offset and limit to page through large files.",
			Parameters: schemaObj(map[string]any{
				"path":   prop("string", "File path, relative to the workspace root."),
				"offset": prop("integer", "1-based line number to start reading from (default 1)."),
				"limit":  prop("integer", "Maximum number of lines to return (default 400, max 2000)."),
			}, "path"),
		},
		{
			Name:        "write_file",
			Description: "Create a new file or overwrite an existing one with the given content. Parent folders are created automatically.",
			Parameters: schemaObj(map[string]any{
				"path":    prop("string", "File path, relative to the workspace root."),
				"content": prop("string", "Full content of the file."),
			}, "path", "content"),
		},
		{
			Name:        "edit_file",
			Description: "Replace an exact string in a file. Prefer this over write_file for targeted changes. old_string must match exactly once unless replace_all is true.",
			Parameters: schemaObj(map[string]any{
				"path":        prop("string", "File path, relative to the workspace root."),
				"old_string":  prop("string", "Exact text to replace, including indentation."),
				"new_string":  prop("string", "Replacement text."),
				"replace_all": prop("boolean", "Replace every occurrence instead of requiring a unique match."),
			}, "path", "old_string", "new_string"),
		},
		{
			Name:        "list_dir",
			Description: "List files and folders in a directory as an indented tree. Common dependency and build folders are skipped.",
			Parameters: schemaObj(map[string]any{
				"path":  prop("string", "Directory relative to the workspace root (default '.')."),
				"depth": prop("integer", "How many levels to show (default 2, max 5)."),
			}),
		},
		{
			Name:        "glob",
			Description: "Find files by glob pattern, for example '**/*.go' or 'src/**/*.tsx'. Returns matching paths sorted alphabetically.",
			Parameters: schemaObj(map[string]any{
				"pattern": prop("string", "Glob pattern. '**' matches any number of folders."),
				"path":    prop("string", "Folder to search in (default workspace root)."),
			}, "pattern"),
		},
		{
			Name:        "grep",
			Description: "Search file contents with a regular expression. Returns matching lines formatted as path:line: text.",
			Parameters: schemaObj(map[string]any{
				"pattern": prop("string", "Regular expression (or literal text when literal is true)."),
				"path":    prop("string", "File or folder to search (default workspace root)."),
				"include": prop("string", "Only search files whose name matches this glob, e.g. '*.ts'."),
				"literal": prop("boolean", "Treat pattern as plain text instead of a regular expression."),
			}, "pattern"),
		},
		{
			Name:        "bash",
			Description: "Run a shell command in the workspace root and return its output. On Windows the shell is PowerShell; elsewhere it is sh. Use it for builds, tests, git and other CLI tools.",
			Parameters: schemaObj(map[string]any{
				"command":    prop("string", "Shell command to run."),
				"timeout_ms": prop("integer", "Timeout in milliseconds (default 120000, max 600000)."),
			}, "command"),
		},
		{
			Name:        "web_fetch",
			Description: "Fetch a URL and return its content as plain text. HTML pages are converted to readable text.",
			Parameters: schemaObj(map[string]any{
				"url": prop("string", "Absolute http(s) URL to fetch."),
			}, "url"),
		},
		{
			Name:        "skill",
			Description: "Load the full instructions of an available skill by name. Call this before following a skill's workflow.",
			Parameters: schemaObj(map[string]any{
				"name": prop("string", "Skill id from the Available skills list."),
			}, "name"),
		},
	}
}

func strArg(args map[string]any, key string) string {
	if v, ok := args[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
		if v != nil {
			return fmt.Sprint(v)
		}
	}
	return ""
}

func intArg(args map[string]any, key string, def int) int {
	switch v := args[key].(type) {
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return int(n)
		}
		if f, err := v.Float64(); err == nil {
			return int(f)
		}
	case float64:
		return int(v)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return def
}

func boolArg(args map[string]any, key string) bool {
	switch v := args[key].(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "1", "yes":
			return true
		}
	}
	return false
}

// resolve turns a workspace-relative path into an absolute path, refusing to
// escape the workspace root.
func (e *Executor) resolve(p string) (abs, rel string, err error) {
	p = strings.TrimSpace(p)
	if p == "" {
		p = "."
	}
	if filepath.IsAbs(p) {
		abs = filepath.Clean(p)
	} else {
		abs = filepath.Join(e.Root, filepath.FromSlash(p))
	}
	r, rerr := filepath.Rel(e.Root, abs)
	if rerr != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || filepath.IsAbs(r) {
		return "", "", fmt.Errorf("path %q is outside the workspace", p)
	}
	rel = filepath.ToSlash(r)
	return abs, rel, nil
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func countLines(s string) int { return len(splitLines(s)) }

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	head := max * 2 / 3
	tail := max - head
	return string(r[:head]) + fmt.Sprintf("\n… [%d characters omitted] …\n", len(r)-max) + string(r[len(r)-tail:])
}

// Run executes a tool call. Output may be non-empty even when an error is
// returned (for example partial command output before a timeout).
func (e *Executor) Run(ctx context.Context, name, argsJSON string) (string, map[string]any, error) {
	args := map[string]any{}
	if s := strings.TrimSpace(argsJSON); s != "" {
		dec := json.NewDecoder(strings.NewReader(s))
		dec.UseNumber()
		if err := dec.Decode(&args); err != nil {
			return "", nil, fmt.Errorf("invalid JSON arguments: %v", err)
		}
	}
	switch name {
	case "read_file":
		return e.readFile(args)
	case "write_file":
		return e.writeFile(args)
	case "edit_file":
		return e.editFile(args)
	case "list_dir":
		return e.listDir(args)
	case "glob":
		return e.glob(args)
	case "grep":
		return e.grep(args)
	case "bash":
		return e.bash(ctx, args)
	case "web_fetch":
		return e.webFetch(ctx, args)
	case "skill":
		return e.skill(args)
	}
	return "", nil, fmt.Errorf("unknown tool %q", name)
}

func (e *Executor) readFile(args map[string]any) (string, map[string]any, error) {
	abs, rel, err := e.resolve(strArg(args, "path"))
	if err != nil {
		return "", nil, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil, fmt.Errorf("file not found: %s", rel)
		}
		return "", nil, err
	}
	if st.IsDir() {
		return "", nil, fmt.Errorf("%s is a directory; use list_dir instead", rel)
	}
	if st.Size() > 4<<20 {
		return "", nil, fmt.Errorf("%s is too large to read (%d bytes); use grep or bash to inspect it", rel, st.Size())
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", nil, err
	}
	if len(data) == 0 {
		return "(empty file)", map[string]any{"path": rel, "lines": 0}, nil
	}
	if bytes := data; len(bytes) > 4096 {
		for _, b := range bytes[:4096] {
			if b == 0 {
				return fmt.Sprintf("(binary file, %d bytes)", len(data)), map[string]any{"path": rel, "binary": true}, nil
			}
		}
	}
	lines := splitLines(string(data))
	total := len(lines)
	offset := intArg(args, "offset", 1)
	if offset < 1 {
		offset = 1
	}
	limit := intArg(args, "limit", 400)
	if limit <= 0 {
		limit = 400
	}
	if limit > 2000 {
		limit = 2000
	}
	if offset > total {
		return "", nil, fmt.Errorf("offset %d is beyond the end of %s (%d lines)", offset, rel, total)
	}
	start := offset - 1
	end := start + limit
	if end > total {
		end = total
	}
	w := len(strconv.Itoa(total))
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%d lines)\n", rel, total)
	for i := start; i < end; i++ {
		fmt.Fprintf(&b, "%*d| %s\n", w, i+1, lines[i])
	}
	if end < total {
		fmt.Fprintf(&b, "… lines %d-%d of %d shown; use offset=%d to read more", start+1, end, total, end+1)
	}
	return strings.TrimRight(b.String(), "\n"), map[string]any{"path": rel, "lines": total, "shown": end - start}, nil
}

func (e *Executor) writeFile(args map[string]any) (string, map[string]any, error) {
	if _, ok := args["content"]; !ok {
		return "", nil, errors.New("missing required argument: content")
	}
	abs, rel, err := e.resolve(strArg(args, "path"))
	if err != nil {
		return "", nil, err
	}
	content := strArg(args, "content")
	existed := false
	if st, serr := os.Stat(abs); serr == nil {
		if st.IsDir() {
			return "", nil, fmt.Errorf("%s is a directory", rel)
		}
		existed = true
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", nil, err
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		return "", nil, err
	}
	lines := countLines(content)
	verb := "Created"
	if existed {
		verb = "Overwrote"
	}
	meta := map[string]any{"path": rel, "created": !existed, "bytes": len(content), "lines": lines}
	diff, truncated := additionsDiff(content, 300)
	meta["diff"] = diff
	if truncated {
		meta["diff_truncated"] = true
	}
	return fmt.Sprintf("%s %s (%d bytes, %d lines)", verb, rel, len(content), lines), meta, nil
}

func additionsDiff(content string, maxLines int) ([]map[string]string, bool) {
	lines := splitLines(content)
	truncated := false
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		truncated = true
	}
	out := make([]map[string]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, map[string]string{"t": "+", "s": l})
	}
	return out, truncated
}

func simpleDiff(oldS, newS string, maxLines int) ([]map[string]string, bool) {
	a := splitLines(oldS)
	b := splitLines(newS)
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	var out []map[string]string
	for i := maxInt(0, pre-2); i < pre; i++ {
		out = append(out, map[string]string{"t": " ", "s": a[i]})
	}
	truncated := false
	emit := func(t, s string) {
		if len(out) >= maxLines {
			truncated = true
			return
		}
		out = append(out, map[string]string{"t": t, "s": s})
	}
	for i := pre; i < len(a)-suf; i++ {
		emit("-", a[i])
	}
	for i := pre; i < len(b)-suf; i++ {
		emit("+", b[i])
	}
	for i := len(a) - suf; i < len(a) && i < len(a)-suf+2; i++ {
		emit(" ", a[i])
	}
	return out, truncated
}

func (e *Executor) editFile(args map[string]any) (string, map[string]any, error) {
	abs, rel, err := e.resolve(strArg(args, "path"))
	if err != nil {
		return "", nil, err
	}
	oldS := strArg(args, "old_string")
	newS := strArg(args, "new_string")
	replaceAll := boolArg(args, "replace_all")
	if oldS == "" {
		return "", nil, errors.New("old_string must not be empty; use write_file to create or replace a whole file")
	}
	info, serr := os.Stat(abs)
	if serr != nil {
		if os.IsNotExist(serr) {
			return "", nil, fmt.Errorf("file not found: %s", rel)
		}
		return "", nil, serr
	}
	if info.IsDir() {
		return "", nil, fmt.Errorf("%s is a directory", rel)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", nil, err
	}
	raw := string(data)
	crlf := strings.Contains(raw, "\r\n")
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	oldNorm := strings.ReplaceAll(oldS, "\r\n", "\n")
	newNorm := strings.ReplaceAll(newS, "\r\n", "\n")
	count := strings.Count(norm, oldNorm)
	if count == 0 {
		return "", nil, fmt.Errorf("old_string was not found in %s. Read the file again and copy the exact text, including whitespace", rel)
	}
	if count > 1 && !replaceAll {
		return "", nil, fmt.Errorf("old_string matches %d times in %s. Add more surrounding context to make it unique, or set replace_all to true", count, rel)
	}
	n := 1
	if replaceAll {
		n = count
	}
	updated := strings.Replace(norm, oldNorm, newNorm, n)
	if crlf {
		updated = strings.ReplaceAll(updated, "\n", "\r\n")
	}
	if updated == raw {
		return fmt.Sprintf("No changes in %s: the replacement is identical to the original text.", rel), map[string]any{"path": rel, "unchanged": true}, nil
	}
	if err := os.WriteFile(abs, []byte(updated), 0o644); err != nil {
		return "", nil, err
	}
	diff, truncated := simpleDiff(oldNorm, newNorm, 400)
	meta := map[string]any{
		"path": rel, "diff": diff,
		"added": countLines(newNorm), "removed": countLines(oldNorm), "replaced": n,
	}
	if truncated {
		meta["diff_truncated"] = true
	}
	return fmt.Sprintf("Edited %s: replaced %d occurrence(s) (+%d -%d lines)", rel, n, countLines(newNorm), countLines(oldNorm)), meta, nil
}

func (e *Executor) listDir(args map[string]any) (string, map[string]any, error) {
	abs, rel, err := e.resolve(strArg(args, "path"))
	if err != nil {
		return "", nil, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil, fmt.Errorf("directory not found: %s", rel)
		}
		return "", nil, err
	}
	if !st.IsDir() {
		return "", nil, fmt.Errorf("%s is a file; use read_file instead", rel)
	}
	depth := intArg(args, "depth", 2)
	if depth < 1 {
		depth = 1
	}
	if depth > 5 {
		depth = 5
	}
	const maxEntries = 400
	var lines []string
	truncated := false
	var walk func(dir, prefix string, level int)
	walk = func(dir, prefix string, level int) {
		entries, rerr := os.ReadDir(dir)
		if rerr != nil {
			return
		}
		sort.Slice(entries, func(i, j int) bool {
			di, dj := entries[i].IsDir(), entries[j].IsDir()
			if di != dj {
				return di
			}
			return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
		})
		for _, ent := range entries {
			if len(lines) >= maxEntries {
				truncated = true
				return
			}
			name := ent.Name()
			if ent.IsDir() {
				if ignoredDirs[name] {
					continue
				}
				lines = append(lines, prefix+name+"/")
				if level < depth {
					walk(filepath.Join(dir, name), prefix+"  ", level+1)
				}
			} else {
				lines = append(lines, prefix+name)
			}
		}
	}
	walk(abs, "", 1)
	if len(lines) == 0 {
		return "(empty directory)", map[string]any{"path": rel, "entries": 0}, nil
	}
	out := strings.Join(lines, "\n")
	if truncated {
		out += fmt.Sprintf("\n… listing truncated at %d entries", maxEntries)
	}
	return out, map[string]any{"path": rel, "entries": len(lines)}, nil
}

func matchSegments(pat, name []string, fold bool) bool {
	if len(pat) == 0 {
		return len(name) == 0
	}
	if pat[0] == "**" {
		for i := 0; i <= len(name); i++ {
			if matchSegments(pat[1:], name[i:], fold) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 {
		return false
	}
	p, n := pat[0], name[0]
	if fold {
		p, n = strings.ToLower(p), strings.ToLower(n)
	}
	ok, err := filepath.Match(p, n)
	if err != nil || !ok {
		return false
	}
	return matchSegments(pat[1:], name[1:], fold)
}

func globMatch(pattern, relPath string) bool {
	pattern = strings.ReplaceAll(strings.TrimSpace(pattern), "\\", "/")
	pattern = strings.TrimPrefix(pattern, "./")
	pattern = strings.TrimPrefix(pattern, "/")
	if pattern == "" {
		return false
	}
	if !strings.Contains(pattern, "/") {
		pattern = "**/" + pattern
	}
	patSegs := strings.Split(pattern, "/")
	nameSegs := strings.Split(strings.TrimPrefix(relPath, "./"), "/")
	return matchSegments(patSegs, nameSegs, runtime.GOOS == "windows")
}

func (e *Executor) glob(args map[string]any) (string, map[string]any, error) {
	pattern := strings.TrimSpace(strArg(args, "pattern"))
	if pattern == "" {
		return "", nil, errors.New("pattern is required")
	}
	base, baseRel, err := e.resolve(strArg(args, "path"))
	if err != nil {
		return "", nil, err
	}
	if st, serr := os.Stat(base); serr != nil || !st.IsDir() {
		return "", nil, fmt.Errorf("base folder not found: %s", baseRel)
	}
	const maxResults = 200
	var results []string
	truncated := false
	_ = filepath.WalkDir(base, func(path string, d os.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if d.IsDir() {
			if path != base && ignoredDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(base, path)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if globMatch(pattern, rel) {
			full, _ := filepath.Rel(e.Root, path)
			results = append(results, filepath.ToSlash(full))
			if len(results) >= maxResults {
				truncated = true
				return filepath.SkipAll
			}
		}
		return nil
	})
	sort.Strings(results)
	if len(results) == 0 {
		return fmt.Sprintf("No files match %q in %s", pattern, baseRel), map[string]any{"count": 0}, nil
	}
	out := strings.Join(results, "\n")
	if truncated {
		out += fmt.Sprintf("\n… showing the first %d matches; narrow the pattern", maxResults)
	}
	return out, map[string]any{"count": len(results)}, nil
}

func (e *Executor) grep(args map[string]any) (string, map[string]any, error) {
	pattern := strArg(args, "pattern")
	if pattern == "" {
		return "", nil, errors.New("pattern is required")
	}
	include := strings.TrimSpace(strArg(args, "include"))
	var re *regexp.Regexp
	var err error
	if boolArg(args, "literal") {
		re, err = regexp.Compile(regexp.QuoteMeta(pattern))
	} else {
		re, err = regexp.Compile(pattern)
	}
	if err != nil {
		return "", nil, fmt.Errorf("invalid regular expression: %v", err)
	}
	base, baseRel, err := e.resolve(strArg(args, "path"))
	if err != nil {
		return "", nil, err
	}
	st, serr := os.Stat(base)
	if serr != nil {
		if os.IsNotExist(serr) {
			return "", nil, fmt.Errorf("path not found: %s", baseRel)
		}
		return "", nil, serr
	}

	const maxMatches = 120
	var out []string
	matches, files := 0, 0
	truncated := false

	searchFile := func(path string) {
		info, ierr := os.Stat(path)
		if ierr != nil || info.Size() > 2<<20 {
			return
		}
		if include != "" {
			baseName := filepath.Base(path)
			ok, _ := filepath.Match(include, baseName)
			if !ok && !strings.Contains(strings.ToLower(baseName), strings.ToLower(include)) {
				return
			}
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return
		}
		head := data
		if len(head) > 4096 {
			head = head[:4096]
		}
		for _, b := range head {
			if b == 0 {
				return
			}
		}
		rel, rerr := filepath.Rel(e.Root, path)
		if rerr != nil {
			return
		}
		rel = filepath.ToSlash(rel)
		found := false
		for i, line := range strings.Split(string(data), "\n") {
			line = strings.TrimRight(line, "\r")
			if !re.MatchString(line) {
				continue
			}
			found = true
			matches++
			text := strings.TrimSpace(line)
			if len([]rune(text)) > 300 {
				text = string([]rune(text)[:300]) + "…"
			}
			out = append(out, fmt.Sprintf("%s:%d: %s", rel, i+1, text))
			if matches >= maxMatches {
				truncated = true
				return
			}
		}
		if found {
			files++
		}
	}

	if !st.IsDir() {
		searchFile(base)
	} else {
		_ = filepath.WalkDir(base, func(path string, d os.DirEntry, werr error) error {
			if werr != nil {
				return nil
			}
			if d.IsDir() {
				if path != base && ignoredDirs[d.Name()] {
					return filepath.SkipDir
				}
				return nil
			}
			searchFile(path)
			if truncated {
				return filepath.SkipAll
			}
			return nil
		})
	}
	if len(out) == 0 {
		return fmt.Sprintf("No matches for %q in %s", pattern, baseRel), map[string]any{"matches": 0}, nil
	}
	text := strings.Join(out, "\n")
	if truncated {
		text += fmt.Sprintf("\n… stopped after %d matches; narrow the search", maxMatches)
	}
	return text, map[string]any{"matches": matches, "files": files}, nil
}

func (e *Executor) bash(ctx context.Context, args map[string]any) (string, map[string]any, error) {
	command := strings.TrimSpace(strArg(args, "command"))
	if command == "" {
		return "", nil, errors.New("command is required")
	}
	timeoutMs := intArg(args, "timeout_ms", 120000)
	if timeoutMs < 1000 {
		timeoutMs = 1000
	}
	if timeoutMs > 600000 {
		timeoutMs = 600000
	}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(cctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", command)
	} else {
		cmd = exec.CommandContext(cctx, "sh", "-c", command)
	}
	configureShellCmd(cmd)
	cmd.Dir = e.Root
	cmd.Env = append(os.Environ(),
		"BIVIR=1", "NO_COLOR=1", "TERM=dumb", "GIT_PAGER=cat", "PAGER=cat", "CI=1",
	)
	var buf limitedBuffer
	buf.limit = 2 << 20
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	cmd.WaitDelay = 2 * time.Second
	cmd.Cancel = func() error {
		killTree(cmd)
		return nil
	}
	start := time.Now()
	runErr := cmd.Run()
	dur := time.Since(start).Milliseconds()
	out := truncateRunes(strings.TrimRight(buf.String(), "\r\n"), maxToolOutput)
	meta := map[string]any{"duration_ms": dur}

	if cctx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
		meta["exit_code"] = -1
		meta["timed_out"] = true
		if out == "" {
			out = "(no output)"
		}
		return out, meta, fmt.Errorf("command timed out after %s", time.Duration(timeoutMs)*time.Millisecond)
	}
	if ctx.Err() != nil {
		meta["exit_code"] = -1
		meta["cancelled"] = true
		return out, meta, ctx.Err()
	}
	exitCode := 0
	if runErr != nil {
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			exitCode = ee.ExitCode()
		} else {
			meta["exit_code"] = -1
			meta["error"] = true
			return out, meta, fmt.Errorf("failed to run command: %v", runErr)
		}
	}
	meta["exit_code"] = exitCode
	if out == "" {
		out = "(no output)"
	}
	if exitCode != 0 {
		return fmt.Sprintf("%s\n\n[exit code %d]", out, exitCode), meta, nil
	}
	return out, meta, nil
}

// limitedBuffer keeps at most limit bytes so runaway commands cannot exhaust memory.
type limitedBuffer struct {
	buf   []byte
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(b.buf) < b.limit {
		room := b.limit - len(b.buf)
		if len(p) > room {
			b.buf = append(b.buf, p[:room]...)
		} else {
			b.buf = append(b.buf, p...)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return string(b.buf) }

var (
	reHTMLDanger  = regexp.MustCompile(`(?is)<(?:script|style|noscript|svg|template|head)[^>]*>.*?</(?:script|style|noscript|svg|template|head)\s*>`)
	reHTMLComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	reHTMLBlock   = regexp.MustCompile(`(?i)</?(p|div|br|li|ul|ol|h[1-6]|tr|table|section|article|header|footer|nav|main|aside|pre|blockquote|hr|dd|dt|figcaption|figure)[^>]*>`)
	reHTMLCell    = regexp.MustCompile(`(?i)</?(td|th)[^>]*>`)
	reHTMLTag     = regexp.MustCompile(`(?s)<[^>]+>`)
	reSpaces      = regexp.MustCompile(`[ \t\f\v]+`)
	reManyNL      = regexp.MustCompile(`\n{3,}`)
)

func htmlToText(doc string) string {
	doc = reHTMLComment.ReplaceAllString(doc, " ")
	doc = reHTMLDanger.ReplaceAllString(doc, " ")
	doc = reHTMLBlock.ReplaceAllString(doc, "\n")
	doc = reHTMLCell.ReplaceAllString(doc, "  ")
	doc = reHTMLTag.ReplaceAllString(doc, " ")
	doc = html.UnescapeString(doc)
	doc = strings.ReplaceAll(doc, "\u00a0", " ")
	var lines []string
	for _, l := range strings.Split(doc, "\n") {
		l = strings.TrimSpace(reSpaces.ReplaceAllString(l, " "))
		lines = append(lines, l)
	}
	doc = reManyNL.ReplaceAllString(strings.Join(lines, "\n"), "\n\n")
	return strings.TrimSpace(doc)
}

func (e *Executor) webFetch(ctx context.Context, args map[string]any) (string, map[string]any, error) {
	raw := strings.TrimSpace(strArg(args, "url"))
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", nil, fmt.Errorf("invalid URL %q: only absolute http(s) URLs are supported", raw)
	}
	fctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(fctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; bivir-code/0.1; +local)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain,application/json;q=0.9,*/*;q=0.8")
	resp, err := e.Client.Do(req)
	if err != nil {
		if fctx.Err() != nil {
			return "", nil, errors.New("request timed out")
		}
		return "", nil, fmt.Errorf("request failed: %v", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", nil, fmt.Errorf("failed to read response: %v", err)
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	meta := map[string]any{"url": u.String(), "status": resp.StatusCode, "content_type": ct}
	if resp.StatusCode >= 400 {
		return "", meta, fmt.Errorf("HTTP %d %s from %s", resp.StatusCode, http.StatusText(resp.StatusCode), u.String())
	}
	text := string(data)
	if strings.Contains(ct, "html") || (ct == "" && strings.Contains(strings.ToLower(text[:minInt(len(text), 512)]), "<html")) {
		text = htmlToText(text)
	} else if strings.Contains(ct, "json") || strings.Contains(ct, "xml") {
		text = strings.TrimSpace(text)
	}
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "�")
	}
	omitted := false
	if r := []rune(text); len(r) > 20000 {
		text = string(r[:20000]) + "\n… [content truncated]"
		omitted = true
	}
	meta["truncated"] = omitted
	if text == "" {
		text = "(empty response)"
	}
	return text, meta, nil
}

func (e *Executor) skill(args map[string]any) (string, map[string]any, error) {
	name := strings.TrimSpace(strArg(args, "name"))
	if name == "" {
		return "", nil, errors.New("skill name is required")
	}
	if e.Skills == nil {
		return "", nil, errors.New("skills are not available")
	}
	sk, ok := e.Skills.Get(skills.Slugify(name))
	if !ok {
		// Try a case-insensitive name match as a convenience.
		for _, cand := range e.Skills.List() {
			if strings.EqualFold(cand.Name, name) || strings.EqualFold(cand.ID, name) {
				sk, ok = cand, true
				break
			}
		}
	}
	if !ok {
		var names []string
		for _, cand := range e.Skills.List() {
			names = append(names, cand.ID)
		}
		return "", nil, fmt.Errorf("skill %q not found. Available skills: %s", name, strings.Join(names, ", "))
	}
	return sk.PromptBlock(), map[string]any{"skill": sk.ID}, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
