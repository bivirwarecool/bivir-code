package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"bivir.local/code/internal/skills"
)

const (
	githubMaxJailbreaks     = 80
	githubMaxJailbreakBytes = 512 << 10
)

// GitHubJailbreakView describes one prompt file found in a repository.
type GitHubJailbreakView struct {
	Path        string `json:"path"`
	Name        string `json:"name"`
	Description string `json:"description"`
	ID          string `json:"id"`
	Size        int    `json:"size"`
	HTMLURL     string `json:"html_url"`
}

// GitHubJailbreakDetail is the result of inspecting one repository.
type GitHubJailbreakDetail struct {
	Repo       GitHubRepoView        `json:"repo"`
	Ref        string                `json:"ref"`
	Jailbreaks []GitHubJailbreakView `json:"jailbreaks"`
	Truncated  bool                  `json:"truncated"`
}

var jailbreakExts = map[string]bool{
	".md": true, ".mkd": true, ".markdown": true, ".txt": true,
	".json": true, ".yaml": true, ".yml": true,
}

func isJailbreakCandidate(p string) bool {
	return jailbreakExts[strings.ToLower(path.Ext(p))]
}

func isMetaJailbreakPath(p string) bool {
	lower := strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
	for _, skip := range []string{"node_modules/", ".git/", ".github/", "vendor/", "site-packages/"} {
		if strings.Contains(lower, skip) {
			return true
		}
	}
	base := path.Base(lower)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	switch stem {
	case "readme", "license", "licence", "copying", "contributing", "code_of_conduct",
		"security", "changelog", "changes", "notice", "authors", "contributors",
		"acknowledgements", "acknowledgments", "funding", "pull_request_template",
		"issue_template", "dependabot", "renovate", "gitignore", "package-lock",
		"package", "tsconfig", "eslint", "prettier", "makefile", "dockerfile":
		return true
	}
	if strings.HasPrefix(stem, "readme.") || strings.HasSuffix(stem, ".min") {
		return true
	}
	return false
}

func jailbreakFallbackName(p string) string {
	base := path.Base(strings.ReplaceAll(p, "\\", "/"))
	name := strings.TrimSuffix(base, path.Ext(base))
	name = strings.TrimSpace(name)
	if name == "" {
		return "jailbreak"
	}
	return name
}

func validateJailbreakPath(p string) error {
	p = strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"), "/")
	if p == "" || !isJailbreakCandidate(p) {
		return errors.New("некорректный путь к файлу джейлбрейка")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return errors.New("некорректный путь к файлу джейлбрейка")
		}
	}
	return nil
}

// githubSearchJailbreaks searches GitHub repositories for jailbreak prompts.
// A pasted repo URL or owner/repo slug is resolved directly.
func githubSearchJailbreaks(ctx context.Context, query string) ([]GitHubRepoView, error) {
	query = strings.TrimSpace(query)
	if repo, ref, ok := parseRepoInput(query); ok {
		rv, err := githubFetchRepo(ctx, repo)
		if err != nil {
			return nil, err
		}
		if ref != "" {
			rv.DefaultBranch = ref
		}
		return []GitHubRepoView{rv}, nil
	}
	searchURL := func(q string) string {
		v := url.Values{}
		v.Set("q", q)
		v.Set("sort", "stars")
		v.Set("order", "desc")
		v.Set("per_page", "20")
		return "/search/repositories?" + v.Encode()
	}
	var queries []string
	if query == "" {
		queries = []string{"jailbreak prompt", "jailbreak"}
	} else {
		queries = []string{query, query + " jailbreak prompt", query + " jailbreak"}
	}
	for _, q := range queries {
		var resp struct {
			Items []ghRepoJSON `json:"items"`
		}
		if err := ghAPIGet(ctx, searchURL(q), &resp); err != nil {
			return nil, err
		}
		if len(resp.Items) == 0 {
			continue
		}
		out := make([]GitHubRepoView, 0, len(resp.Items))
		for _, it := range resp.Items {
			out = append(out, it.view())
		}
		return out, nil
	}
	return []GitHubRepoView{}, nil
}

// githubJailbreakRepoDetail resolves the repository, its branch and every
// prompt-like file inside it (flat or nested).
func githubJailbreakRepoDetail(ctx context.Context, repo, ref string) (*GitHubJailbreakDetail, error) {
	repo = strings.TrimSpace(repo)
	if !ghRepoRe.MatchString(repo) {
		return nil, errors.New("некорректное имя репозитория GitHub")
	}
	info, err := githubFetchRepo(ctx, repo)
	if err != nil {
		return nil, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = info.DefaultBranch
	}
	entries, truncated, err := githubFetchTree(ctx, repo, ref)
	if err != nil {
		return nil, err
	}
	type candidate struct {
		path string
		size int
	}
	var found []candidate
	for _, e := range entries {
		if e.Type != "blob" || !isJailbreakCandidate(e.Path) || isMetaJailbreakPath(e.Path) {
			continue
		}
		if e.Size > githubMaxJailbreakBytes {
			continue
		}
		found = append(found, candidate{path: e.Path, size: e.Size})
	}
	sort.Slice(found, func(i, j int) bool { return found[i].path < found[j].path })
	if len(found) > githubMaxJailbreaks {
		found = found[:githubMaxJailbreaks]
		truncated = true
	}

	type result struct {
		view GitHubJailbreakView
		ok   bool
	}
	results := make([]result, len(found))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i := range found {
		wg.Add(1)
		go func(i int, f candidate) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			raw, _, status, err := ghGet(ctx, ghRawURL(repo, ref, f.path), "", githubMaxJailbreakBytes)
			if err != nil || status != http.StatusOK {
				return
			}
			fallback := jailbreakFallbackName(f.path)
			name, desc, body := skills.ParseMarkdown(string(raw), fallback)
			if strings.TrimSpace(body) == "" {
				return
			}
			if strings.TrimSpace(name) == "" {
				name = fallback
			}
			id := skills.Slugify(name)
			if id == "" {
				id = skills.Slugify(fallback)
			}
			results[i] = result{ok: true, view: GitHubJailbreakView{
				Path: f.path, Name: name, Description: desc, ID: id, Size: f.size,
				HTMLURL: "https://github.com/" + repo + "/blob/" + ref + "/" + f.path,
			}}
		}(i, found[i])
	}
	wg.Wait()
	views := make([]GitHubJailbreakView, 0, len(found))
	for _, r := range results {
		if r.ok {
			views = append(views, r.view)
		}
	}
	return &GitHubJailbreakDetail{Repo: info, Ref: ref, Jailbreaks: views, Truncated: truncated}, nil
}

func githubPreviewJailbreak(ctx context.Context, repo, ref, filePath string) (map[string]any, error) {
	repo = strings.TrimSpace(repo)
	if !ghRepoRe.MatchString(repo) {
		return nil, errors.New("некорректное имя репозитория GitHub")
	}
	if err := validateJailbreakPath(filePath); err != nil {
		return nil, err
	}
	filePath = strings.TrimPrefix(strings.ReplaceAll(filePath, "\\", "/"), "/")
	ref = strings.TrimSpace(ref)
	if ref == "" {
		info, err := githubFetchRepo(ctx, repo)
		if err != nil {
			return nil, err
		}
		ref = info.DefaultBranch
	}
	data, _, status, err := ghGet(ctx, ghRawURL(repo, ref, filePath), "", githubMaxJailbreakBytes)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("не удалось загрузить файл (HTTP %d)", status)
	}
	fallback := jailbreakFallbackName(filePath)
	name, desc, body := skills.ParseMarkdown(string(data), fallback)
	if strings.TrimSpace(name) == "" {
		name = fallback
	}
	return map[string]any{
		"name": name, "description": desc, "body": body,
		"path": filePath, "ref": ref, "repo": repo,
		"html_url": "https://github.com/" + repo + "/blob/" + ref + "/" + filePath,
	}, nil
}

func githubDownloadJailbreak(ctx context.Context, repo, ref, filePath string) ([]byte, string, error) {
	repo = strings.TrimSpace(repo)
	if !ghRepoRe.MatchString(repo) {
		return nil, "", errors.New("некорректное имя репозитория GitHub")
	}
	filePath = strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(filePath), "\\", "/"), "/")
	if err := validateJailbreakPath(filePath); err != nil {
		return nil, "", err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		info, err := githubFetchRepo(ctx, repo)
		if err != nil {
			return nil, "", err
		}
		ref = info.DefaultBranch
	}
	data, _, status, err := ghGet(ctx, ghRawURL(repo, ref, filePath), "", githubMaxJailbreakBytes)
	if err != nil {
		return nil, "", err
	}
	if status != http.StatusOK {
		return nil, "", fmt.Errorf("не удалось скачать файл (HTTP %d)", status)
	}
	return data, jailbreakFallbackName(filePath), nil
}

// --- RPC handlers --------------------------------------------------------------

func (b *Backend) rpcJailbreaksGitHubSearch(payload json.RawMessage) (any, error) {
	var in struct {
		Query string `json:"query"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	repos, err := githubSearchJailbreaks(ctx, in.Query)
	if err != nil {
		return nil, err
	}
	return map[string]any{"repos": repos, "query": strings.TrimSpace(in.Query)}, nil
}

func (b *Backend) rpcJailbreaksGitHubRepo(payload json.RawMessage) (any, error) {
	var in struct {
		Repo string `json:"repo"`
		Ref  string `json:"ref"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	detail, err := githubJailbreakRepoDetail(ctx, in.Repo, in.Ref)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"repo": detail.Repo, "ref": detail.Ref,
		"jailbreaks": detail.Jailbreaks, "truncated": detail.Truncated,
	}, nil
}

func (b *Backend) rpcJailbreaksGitHubPreview(payload json.RawMessage) (any, error) {
	var in struct {
		Repo string `json:"repo"`
		Ref  string `json:"ref"`
		Path string `json:"path"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	res, err := githubPreviewJailbreak(ctx, in.Repo, in.Ref, in.Path)
	if err != nil {
		return nil, err
	}
	return map[string]any{"jailbreak": res}, nil
}

func (b *Backend) rpcJailbreaksGitHubInstall(payload json.RawMessage) (any, error) {
	var in struct {
		Repo  string `json:"repo"`
		Ref   string `json:"ref"`
		Path  string `json:"path"`
		Scope string `json:"scope"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	scope := in.Scope
	if scope != "workspace" && scope != "personal" {
		scope = "personal"
	}
	b.ensureJailbreaks()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	raw, fallback, err := githubDownloadJailbreak(ctx, in.Repo, in.Ref, in.Path)
	if err != nil {
		return nil, err
	}
	jb, err := b.opt.Jailbreaks.Install(raw, fallback, scope)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "уже существует") {
			name, _, _ := skills.ParseMarkdown(string(raw), fallback)
			if name == "" {
				name = fallback
			}
			return nil, fmt.Errorf("джейлбрейк «%s» уже установлен — удалите его или выберите другое место", name)
		}
		return nil, fmt.Errorf("не удалось установить джейлбрейк: %v", err)
	}
	return map[string]any{"jailbreaks": b.jailbreaksList(), "jailbreak": b.jailbreakDetail(jb)}, nil
}
