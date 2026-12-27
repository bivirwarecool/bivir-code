package desktop

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitHubSkillsSearchBrowseInstall(t *testing.T) {
	h := newHarness(t)

	skillBrainstorm := "---\nname: Brainstorm\ndescription: Generate and rank product ideas\n---\n\n# Brainstorm\n\nAsk clarifying questions first.\n"
	skillPDF := "---\nname: PDF Toolkit\ndescription: Work with PDF files\n---\n\n# PDF Toolkit\n\nUse bundled scripts.\n"
	var searchQueries []string
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/search/repositories":
			q := r.URL.Query().Get("q")
			searchQueries = append(searchQueries, q)
			if strings.Contains(q, "ratelimit") {
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"message":"API rate limit exceeded for 127.0.0.1"}`))
				return
			}
			if strings.Contains(q, "emptyrepo") {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"items":[{"full_name":"acme/emptyrepo","description":"No skills here","stargazers_count":5,"html_url":"https://github.com/acme/emptyrepo","default_branch":"main","topics":["agent-skills"]}]}`))
				return
			}
			if strings.Contains(q, "frontend design") {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"items":[{"full_name":"acme/design-skills","description":"Design skills","stargazers_count":42,"html_url":"https://github.com/acme/design-skills","default_branch":"main","updated_at":"2026-12-20T10:00:00Z","topics":["design"]}]}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"items":[{"full_name":"acme/skills","description":"Agent skills collection","stargazers_count":1234,"forks_count":12,"html_url":"https://github.com/acme/skills","default_branch":"main","updated_at":"2026-12-21T10:00:00Z","topics":["agent-skills","skills"]}]}`))
		case r.URL.Path == "/repos/acme/skills":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"full_name":"acme/skills","description":"Agent skills collection","stargazers_count":1234,"html_url":"https://github.com/acme/skills","default_branch":"main","topics":["agent-skills"]}`))
		case r.URL.Path == "/repos/acme/emptyrepo":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"full_name":"acme/emptyrepo","description":"No skills here","stargazers_count":5,"html_url":"https://github.com/acme/emptyrepo","default_branch":"main"}`))
		case r.URL.Path == "/repos/acme/emptyrepo/git/trees/main":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"sha":"x","tree":[{"path":"README.md","type":"blob","size":10}],"truncated":false}`))
		case r.URL.Path == "/repos/acme/skills/git/trees/main":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"sha":"x","tree":[
				{"path":"README.md","type":"blob","size":100},
				{"path":"skills/brainstorm/SKILL.md","type":"blob","size":120},
				{"path":"skills/brainstorm/notes.md","type":"blob","size":20},
				{"path":"skills/brainstorm/scripts/run.sh","type":"blob","size":15},
				{"path":"skills/pdf/SKILL.md","type":"blob","size":110},
				{"path":"skills/pdf/scripts/extract.py","type":"blob","size":25}
			],"truncated":false}`))
		case r.URL.Path == "/acme/skills/main/skills/brainstorm/SKILL.md":
			_, _ = w.Write([]byte(skillBrainstorm))
		case r.URL.Path == "/acme/skills/main/skills/brainstorm/notes.md":
			_, _ = w.Write([]byte("# Notes\n"))
		case r.URL.Path == "/acme/skills/main/skills/brainstorm/scripts/run.sh":
			_, _ = w.Write([]byte("#!/bin/sh\necho ok\n"))
		case r.URL.Path == "/acme/skills/main/skills/pdf/SKILL.md":
			_, _ = w.Write([]byte(skillPDF))
		case r.URL.Path == "/acme/skills/main/skills/pdf/scripts/extract.py":
			_, _ = w.Write([]byte("print('pdf')\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	oldAPI, oldRaw := githubAPIBase, githubRawBase
	githubAPIBase, githubRawBase = server.URL, server.URL
	defer func() { githubAPIBase, githubRawBase = oldAPI, oldRaw }()

	// 1. Default popular search.
	var searchRes struct {
		Repos []GitHubRepoView `json:"repos"`
	}
	if err := h.call("skills.github_search", map[string]any{"query": ""}, &searchRes); err != nil {
		t.Fatalf("github_search default: %v", err)
	}
	if len(searchRes.Repos) != 1 || searchRes.Repos[0].FullName != "acme/skills" || searchRes.Repos[0].Stars != 1234 {
		t.Fatalf("default repos = %+v", searchRes.Repos)
	}
	if len(searchQueries) == 0 || searchQueries[0] != "topic:agent-skills" {
		t.Fatalf("default query = %v", searchQueries)
	}

	// 2. Query search.
	if err := h.call("skills.github_search", map[string]any{"query": "frontend design"}, &searchRes); err != nil {
		t.Fatalf("github_search query: %v", err)
	}
	if len(searchRes.Repos) != 1 || searchRes.Repos[0].FullName != "acme/design-skills" {
		t.Fatalf("query repos = %+v", searchRes.Repos)
	}
	if got := searchQueries[len(searchQueries)-1]; got != "frontend design SKILL.md" {
		t.Fatalf("query sent = %q", got)
	}

	// 3. Direct repo URL / slug resolves without search.
	if err := h.call("skills.github_search", map[string]any{"query": "https://github.com/acme/skills"}, &searchRes); err != nil {
		t.Fatalf("github_search by url: %v", err)
	}
	if len(searchRes.Repos) != 1 || searchRes.Repos[0].FullName != "acme/skills" {
		t.Fatalf("url repos = %+v", searchRes.Repos)
	}

	// 4. Browse repository skills.
	var repoRes struct {
		Repo   GitHubRepoView    `json:"repo"`
		Ref    string            `json:"ref"`
		Skills []GitHubSkillView `json:"skills"`
	}
	if err := h.call("skills.github_repo", map[string]any{"repo": "acme/skills"}, &repoRes); err != nil {
		t.Fatalf("github_repo: %v", err)
	}
	if repoRes.Ref != "main" || len(repoRes.Skills) != 2 {
		t.Fatalf("repo detail = %+v", repoRes)
	}
	first := repoRes.Skills[0]
	if first.Path != "skills/brainstorm/SKILL.md" || first.Name != "Brainstorm" || first.Description != "Generate and rank product ideas" {
		t.Fatalf("first skill = %+v", first)
	}
	if first.FileCount != 2 || len(first.Files) != 2 || first.Files[0] != "notes.md" || first.Files[1] != "scripts/run.sh" {
		t.Fatalf("first skill files = %+v", first.Files)
	}
	if repoRes.Skills[1].Name != "PDF Toolkit" || repoRes.Skills[1].FileCount != 1 {
		t.Fatalf("second skill = %+v", repoRes.Skills[1])
	}

	// 5. Preview SKILL.md.
	var previewRes struct {
		Skill struct {
			Name string `json:"name"`
			Body string `json:"body"`
		} `json:"skill"`
	}
	if err := h.call("skills.github_preview", map[string]any{"repo": "acme/skills", "path": "skills/pdf/SKILL.md"}, &previewRes); err != nil {
		t.Fatalf("github_preview: %v", err)
	}
	if previewRes.Skill.Name != "PDF Toolkit" || !strings.Contains(previewRes.Skill.Body, "Use bundled scripts") {
		t.Fatalf("preview = %+v", previewRes.Skill)
	}

	// 6. Install into personal scope, including bundled files.
	var installRes struct {
		Skills []SkillView `json:"skills"`
		Skill  SkillDetail `json:"skill"`
	}
	if err := h.call("skills.github_install", map[string]any{
		"repo": "acme/skills", "ref": "main", "path": "skills/brainstorm/SKILL.md", "scope": "personal",
	}, &installRes); err != nil {
		t.Fatalf("github_install: %v", err)
	}
	if installRes.Skill.ID != "brainstorm" || installRes.Skill.Name != "Brainstorm" || !installRes.Skill.Editable {
		t.Fatalf("installed skill = %+v", installRes.Skill)
	}
	if len(installRes.Skill.Files) != 2 {
		t.Fatalf("installed files = %+v", installRes.Skill.Files)
	}
	installDir := filepath.Join(h.dataDir, "skills", "brainstorm")
	for _, rel := range []string{"SKILL.md", "notes.md", filepath.Join("scripts", "run.sh")} {
		if _, err := os.Stat(filepath.Join(installDir, rel)); err != nil {
			t.Fatalf("installed file %s missing: %v", rel, err)
		}
	}
	if len(installRes.Skills) == 0 {
		t.Fatalf("skills list empty after install")
	}

	// Re-installing the same skill reports a clear error.
	if err := h.call("skills.github_install", map[string]any{
		"repo": "acme/skills", "path": "skills/brainstorm/SKILL.md", "scope": "personal",
	}, nil); err == nil || !strings.Contains(err.Error(), "уже установлен") {
		t.Fatalf("duplicate install error = %v", err)
	}

	// Install another skill into the workspace scope.
	if err := h.call("skills.github_install", map[string]any{
		"repo": "acme/skills", "path": "skills/pdf/SKILL.md", "scope": "workspace",
	}, &installRes); err != nil {
		t.Fatalf("github_install workspace: %v", err)
	}
	wsFile := filepath.Join(h.ws, ".bivir", "skills", "pdf-toolkit", "scripts", "extract.py")
	if _, err := os.Stat(wsFile); err != nil {
		t.Fatalf("workspace bundle file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.ws, ".bivir", "skills", "pdf-toolkit", "SKILL.md")); err != nil {
		t.Fatalf("workspace SKILL.md missing: %v", err)
	}

	// 7. Invalid paths and repositories without skills.
	if err := h.call("skills.github_install", map[string]any{
		"repo": "acme/skills", "path": "../../evil/SKILL.md",
	}, nil); err == nil {
		t.Fatalf("traversal path should be rejected")
	}
	if err := h.call("skills.github_repo", map[string]any{"repo": "acme/emptyrepo"}, &repoRes); err != nil {
		t.Fatalf("empty repo detail: %v", err)
	}
	if len(repoRes.Skills) != 0 {
		t.Fatalf("empty repo skills = %+v", repoRes.Skills)
	}

	// 8. GitHub API rate limit produces a helpful message.
	if err := h.call("skills.github_search", map[string]any{"query": "ratelimit"}, nil); err == nil || !strings.Contains(err.Error(), "превышен лимит запросов GitHub") {
		t.Fatalf("rate limit error = %v", err)
	}
}
