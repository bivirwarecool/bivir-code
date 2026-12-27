package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"bivir.local/code/internal/skills"
)

// Base URLs are variables so tests can point them at local httptest servers.
var (
	githubAPIBase = "https://api.github.com"
	githubRawBase = "https://raw.githubusercontent.com"
	githubHTTP    = &http.Client{Timeout: 25 * time.Second}
)

const (
	githubMaxSkills      = 60
	githubMaxFiles       = 80
	githubMaxFileBytes   = 512 << 10
	githubMaxBundleBytes = 8 << 20
	githubMaxSkillMD     = 512 << 10
)

var ghRepoRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// GitHubRepoView is a repository card shown in the skills browser.
type GitHubRepoView struct {
	FullName      string   `json:"full_name"`
	Description   string   `json:"description"`
	Stars         int      `json:"stars"`
	Forks         int      `json:"forks"`
	HTMLURL       string   `json:"html_url"`
	DefaultBranch string   `json:"default_branch"`
	UpdatedAt     string   `json:"updated_at"`
	Topics        []string `json:"topics"`
}

// GitHubSkillView describes one SKILL.md bundle found in a repository.
type GitHubSkillView struct {
	Path        string   `json:"path"`
	Dir         string   `json:"dir"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	ID          string   `json:"id"`
	Files       []string `json:"files"`
	FileCount   int      `json:"file_count"`
	Size        int      `json:"size"`
	HTMLURL     string   `json:"html_url"`
}

// GitHubRepoDetail is the result of inspecting one repository.
type GitHubRepoDetail struct {
	Repo      GitHubRepoView    `json:"repo"`
	Ref       string            `json:"ref"`
	Skills    []GitHubSkillView `json:"skills"`
	Truncated bool              `json:"truncated"`
}

type ghRepoJSON struct {
	FullName        string   `json:"full_name"`
	Description     string   `json:"description"`
	StargazersCount int      `json:"stargazers_count"`
	ForksCount      int      `json:"forks_count"`
	HTMLURL         string   `json:"html_url"`
	DefaultBranch   string   `json:"default_branch"`
	UpdatedAt       string   `json:"updated_at"`
	Topics          []string `json:"topics"`
}

func (r ghRepoJSON) view() GitHubRepoView {
	topics := r.Topics
	if topics == nil {
		topics = []string{}
	}
	branch := r.DefaultBranch
	if branch == "" {
		branch = "main"
	}
	return GitHubRepoView{
		FullName: r.FullName, Description: r.Description,
		Stars: r.StargazersCount, Forks: r.ForksCount,
		HTMLURL: r.HTMLURL, DefaultBranch: branch, UpdatedAt: r.UpdatedAt, Topics: topics,
	}
}

type ghTreeEntry struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"`
	Size int    `json:"size"`
}

type ghTreeJSON struct {
	SHA       string        `json:"sha"`
	Tree      []ghTreeEntry `json:"tree"`
	Truncated bool          `json:"truncated"`
}

func ghGet(ctx context.Context, rawURL, accept string, maxBytes int64) ([]byte, http.Header, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, 0, err
	}
	req.Header.Set("User-Agent", "bivir-code")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := githubHTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, 0, ctx.Err()
		}
		return nil, nil, 0, fmt.Errorf("не удалось обратиться к GitHub: %v", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, resp.Header, resp.StatusCode, fmt.Errorf("не удалось прочитать ответ GitHub: %v", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, resp.Header, resp.StatusCode, errors.New("ответ GitHub слишком большой")
	}
	return data, resp.Header, resp.StatusCode, nil
}

func ghAPIError(status int, data []byte, header http.Header) error {
	var parsed struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(data, &parsed)
	msg := strings.TrimSpace(parsed.Message)
	if status == http.StatusNotFound {
		return errors.New("репозиторий GitHub не найден")
	}
	if status == http.StatusForbidden || status == http.StatusTooManyRequests {
		if header.Get("X-RateLimit-Remaining") == "0" || strings.Contains(strings.ToLower(msg), "rate limit") {
			return errors.New("превышен лимит запросов GitHub — попробуйте через несколько минут")
		}
	}
	if msg != "" {
		return fmt.Errorf("GitHub API %d: %s", status, msg)
	}
	return fmt.Errorf("GitHub API вернул код %d", status)
}

func ghAPIGet(ctx context.Context, apiPath string, out any) error {
	data, header, status, err := ghGet(ctx, strings.TrimRight(githubAPIBase, "/")+apiPath, "application/vnd.github+json", 8<<20)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return ghAPIError(status, data, header)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("некорректный ответ GitHub: %v", err)
	}
	return nil
}

func ghRawURL(repo, ref, filePath string) string {
	segs := strings.Split(strings.TrimPrefix(filePath, "/"), "/")
	for i := range segs {
		segs[i] = url.PathEscape(segs[i])
	}
	return strings.TrimRight(githubRawBase, "/") + "/" + repo + "/" + url.PathEscape(ref) + "/" + strings.Join(segs, "/")
}

// parseRepoInput accepts "owner/repo" and github.com URLs (optionally /tree/ref).
func parseRepoInput(s string) (repo, ref string, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", "", false
	}
	if strings.Contains(s, "github.com") {
		u, err := url.Parse(s)
		if err != nil {
			return "", "", false
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) >= 2 {
			repo = parts[0] + "/" + strings.TrimSuffix(parts[1], ".git")
			if len(parts) >= 4 && (parts[2] == "tree" || parts[2] == "blob") {
				ref = parts[3]
			}
			if ghRepoRe.MatchString(repo) {
				return repo, ref, true
			}
		}
		return "", "", false
	}
	s = strings.TrimSuffix(s, ".git")
	if ghRepoRe.MatchString(s) {
		return s, "", true
	}
	return "", "", false
}

func githubFetchRepo(ctx context.Context, repo string) (GitHubRepoView, error) {
	repo = strings.TrimSpace(repo)
	if !ghRepoRe.MatchString(repo) {
		return GitHubRepoView{}, errors.New("некорректное имя репозитория GitHub")
	}
	var rj ghRepoJSON
	if err := ghAPIGet(ctx, "/repos/"+repo, &rj); err != nil {
		return GitHubRepoView{}, err
	}
	if rj.FullName == "" {
		rj.FullName = repo
	}
	if rj.HTMLURL == "" {
		rj.HTMLURL = "https://github.com/" + repo
	}
	return rj.view(), nil
}

func githubFetchTree(ctx context.Context, repo, ref string) ([]ghTreeEntry, bool, error) {
	var tree ghTreeJSON
	apiPath := "/repos/" + repo + "/git/trees/" + url.PathEscape(ref) + "?recursive=1"
	if err := ghAPIGet(ctx, apiPath, &tree); err != nil {
		return nil, false, err
	}
	return tree.Tree, tree.Truncated, nil
}

// githubSearchRepos searches GitHub repositories that mention SKILL.md, or
// resolves a pasted repository URL / owner/repo slug directly.
func githubSearchRepos(ctx context.Context, query string) ([]GitHubRepoView, error) {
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
	q := query
	if q == "" {
		q = "topic:agent-skills"
	} else {
		q = q + " SKILL.md"
	}
	var resp struct {
		Items []ghRepoJSON `json:"items"`
	}
	if err := ghAPIGet(ctx, searchURL(q), &resp); err != nil {
		return nil, err
	}
	if len(resp.Items) == 0 && query != "" {
		resp.Items = nil
		if err := ghAPIGet(ctx, searchURL(query+" agent skills"), &resp); err != nil {
			return nil, err
		}
	}
	out := make([]GitHubRepoView, 0, len(resp.Items))
	for _, it := range resp.Items {
		out = append(out, it.view())
	}
	return out, nil
}

func validateSkillPath(p string) error {
	p = strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"), "/")
	if p == "" || strings.ToLower(path.Base(p)) != "skill.md" {
		return errors.New("некорректный путь к навыку")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return errors.New("некорректный путь к навыку")
		}
	}
	return nil
}

func isSkillMD(p string) bool {
	return strings.EqualFold(path.Base(p), "SKILL.md")
}

func repoShortName(repo string) string {
	if i := strings.Index(repo, "/"); i >= 0 && i+1 < len(repo) {
		return repo[i+1:]
	}
	return repo
}

// githubRepoDetail resolves the repository, its default branch, and every
// SKILL.md bundle inside it (name, description, folder and bundled files).
func githubRepoDetail(ctx context.Context, repo, ref string) (*GitHubRepoDetail, error) {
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
	type foundSkill struct {
		skillPath, dir, folder string
		size                   int
	}
	var found []foundSkill
	for _, e := range entries {
		if e.Type != "blob" || !isSkillMD(e.Path) {
			continue
		}
		if strings.Contains(e.Path, "node_modules/") {
			continue
		}
		dir := path.Dir(e.Path)
		if dir == "." {
			dir = ""
		}
		folder := path.Base(dir)
		if folder == "." || folder == "/" || folder == "" {
			folder = repoShortName(repo)
		}
		found = append(found, foundSkill{skillPath: e.Path, dir: dir, folder: folder, size: e.Size})
	}
	sort.Slice(found, func(i, j int) bool { return found[i].skillPath < found[j].skillPath })
	if len(found) > githubMaxSkills {
		found = found[:githubMaxSkills]
	}

	views := make([]GitHubSkillView, len(found))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i := range found {
		wg.Add(1)
		go func(i int, f foundSkill) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			v := GitHubSkillView{
				Path: f.skillPath, Dir: f.dir, Size: f.size,
				Files:   []string{},
				HTMLURL: "https://github.com/" + repo + "/blob/" + ref + "/" + f.skillPath,
			}
			prefix := ""
			if f.dir != "" {
				prefix = f.dir + "/"
			}
			for _, e := range entries {
				if e.Type != "blob" {
					continue
				}
				var rel string
				if f.dir == "" {
					if strings.Contains(e.Path, "/") {
						continue
					}
					rel = e.Path
				} else {
					if !strings.HasPrefix(e.Path, prefix) {
						continue
					}
					rel = strings.TrimPrefix(e.Path, prefix)
				}
				if rel == "" || isSkillMD(rel) {
					continue
				}
				v.Files = append(v.Files, rel)
			}
			sort.Strings(v.Files)
			v.FileCount = len(v.Files)
			if len(v.Files) > 40 {
				v.Files = v.Files[:40]
			}
			if raw, _, status, err := ghGet(ctx, ghRawURL(repo, ref, f.skillPath), "", githubMaxSkillMD); err == nil && status == http.StatusOK {
				name, desc, _ := skills.ParseMarkdown(string(raw), f.folder)
				v.Name = name
				v.Description = desc
			}
			if v.Name == "" {
				v.Name = f.folder
			}
			v.ID = skills.Slugify(v.Name)
			if v.ID == "" {
				v.ID = skills.Slugify(f.folder)
			}
			views[i] = v
		}(i, found[i])
	}
	wg.Wait()
	return &GitHubRepoDetail{Repo: info, Ref: ref, Skills: views, Truncated: truncated}, nil
}

func githubPreviewSkill(ctx context.Context, repo, ref, skillPath string) (map[string]any, error) {
	repo = strings.TrimSpace(repo)
	if !ghRepoRe.MatchString(repo) {
		return nil, errors.New("некорректное имя репозитория GitHub")
	}
	if err := validateSkillPath(skillPath); err != nil {
		return nil, err
	}
	skillPath = strings.TrimPrefix(strings.ReplaceAll(skillPath, "\\", "/"), "/")
	ref = strings.TrimSpace(ref)
	if ref == "" {
		info, err := githubFetchRepo(ctx, repo)
		if err != nil {
			return nil, err
		}
		ref = info.DefaultBranch
	}
	data, _, status, err := ghGet(ctx, ghRawURL(repo, ref, skillPath), "", githubMaxSkillMD)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("не удалось загрузить SKILL.md (HTTP %d)", status)
	}
	folder := path.Base(path.Dir(skillPath))
	if folder == "." || folder == "/" {
		folder = repoShortName(repo)
	}
	name, desc, body := skills.ParseMarkdown(string(data), folder)
	return map[string]any{
		"name": name, "description": desc, "body": body,
		"path": skillPath, "ref": ref, "repo": repo,
		"html_url": "https://github.com/" + repo + "/blob/" + ref + "/" + skillPath,
	}, nil
}

// githubDownloadSkill downloads SKILL.md and its sibling files for one bundle.
func githubDownloadSkill(ctx context.Context, repo, ref, skillPath string) (map[string][]byte, string, error) {
	repo = strings.TrimSpace(repo)
	if !ghRepoRe.MatchString(repo) {
		return nil, "", errors.New("некорректное имя репозитория GitHub")
	}
	skillPath = strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(skillPath), "\\", "/"), "/")
	if err := validateSkillPath(skillPath); err != nil {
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
	dir := path.Dir(skillPath)
	if dir == "." {
		dir = ""
	}
	fallback := path.Base(dir)
	if fallback == "." || fallback == "/" || fallback == "" {
		fallback = repoShortName(repo)
	}
	entries, _, err := githubFetchTree(ctx, repo, ref)
	if err != nil {
		return nil, "", err
	}
	type plan struct {
		rel string
	}
	var plans []plan
	total := int64(0)
	for _, e := range entries {
		if e.Type != "blob" {
			continue
		}
		var rel string
		if dir == "" {
			if strings.Contains(e.Path, "/") {
				continue
			}
			rel = e.Path
		} else {
			prefix := dir + "/"
			if !strings.HasPrefix(e.Path, prefix) {
				continue
			}
			rel = strings.TrimPrefix(e.Path, prefix)
		}
		rel = path.Clean(strings.ReplaceAll(rel, "\\", "/"))
		if rel == "" || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, "/") {
			continue
		}
		if isSkillMD(rel) {
			rel = "SKILL.md"
		}
		if e.Size > githubMaxFileBytes {
			return nil, "", fmt.Errorf("файл %s слишком большой (максимум 512 КБ)", rel)
		}
		total += int64(e.Size)
		if total > githubMaxBundleBytes {
			return nil, "", errors.New("навык слишком большой (максимум 8 МБ)")
		}
		plans = append(plans, plan{rel: rel})
	}
	if len(plans) == 0 {
		return nil, "", errors.New("в репозитории не найдены файлы навыка")
	}
	if len(plans) > githubMaxFiles {
		return nil, "", fmt.Errorf("в навыке слишком много файлов (максимум %d)", githubMaxFiles)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	files := make(map[string][]byte, len(plans))
	var mu sync.Mutex
	var firstErr error
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for _, pl := range plans {
		wg.Add(1)
		go func(pl plan) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			src := pl.rel
			if dir != "" {
				src = dir + "/" + pl.rel
			}
			data, _, status, err := ghGet(ctx, ghRawURL(repo, ref, src), "", githubMaxFileBytes)
			if err == nil && status != http.StatusOK {
				err = fmt.Errorf("не удалось скачать %s (HTTP %d)", pl.rel, status)
			}
			if err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
				cancel()
				return
			}
			mu.Lock()
			files[pl.rel] = data
			mu.Unlock()
		}(pl)
	}
	wg.Wait()
	if firstErr != nil {
		return nil, "", firstErr
	}
	if _, ok := files["SKILL.md"]; !ok {
		return nil, "", errors.New("в навыке нет файла SKILL.md")
	}
	return files, fallback, nil
}

// --- RPC handlers --------------------------------------------------------------

func (b *Backend) rpcSkillsGitHubSearch(payload json.RawMessage) (any, error) {
	var in struct {
		Query string `json:"query"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	repos, err := githubSearchRepos(ctx, in.Query)
	if err != nil {
		return nil, err
	}
	return map[string]any{"repos": repos, "query": strings.TrimSpace(in.Query)}, nil
}

func (b *Backend) rpcSkillsGitHubRepo(payload json.RawMessage) (any, error) {
	var in struct {
		Repo string `json:"repo"`
		Ref  string `json:"ref"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	detail, err := githubRepoDetail(ctx, in.Repo, in.Ref)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"repo": detail.Repo, "ref": detail.Ref,
		"skills": detail.Skills, "truncated": detail.Truncated,
	}, nil
}

func (b *Backend) rpcSkillsGitHubPreview(payload json.RawMessage) (any, error) {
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
	res, err := githubPreviewSkill(ctx, in.Repo, in.Ref, in.Path)
	if err != nil {
		return nil, err
	}
	return map[string]any{"skill": res}, nil
}

func (b *Backend) rpcSkillsGitHubInstall(payload json.RawMessage) (any, error) {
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
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	files, fallback, err := githubDownloadSkill(ctx, in.Repo, in.Ref, in.Path)
	if err != nil {
		return nil, err
	}
	sk, err := b.opt.Skills.Install(files, fallback, scope)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "already exists") {
			name, _, _ := skills.ParseMarkdown(string(files["SKILL.md"]), fallback)
			if name == "" {
				name = fallback
			}
			return nil, fmt.Errorf("навык «%s» уже установлен — удалите его или выберите другое место", name)
		}
		return nil, fmt.Errorf("не удалось установить навык: %v", err)
	}
	return map[string]any{"skills": b.skillsList(), "skill": skillDetail(sk)}, nil
}
