// Package store persists chat sessions as JSON files under the bivir data dir.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"bivir.local/code/internal/llm"
)

// ErrNotFound is returned when a session id does not exist.
var ErrNotFound = errors.New("session not found")

// Session is a full chat transcript plus its settings.
type Session struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	CreatedAt int64     `json:"created_at"`
	UpdatedAt int64     `json:"updated_at"`
	Provider  string    `json:"provider"`
	Model     string    `json:"model"`
	Workspace string    `json:"workspace"`
	ProjectID string    `json:"project_id,omitempty"`
	Skills    []string  `json:"skills,omitempty"`
	Messages  []llm.Msg `json:"messages"`
	Usage     llm.Usage `json:"usage"`
}

// Summary is the lightweight session row used by the sidebar.
type Summary struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
	Provider     string `json:"provider"`
	Model        string `json:"model"`
	Workspace    string `json:"workspace,omitempty"`
	ProjectID    string `json:"project_id,omitempty"`
	MessageCount int    `json:"message_count"`
}

// Store reads and writes session files.
type Store struct {
	mu  sync.RWMutex
	dir string
}

// New creates the session directory if needed.
func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Dir returns the directory that holds session files. Sibling data folders
// (attachments, skills, …) live in its parent.
func (s *Store) Dir() string { return s.dir }

var idRe = regexp.MustCompile(`^[a-z]{2,5}_[a-z0-9]{6,40}$`)

// ValidID guards against path traversal in session ids.
func ValidID(id string) bool { return idRe.MatchString(id) }

// NewID returns a random id such as "ses_9f2c1a7b3d4e".
func NewID(prefix string) string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return prefix + "_" + strings.ToLower(hex.EncodeToString([]byte(time.Now().Format("150405.000"))))
	}
	return prefix + "_" + hex.EncodeToString(b)
}

func (s *Store) path(id string) string { return filepath.Join(s.dir, id+".json") }

// Get loads one session from disk.
func (s *Store) Get(id string) (*Session, error) {
	if !ValidID(id) {
		return nil, ErrNotFound
	}
	s.mu.RLock()
	raw, err := os.ReadFile(s.path(id))
	s.mu.RUnlock()
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var sess Session
	if err := json.Unmarshal(raw, &sess); err != nil {
		return nil, err
	}
	if sess.Messages == nil {
		sess.Messages = []llm.Msg{}
	}
	return &sess, nil
}

// Save atomically writes a session (temp file + rename).
func (s *Store) Save(sess *Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.MarshalIndent(sess, "", " ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, "sess-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, s.path(sess.ID)); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

// Delete removes a session file.
func (s *Store) Delete(id string) error {
	if !ValidID(id) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(s.path(id))
	if os.IsNotExist(err) {
		return ErrNotFound
	}
	return err
}

// List returns all sessions, newest first.
func (s *Store) List() []Summary {
	s.mu.RLock()
	entries, err := os.ReadDir(s.dir)
	s.mu.RUnlock()
	out := []Summary{}
	if err != nil {
		return out
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if !ValidID(id) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.dir, name))
		if err != nil {
			continue
		}
		var sess Session
		if json.Unmarshal(raw, &sess) != nil {
			continue
		}
		out = append(out, Summary{
			ID: sess.ID, Title: sess.Title, CreatedAt: sess.CreatedAt, UpdatedAt: sess.UpdatedAt,
			Provider: sess.Provider, Model: sess.Model, Workspace: sess.Workspace, ProjectID: sess.ProjectID, MessageCount: len(sess.Messages),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}

// TitleFrom derives a short session title from the first user message.
func TitleFrom(text string) string {
	line := ""
	for _, l := range strings.Split(text, "\n") {
		if s := strings.TrimSpace(l); s != "" {
			line = s
			break
		}
	}
	// Drop common Markdown noise at the start.
	line = strings.TrimLeft(line, "#>*- `")
	var b strings.Builder
	for _, r := range line {
		if r == '\n' || r == '\t' {
			r = ' '
		}
		b.WriteRune(r)
	}
	line = strings.Join(strings.Fields(b.String()), " ")
	runes := []rune(line)
	if len(runes) > 56 {
		line = strings.TrimRight(string(runes[:56]), " ,;:-") + "…"
	}
	if strings.TrimFunc(line, unicode.IsSpace) == "" {
		line = "New session"
	}
	return line
}
