package jailbreaks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegistryCreateListGetDelete(t *testing.T) {
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	data := filepath.Join(tmp, "data")
	reg := New(ws, data)

	jb, err := reg.Create("Code Wizard", "Answer like a wizard", "Always end replies with a spell.", "workspace")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if jb.ID != "code-wizard" || jb.Name != "Code Wizard" || jb.Description != "Answer like a wizard" {
		t.Errorf("created = %+v", jb)
	}
	file := filepath.Join(ws, ".bivir", "jailbreaks", "code-wizard.md")
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("expected file %s: %v", file, err)
	}
	raw, _ := os.ReadFile(file)
	if !strings.Contains(string(raw), "name: Code Wizard") || !strings.Contains(string(raw), "Always end replies with a spell.") {
		t.Errorf("file content = %q", raw)
	}

	if _, err := reg.Create("Code Wizard", "", "dup", "workspace"); err == nil || !strings.Contains(err.Error(), "уже существует") {
		t.Errorf("duplicate create err = %v", err)
	}
	if _, err := reg.Create("!", "", "bad slug", "personal"); err == nil {
		t.Errorf("create without slug letters should fail, got %v", err)
	}
	if _, err := reg.Create("Empty", "", "   ", "personal"); err == nil {
		t.Errorf("empty content should fail")
	}

	if _, err := reg.Create("Personal One", "", "Personal body.", "personal"); err != nil {
		t.Fatalf("personal create: %v", err)
	}
	list := reg.List()
	if len(list) != 2 {
		t.Fatalf("list len = %d: %+v", len(list), list)
	}
	got, ok := reg.Get("code-wizard")
	if !ok || got.Body != "Always end replies with a spell." || got.Source != "workspace" {
		t.Errorf("Get = %+v ok=%v", got, ok)
	}
	got, ok = reg.Get("Personal One")
	if !ok || got.Source != "personal" || got.Body != "Personal body." {
		t.Errorf("Get by name = %+v ok=%v", got, ok)
	}

	if err := reg.Delete("code-wizard"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok := reg.Get("code-wizard"); ok {
		t.Error("jailbreak still present after Delete")
	}
	if err := reg.Delete("code-wizard"); err == nil {
		t.Error("Delete of missing jailbreak should error")
	}
}

func TestRegistryInstallAndWorkspaceSwitch(t *testing.T) {
	tmp := t.TempDir()
	ws1 := filepath.Join(tmp, "ws1")
	ws2 := filepath.Join(tmp, "ws2")
	data := filepath.Join(tmp, "data")
	reg := New(ws1, data)

	raw := []byte("---\nname: Repo Prompt\ndescription: From GitHub\n---\n\nAct like a pirate.\n")
	jb, err := reg.Install(raw, "fallback", "personal")
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if jb.ID != "repo-prompt" || jb.Name != "Repo Prompt" || jb.Description != "From GitHub" || jb.Body != "Act like a pirate." {
		t.Errorf("installed = %+v", jb)
	}
	if _, err := reg.Install(raw, "fallback", "personal"); err == nil || !strings.Contains(err.Error(), "уже существует") {
		t.Errorf("duplicate install err = %v", err)
	}
	// Plain text without frontmatter falls back to the provided name.
	plain, err := reg.Install([]byte("Just some instructions."), "Plain Prompt", "workspace")
	if err != nil {
		t.Fatalf("Install plain: %v", err)
	}
	if plain.ID != "plain-prompt" || plain.Name != "Plain Prompt" {
		t.Errorf("plain = %+v", plain)
	}
	if _, err := reg.Install([]byte("   "), "Empty", "personal"); err == nil {
		t.Error("empty install should fail")
	}
	if _, err := reg.Install([]byte("---\nname: X\n---\n\n   "), "X", "personal"); err == nil {
		t.Error("frontmatter-only install should fail")
	}

	// Personal stays visible after switching workspace; workspace entries change.
	reg.SetWorkspace(ws2)
	list := reg.List()
	if len(list) != 1 || list[0].ID != "repo-prompt" {
		t.Errorf("after workspace switch list = %+v", list)
	}
	if _, err := reg.Create("Second Space", "", "Body for ws2.", "workspace"); err != nil {
		t.Fatalf("create in ws2: %v", err)
	}
	reg.SetWorkspace(ws1)
	list = reg.List()
	if len(list) != 2 {
		t.Fatalf("after switching back list = %+v", list)
	}
	for _, jb := range list {
		if jb.ID == "second-space" {
			t.Error("ws2 jailbreak leaked into ws1")
		}
	}
}
