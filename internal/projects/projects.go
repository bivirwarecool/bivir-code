// Package projects persists the user's projects: named workspaces that group
// chats working in the same folder. Projects live in <data dir>/projects.json.
package projects

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
)

var (
	// ErrNotFound is returned when a project id does not exist.
	ErrNotFound = errors.New("project not found")
	// ErrEmptyName is returned when the project name is blank.
	ErrEmptyName = errors.New("project name is empty")
	// ErrNameTooLong is returned when the project name exceeds 60 characters.
	ErrNameTooLong = errors.New("project name is too long")
	// ErrDuplicateName is returned when another project already uses the name.
	ErrDuplicateName = errors.New("project name already exists")
)

// MaxNameRunes bounds a project name.
const MaxNameRunes = 60

// Project is one named workspace.
type Project struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// Store is a concurrency-safe project list backed by a JSON file.
type Store struct {
	mu   sync.RWMutex
	path string
	list []Project
}

// New loads (or initializes) the project store in dataDir.
func New(dataDir string) (*Store, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("projects: data dir is empty")
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{path: filepath.Join(dataDir, "projects.json")}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return s, nil
	}
	var list []Project
	if err := json.Unmarshal(raw, &list); err != nil {
		// A broken file must not brick the app: keep a copy for recovery and
		// start with an empty list.
		_ = os.WriteFile(s.path+".broken", raw, 0o600)
		return s, nil
	}
	clean := make([]Project, 0, len(list))
	seen := map[string]bool{}
	for _, p := range list {
		p.Name = NormalizeName(p.Name)
		p.Path = strings.TrimSpace(p.Path)
		if p.ID == "" || p.Name == "" || seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		clean = append(clean, p)
	}
	s.list = clean
	return s, nil
}

// Path returns the projects.json path.
func (s *Store) Path() string { return s.path }

// NewID returns a random project id such as "prj_9f2c1a7b3d4e".
func NewID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "prj_" + strings.ToLower(hex.EncodeToString([]byte(time.Now().Format("150405.000"))))
	}
	return "prj_" + hex.EncodeToString(b)
}

// NormalizeName trims the name and collapses inner whitespace.
func NormalizeName(name string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(name)), " ")
}

// ValidateName normalizes and validates a project name.
func ValidateName(name string) (string, error) {
	n := NormalizeName(name)
	if n == "" {
		return "", ErrEmptyName
	}
	for _, r := range n {
		if unicode.IsControl(r) {
			return "", ErrEmptyName
		}
	}
	if len([]rune(n)) > MaxNameRunes {
		return "", ErrNameTooLong
	}
	return n, nil
}

// List returns a copy of all projects, oldest first.
func (s *Store) List() []Project {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Project, len(s.list))
	copy(out, s.list)
	return out
}

// Get returns one project by id.
func (s *Store) Get(id string) (Project, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.list {
		if p.ID == id {
			return p, true
		}
	}
	return Project{}, false
}

// Create adds a new project. path may be empty (a project can be created
// without a folder and get one later); the caller is responsible for creating
// the folder on disk.
func (s *Store) Create(name, path string) (Project, error) {
	n, err := ValidateName(name)
	if err != nil {
		return Project{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.list {
		if strings.EqualFold(p.Name, n) {
			return Project{}, ErrDuplicateName
		}
	}
	now := time.Now().UnixMilli()
	p := Project{ID: NewID(), Name: n, Path: strings.TrimSpace(path), CreatedAt: now, UpdatedAt: now}
	s.list = append(s.list, p)
	if err := s.saveLocked(); err != nil {
		s.list = s.list[:len(s.list)-1]
		return Project{}, err
	}
	return p, nil
}

// Update renames a project and/or changes its folder.
func (s *Store) Update(id, name, path string) (Project, error) {
	n, err := ValidateName(name)
	if err != nil {
		return Project{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID != id {
			continue
		}
		for j, other := range s.list {
			if j != i && strings.EqualFold(other.Name, n) {
				return Project{}, ErrDuplicateName
			}
		}
		prev := s.list[i]
		s.list[i].Name = n
		s.list[i].Path = strings.TrimSpace(path)
		s.list[i].UpdatedAt = time.Now().UnixMilli()
		if err := s.saveLocked(); err != nil {
			s.list[i] = prev
			return Project{}, err
		}
		return s.list[i], nil
	}
	return Project{}, ErrNotFound
}

// Delete removes a project. Chats that belonged to it are kept by the caller
// (they simply stop being grouped).
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID != id {
			continue
		}
		prev := append([]Project(nil), s.list...)
		s.list = append(s.list[:i], s.list[i+1:]...)
		if err := s.saveLocked(); err != nil {
			s.list = prev
			return err
		}
		return nil
	}
	return ErrNotFound
}

func (s *Store) saveLocked() error {
	if s.list == nil {
		s.list = []Project{}
	}
	data, err := json.MarshalIndent(s.list, "", " ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), "projects-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, s.path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
