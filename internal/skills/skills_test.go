package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSkill(t *testing.T, dir, name, content string) string {
	t.Helper()
	d := filepath.Join(dir, name)
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(d, "SKILL.md")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return d
}

func setupRegistry(t *testing.T) (*Registry, string, string, string) {
	t.Helper()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "ws")
	data := filepath.Join(tmp, "data")
	home := filepath.Join(tmp, "home")
	for _, d := range []string{ws, data, home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return New(ws, data), ws, data, home
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Code Review":        "code-review",
		"  Hello   World  ":  "hello-world",
		"Release Notes!":     "release-notes",
		"snake_case.name":    "snake_case.name",
		"Мой навык":          "мой-навык",
		"---":                "",
		"":                   "",
		"foo/bar\\baz":       "foo-bar-baz",
		"UPPER":              "upper",
		"a.b-c d":            "a.b-c-d",
		" leading and tail ": "leading-and-tail",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSplitFrontmatter(t *testing.T) {
	raw := "---\nname: \"My Skill\"\ndescription: >\n  First line\n  second line\nbody_key: |\n  keep\n  lines\n---\n\n# Heading\n\nDo the thing.\n"
	meta, body := splitFrontmatter(raw)
	if meta["name"] != "My Skill" {
		t.Errorf("name = %q", meta["name"])
	}
	if meta["description"] != "First line second line" {
		t.Errorf("description = %q", meta["description"])
	}
	if meta["body_key"] != "keep\nlines" {
		t.Errorf("body_key = %q", meta["body_key"])
	}
	if !strings.HasPrefix(body, "# Heading") {
		t.Errorf("body = %q", body)
	}

	meta, body = splitFrontmatter("no frontmatter here")
	if len(meta) != 0 || body != "no frontmatter here" {
		t.Errorf("plain text parsed as %v / %q", meta, body)
	}

	meta, body = splitFrontmatter("---\nname: broken\nstill open")
	if len(meta) != 0 || !strings.HasPrefix(body, "---") {
		t.Errorf("unterminated frontmatter should pass through: %v / %q", meta, body)
	}

	meta, _ = splitFrontmatter("---\nname: 'Single'\n# comment\ndescription: Folded\n---\nbody")
	if meta["name"] != "Single" || meta["description"] != "Folded" {
		t.Errorf("quoted/comment parse = %v", meta)
	}
}

func TestDiscoveryPriorityAndDerivation(t *testing.T) {
	reg, ws, data, home := setupRegistry(t)

	reviewDir := writeSkill(t, filepath.Join(ws, ".bivir", "skills"), "review",
		"---\nname: Code Review\ndescription: Review a change for bugs\n---\n\n# Code Review\n\nCheck correctness first.\n")
	if err := os.MkdirAll(filepath.Join(reviewDir, "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reviewDir, "references", "checklist.md"), []byte("- item"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Same id in a lower-priority root must not shadow the workspace skill.
	writeSkill(t, filepath.Join(data, "skills"), "review",
		"---\nname: Code Review\ndescription: Personal duplicate\n---\n\nPersonal body.\n")
	writeSkill(t, filepath.Join(data, "skills"), "release-notes",
		"---\nname: Release Notes\ndescription: Draft release notes\n---\n\nGroup changes by type.\n")
	writeSkill(t, filepath.Join(home, ".claude", "skills"), "lint",
		"# Lint Helper\n\nRun the linter and explain every finding.\n")
	writeSkill(t, filepath.Join(ws, ".agents", "skills"), "readonly-one",
		"---\nname: Read Only\ndescription: Managed elsewhere\n---\n\nBody.\n")

	list := reg.List()
	if len(list) != 4 {
		t.Fatalf("List len = %d, want 4: %+v", len(list), list)
	}
	if list[0].ID != "code-review" || list[1].ID != "lint-helper" || list[2].ID != "read-only" || list[3].ID != "release-notes" {
		ids := make([]string, len(list))
		for i, s := range list {
			ids[i] = s.ID
		}
		t.Fatalf("unexpected order: %v", ids)
	}

	cr, ok := reg.Get("code-review")
	if !ok || cr.Source != "workspace" || !cr.Editable || cr.Description != "Review a change for bugs" {
		t.Fatalf("workspace skill should win: %+v", cr)
	}
	if len(cr.Files) != 1 || cr.Files[0] != "references/checklist.md" {
		t.Fatalf("bundled files = %v", cr.Files)
	}

	lint, _ := reg.Get("lint-helper")
	if lint.Name != "Lint Helper" || lint.Source != "claude" || lint.Editable {
		t.Fatalf("derived skill = %+v", lint)
	}
	if !strings.Contains(lint.Description, "Run the linter") {
		t.Fatalf("derived description = %q", lint.Description)
	}

	block := cr.PromptBlock()
	for _, want := range []string{`<skill id="code-review"`, "Base directory:", "Check correctness first.", "references/checklist.md", "</skill>"} {
		if !strings.Contains(block, want) {
			t.Errorf("PromptBlock missing %q:\n%s", want, block)
		}
	}
}

func TestCreateAndDelete(t *testing.T) {
	reg, ws, data, _ := setupRegistry(t)

	created, err := reg.Create("My Skill", "Does   useful\nthings", "# My Skill\n\nSteps.", "personal")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID != "my-skill" || created.Source != "personal" || created.Description != "Does useful things" {
		t.Fatalf("created = %+v", created)
	}
	raw, err := os.ReadFile(filepath.Join(data, "skills", "my-skill", "SKILL.md"))
	if err != nil {
		t.Fatalf("SKILL.md not written: %v", err)
	}
	for _, want := range []string{"---\nname: my-skill\n", "description: Does useful things\n", "# My Skill"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("SKILL.md missing %q:\n%s", want, raw)
		}
	}
	if _, ok := reg.Get("my-skill"); !ok {
		t.Fatal("created skill not discovered")
	}

	if _, err := reg.Create("My Skill", "dup", "", "personal"); err == nil {
		t.Fatal("duplicate create should fail")
	}
	if _, err := reg.Create("!!!", "", "", "personal"); err == nil {
		t.Fatal("invalid name should fail")
	}
	if _, err := reg.Create("Other", "", "", "nowhere"); err == nil {
		t.Fatal("unknown scope should fail")
	}

	wsCreated, err := reg.Create("Workspace Skill", "", "", "workspace")
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	if wsCreated.Source != "workspace" || !strings.HasPrefix(wsCreated.Dir, filepath.Join(ws, ".bivir", "skills")) {
		t.Fatalf("workspace skill = %+v", wsCreated)
	}

	writeSkill(t, filepath.Join(ws, ".agents", "skills"), "external",
		"---\nname: External\ndescription: Not editable\n---\nBody")
	if err := reg.Delete("external"); err == nil {
		t.Fatal("read-only skill delete should fail")
	}
	if err := reg.Delete("does-not-exist"); err == nil {
		t.Fatal("missing skill delete should fail")
	}
	if err := reg.Delete("my-skill"); err != nil {
		t.Fatalf("Delete personal: %v", err)
	}
	if _, ok := reg.Get("my-skill"); ok {
		t.Fatal("deleted skill still present")
	}
	if _, err := os.Stat(filepath.Join(data, "skills", "my-skill")); !os.IsNotExist(err) {
		t.Fatalf("skill directory still exists: %v", err)
	}
}

func TestDeriveDescriptionSkipsNoise(t *testing.T) {
	body := "# Title\n\n> Quoted summary of the skill.\n\nMore."
	if got := deriveDescription(body); got != "Quoted summary of the skill." {
		t.Fatalf("deriveDescription = %q", got)
	}
	long := strings.Repeat("ж", 200)
	if got := deriveDescription(long); len([]rune(got)) != 178 || !strings.HasSuffix(got, "…") {
		t.Fatalf("long description = %q", got)
	}
}

func TestInstallBundleAndRejectUnsafePaths(t *testing.T) {
	tmp := t.TempDir()
	data := filepath.Join(tmp, "data")
	ws := filepath.Join(tmp, "ws")
	reg := New(ws, data)
	files := map[string][]byte{
		"SKILL.md":       []byte("---\nname: Bundle Skill\ndescription: From a bundle\n---\n\n# Bundle Skill\n\nDo things.\n"),
		"notes.md":       []byte("# notes\n"),
		"scripts/run.sh": []byte("echo hi\n"),
	}
	sk, err := reg.Install(files, "bundle", "personal")
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if sk.ID != "bundle-skill" || sk.Name != "Bundle Skill" || sk.Description != "From a bundle" {
		t.Fatalf("installed skill = %+v", sk)
	}
	if len(sk.Files) != 2 {
		t.Fatalf("installed files = %v", sk.Files)
	}
	for _, rel := range []string{"SKILL.md", "notes.md", filepath.Join("scripts", "run.sh")} {
		if _, err := os.Stat(filepath.Join(data, "skills", "bundle-skill", rel)); err != nil {
			t.Fatalf("missing installed file %s: %v", rel, err)
		}
	}
	if _, err := reg.Install(files, "bundle", "personal"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate install error = %v", err)
	}

	bad := map[string][]byte{
		"SKILL.md":      []byte("---\nname: Escape\ndescription: bad\n---\nbody\n"),
		"../escape.txt": []byte("nope"),
	}
	if _, err := reg.Install(bad, "escape", "workspace"); err == nil {
		t.Fatalf("unsafe bundle path should fail")
	}
	if _, err := os.Stat(filepath.Join(ws, ".bivir", "skills", "escape")); !os.IsNotExist(err) {
		t.Fatalf("partial skill directory left behind: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "escape.txt")); !os.IsNotExist(err) {
		t.Fatalf("file escaped the skill directory: %v", err)
	}
}
