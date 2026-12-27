package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bivir.local/code/internal/llm"
)

func TestValidID(t *testing.T) {
	good := []string{"ses_abc123", "msg_0123456789abcdef", "apr_zzzzzz"}
	for _, id := range good {
		if !ValidID(id) {
			t.Errorf("ValidID(%q) = false, want true", id)
		}
	}
	bad := []string{"", "ses_", "ses_short", "SES_abcdef", "ses_abc-def", "../ses_abcdef", "ses_abcdef/../x", "s_abcdef"}
	for _, id := range bad {
		if ValidID(id) {
			t.Errorf("ValidID(%q) = true, want false", id)
		}
	}
}

func TestNewID(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		id := NewID("ses")
		if !ValidID(id) {
			t.Fatalf("NewID produced invalid id %q", id)
		}
		if !strings.HasPrefix(id, "ses_") {
			t.Fatalf("NewID prefix wrong: %q", id)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
	}
}

func TestSaveGetListDelete(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	older := &Session{
		ID: NewID("ses"), Title: "Older", CreatedAt: 100, UpdatedAt: 200,
		Provider: "demo", Model: "bivir-demo",
		Messages: []llm.Msg{{ID: NewID("msg"), Role: "user", Content: "hello"}},
	}
	newer := &Session{
		ID: NewID("ses"), Title: "Newer", CreatedAt: 300, UpdatedAt: 400,
		Provider: "openai", Model: "gpt-5.1",
		Messages: []llm.Msg{{ID: NewID("msg"), Role: "user", Content: "hi"}, {ID: NewID("msg"), Role: "assistant", Content: "hello"}},
	}
	if err := s.Save(older); err != nil {
		t.Fatalf("Save older: %v", err)
	}
	if err := s.Save(newer); err != nil {
		t.Fatalf("Save newer: %v", err)
	}

	got, err := s.Get(older.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Title != "Older" || len(got.Messages) != 1 || got.Messages[0].Content != "hello" {
		t.Fatalf("Get returned %+v", got)
	}

	list := s.List()
	if len(list) != 2 {
		t.Fatalf("List len = %d, want 2", len(list))
	}
	if list[0].ID != newer.ID || list[1].ID != older.ID {
		t.Fatalf("List not sorted newest first: %+v", list)
	}
	if list[0].MessageCount != 2 {
		t.Fatalf("MessageCount = %d, want 2", list[0].MessageCount)
	}

	if err := s.Delete(older.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Get(older.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after delete err = %v, want ErrNotFound", err)
	}
	if err := s.Delete(older.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second Delete err = %v, want ErrNotFound", err)
	}
	if n := len(s.List()); n != 1 {
		t.Fatalf("List len after delete = %d, want 1", n)
	}
}

func TestGetRejectsBadIDs(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("../config"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("traversal id err = %v, want ErrNotFound", err)
	}
	if _, err := s.Get("ses_missing1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing id err = %v, want ErrNotFound", err)
	}
}

func TestListIgnoresJunkFiles(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ses_broken.json"), []byte("{bad json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "not-an-id.json"), []byte(`{"id":"not-an-id"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := s.List(); len(got) != 0 {
		t.Fatalf("List = %+v, want empty", got)
	}
}

func TestTitleFrom(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"Hello world", "Hello world"},
		{"# Heading\nmore", "Heading"},
		{"\n\n  > quoted line  \nrest", "quoted line"},
		{"   \n\t ", "New session"},
		{"**bold** and `code`", "bold** and `code`"},
	}
	for _, c := range cases {
		if got := TitleFrom(c.in); got != c.want {
			t.Errorf("TitleFrom(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	long := strings.Repeat("a", 80)
	got := TitleFrom(long)
	if n := len([]rune(got)); n != 57 {
		t.Fatalf("long title rune len = %d, want 57: %q", n, got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("long title should end with ellipsis: %q", got)
	}
}
