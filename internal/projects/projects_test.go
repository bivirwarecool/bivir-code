package projects

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateListUpdateDelete(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if got := s.List(); len(got) != 0 {
		t.Fatalf("new store should be empty, got %v", got)
	}
	p1, err := s.Create("  My   Website ", `C:\work\site`)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !strings.HasPrefix(p1.ID, "prj_") || p1.Name != "My Website" || p1.Path != `C:\work\site` || p1.CreatedAt == 0 {
		t.Fatalf("unexpected project: %+v", p1)
	}
	p2, err := s.Create("Bot", "")
	if err != nil {
		t.Fatalf("Create second: %v", err)
	}
	if _, err := s.Create("my website", ""); !errors.Is(err, ErrDuplicateName) {
		t.Fatalf("duplicate name error = %v", err)
	}
	if _, err := s.Create("   ", ""); !errors.Is(err, ErrEmptyName) {
		t.Fatalf("empty name error = %v", err)
	}
	if _, err := s.Create(strings.Repeat("x", MaxNameRunes+1), ""); !errors.Is(err, ErrNameTooLong) {
		t.Fatalf("long name error = %v", err)
	}

	// Persistence across reloads.
	reloaded, err := New(dir)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := reloaded.List(); len(got) != 2 || got[0].ID != p1.ID || got[1].ID != p2.ID {
		t.Fatalf("reloaded list = %+v", got)
	}

	// Update.
	up, err := reloaded.Update(p2.ID, "My Bot", `D:\bots\bot`)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if up.Name != "My Bot" || up.Path != `D:\bots\bot` || up.CreatedAt != p2.CreatedAt {
		t.Fatalf("updated project = %+v", up)
	}
	if _, err := reloaded.Update(p2.ID, "MY WEBSITE", ""); !errors.Is(err, ErrDuplicateName) {
		t.Fatalf("rename to existing name error = %v", err)
	}
	if _, err := reloaded.Update("prj_missing", "Nope", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing error = %v", err)
	}

	// Delete.
	if err := reloaded.Delete(p1.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := reloaded.Delete(p1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete error = %v", err)
	}
	if got := reloaded.List(); len(got) != 1 || got[0].ID != p2.ID {
		t.Fatalf("after delete = %+v", got)
	}
	// File on disk is valid JSON without leftovers.
	raw, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	if err != nil {
		t.Fatalf("read projects.json: %v", err)
	}
	if !strings.Contains(string(raw), "My Bot") {
		t.Fatalf("projects.json missing updated project: %s", raw)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("leftover temp file: %s", e.Name())
		}
	}
}

func TestBrokenFileIsPreservedAndStoreStartsEmpty(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "projects.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if len(s.List()) != 0 {
		t.Fatalf("broken file should yield empty list, got %+v", s.List())
	}
	if _, err := os.Stat(filepath.Join(dir, "projects.json.broken")); err != nil {
		t.Fatalf("broken file was not preserved: %v", err)
	}
}

func TestDropsInvalidEntries(t *testing.T) {
	dir := t.TempDir()
	raw := `[{"id":"prj_ok","name":"Good","path":"C:\\x"},{"id":"","name":"NoId"},{"id":"prj_ok","name":"Dup"},{"id":"prj_blank","name":"  "}]`
	if err := os.WriteFile(filepath.Join(dir, "projects.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := s.List()
	if len(got) != 1 || got[0].ID != "prj_ok" {
		t.Fatalf("list = %+v", got)
	}
}
