// Package desktop provides the backend bridge and Windows shell for the
// bivir code desktop application.
package desktop

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bivir.local/code/internal/agent"
	"bivir.local/code/internal/config"
	"bivir.local/code/internal/jailbreaks"
	"bivir.local/code/internal/llm"
	"bivir.local/code/internal/projects"
	"bivir.local/code/internal/skills"
	"bivir.local/code/internal/store"
)

var themeIDs = map[string]bool{
	"foundry": true, "midnight": true, "ember": true, "plum": true, "nord": true,
	"gruvbox": true, "terminal": true, "pine": true, "daylight": true, "mist": true,
	"dracula": true, "tokyo": true, "catppuccin": true, "rosepine": true, "monokai": true,
	"ocean": true, "github": true, "solarized": true, "custom": true,
}

// BackendOptions wires the backend to its persistence and UI layers.
type BackendOptions struct {
	Version    string
	Root       string
	DataDir    string
	Cfg        *config.Store
	Store      *store.Store
	Skills     *skills.Registry
	Jailbreaks *jailbreaks.Registry
	Projects   *projects.Store
	Mgr        *agent.Manager

	// Push delivers a JSON-serialisable event to the frontend. It may be nil.
	Push func(v any)
	// SetTitle updates the native window title. It may be nil.
	SetTitle func(title string)
	// OpenURL opens an external link in the system handler.
	OpenURL func(rawURL string) error
	// OpenPath reveals a path in the system file manager.
	OpenPath func(path string) error
	// SetOpacity applies the window transparency percentage (55..100).
	SetOpacity func(percent int)
	// WindowControl handles custom title-bar actions: minimize, toggle_maximize,
	// close, drag and state. It returns whether the window is maximized.
	WindowControl func(action string) (bool, error)
}

// Backend implements the RPC surface consumed by the desktop frontend.
type Backend struct {
	opt BackendOptions

	mu             sync.Mutex
	closed         bool
	root           string
	subCancel      func()
	subID          string
	currentID      string // "" means an unsaved draft session
	draftProv      string
	draftModel     string
	draftSkills    []string
	draftWorkspace string // project folder used by the next new chat
	draftProject   string // project the next new chat belongs to ("" = none)

	projects   *projects.Store
	modelCache map[string][]string
	modelErr   map[string]string
	testing    map[string]bool
	searching  map[string]bool
	preview    *previewServer
	bgServer   *backgroundServer
	voice      *voiceManager
	update     *updateManager
}

// NewBackend creates a backend and prepares the initial draft session.
func NewBackend(opt BackendOptions) *Backend {
	b := &Backend{
		opt:        opt,
		root:       opt.Root,
		modelCache: map[string][]string{},
		modelErr:   map[string]string{},
		testing:    map[string]bool{},
		searching:  map[string]bool{},
	}
	if b.opt.Jailbreaks == nil {
		b.opt.Jailbreaks = jailbreaks.New(b.root, opt.DataDir)
	}
	if b.opt.Projects != nil {
		b.projects = b.opt.Projects
	} else if strings.TrimSpace(opt.DataDir) != "" {
		if ps, err := projects.New(opt.DataDir); err == nil {
			b.projects = ps
		}
	}
	b.voice = newVoiceManager(b.push, b.opt.Cfg, b.opt.DataDir)
	b.update = newUpdateManager(b.opt.Version, b.push)
	b.resetDraftLocked()
	if ps, err := startPreviewServer(b.currentWorkspace); err == nil {
		b.preview = ps
	}
	if bs, err := startBackgroundServer(filepath.Join(opt.DataDir, "backgrounds")); err == nil {
		b.bgServer = bs
	}
	return b
}

// Close releases subscriptions. Running agent loops stop when the process exits.
func (b *Backend) Close() {
	b.mu.Lock()
	b.closed = true
	b.unsubscribeLocked()
	preview := b.preview
	bgServer := b.bgServer
	voice := b.voice
	b.mu.Unlock()
	if voice != nil {
		voice.Close()
	}
	if preview != nil {
		_ = preview.Close()
	}
	if bgServer != nil {
		_ = bgServer.Close()
	}
}

func (b *Backend) workspaceRoot() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.root != "" {
		return b.root
	}
	return b.opt.Root
}

func (b *Backend) unsubscribeLocked() {
	if b.subCancel != nil {
		b.subCancel()
		b.subCancel = nil
	}
	b.subID = ""
}

func (b *Backend) resetDraftLocked() {
	c := b.opt.Cfg.Get()
	b.draftProv = c.DefaultProvider
	b.draftModel = c.DefaultModel
	b.draftSkills = nil
	b.draftWorkspace = b.root
	b.draftProject = ""
}

// defaultWorkspaceLocked is the folder a new chat starts in.
func (b *Backend) defaultWorkspaceLocked() string {
	if ws := strings.TrimSpace(b.draftWorkspace); ws != "" {
		return ws
	}
	if id := strings.TrimSpace(b.draftProject); id != "" && b.projects != nil {
		if p, ok := b.projects.Get(id); ok {
			if ws := strings.TrimSpace(p.Path); ws != "" {
				return ws
			}
		}
	}
	if ws := strings.TrimSpace(b.root); ws != "" {
		return ws
	}
	return b.opt.Root
}

// currentWorkspaceLocked is the project folder of the open chat: the draft's
// chosen folder, or the session's own workspace (falling back to the launch
// folder for sessions saved before per-chat folders existed).
func (b *Backend) currentWorkspaceLocked() string {
	if b.currentID == "" {
		return b.defaultWorkspaceLocked()
	}
	if b.opt.Store != nil {
		if sess, err := b.opt.Store.Get(b.currentID); err == nil {
			if ws := strings.TrimSpace(sess.Workspace); ws != "" {
				return ws
			}
		}
	}
	return b.defaultWorkspaceLocked()
}

// currentWorkspace is currentWorkspaceLocked for callers outside b.mu.
func (b *Backend) currentWorkspace() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.currentWorkspaceLocked()
}

// skillsFor returns a registry bound to ws without mutating the shared one.
func (b *Backend) skillsFor(ws string) *skills.Registry {
	if b.opt.Skills == nil {
		return nil
	}
	if strings.TrimSpace(ws) == "" {
		ws = b.root
	}
	return b.opt.Skills.ForWorkspace(ws)
}

// jailbreaksFor returns a registry bound to ws without mutating the shared one.
func (b *Backend) jailbreaksFor(ws string) *jailbreaks.Registry {
	if b.opt.Jailbreaks == nil {
		return nil
	}
	if strings.TrimSpace(ws) == "" {
		ws = b.root
	}
	return b.opt.Jailbreaks.ForWorkspace(ws)
}

func (b *Backend) push(v any) {
	if b.opt.Push == nil {
		return
	}
	b.mu.Lock()
	closed := b.closed
	b.mu.Unlock()
	if closed {
		return
	}
	b.opt.Push(v)
}

func (b *Backend) updateTitle(sessionTitle string) {
	if b.opt.SetTitle != nil {
		title := "bivir code"
		if t := strings.TrimSpace(sessionTitle); t != "" {
			title = t + " — bivir code"
		}
		b.opt.SetTitle(title)
	}
}

// ---------------------------------------------------------------------------
// Views sent to the frontend
// ---------------------------------------------------------------------------

type appInfo struct {
	Version       string `json:"version"`
	Workspace     string `json:"workspace"`
	WorkspaceName string `json:"workspace_name"`
	DataDir       string `json:"data_dir"`
	ConfigPath    string `json:"config_path"`
	Platform      string `json:"platform"`
}

type uiConfig struct {
	Theme           string             `json:"theme"`
	Language        string             `json:"language"`
	Opacity         int                `json:"opacity"`
	Blur            int                `json:"blur"`
	Snow            bool               `json:"snow"`
	Pets            bool               `json:"pets"`
	Pet             string             `json:"pet"`
	DefaultProvider string             `json:"default_provider"`
	DefaultModel    string             `json:"default_model"`
	PermissionMode  string             `json:"permission_mode"`
	AlwaysAllow     []string           `json:"always_allow"`
	CustomTheme     config.CustomTheme `json:"custom_theme"`
}

// CurrentView is the active session (or draft) plus its runtime state.
type CurrentView struct {
	ID        string           `json:"id"`
	Draft     bool             `json:"draft"`
	Title     string           `json:"title"`
	Provider  string           `json:"provider"`
	Model     string           `json:"model"`
	Workspace string           `json:"workspace"`
	ProjectID string           `json:"project_id,omitempty"`
	Skills    []string         `json:"skills"`
	Messages  []llm.Msg        `json:"messages"`
	Usage     llm.Usage        `json:"usage"`
	CreatedAt int64            `json:"created_at"`
	UpdatedAt int64            `json:"updated_at"`
	Running   bool             `json:"running"`
	Partial   agent.Partial    `json:"partial"`
	Approvals []agent.Approval `json:"approvals"`
	Seq       int64            `json:"seq"`
}

// ProviderView merges the catalog preset, user settings and live model cache.
type ProviderView struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Kind           string   `json:"kind"`
	EnvKey         string   `json:"env_key,omitempty"`
	BaseURL        string   `json:"base_url"`
	DefaultBaseURL string   `json:"default_base_url"`
	KeySource      string   `json:"key_source"`
	Docs           string   `json:"docs,omitempty"`
	NeedsKey       bool     `json:"needs_key"`
	Local          bool     `json:"local"`
	Configured     bool     `json:"configured"`
	HasKey         bool     `json:"has_key"`
	KeyCount       int      `json:"key_count"`
	KeyHints       []string `json:"key_hints"`
	Testing        bool     `json:"testing"`
	Models         []string `json:"models"`
	PresetModels   []string `json:"preset_models"`
	CustomModels   []string `json:"custom_models"`
	LiveModels     []string `json:"live_models"`
	Err            string   `json:"err,omitempty"`
}

// SkillView is skill metadata for lists.
type SkillView struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Source      string   `json:"source"`
	SourceLabel string   `json:"source_label"`
	Editable    bool     `json:"editable"`
	Files       []string `json:"files"`
	Dir         string   `json:"dir"`
	File        string   `json:"file"`
}

// SkillDetail adds the instructions body.
type SkillDetail struct {
	SkillView
	Body string `json:"body"`
}

func skillView(sk skills.Skill) SkillView {
	files := append([]string{}, sk.Files...)
	return SkillView{
		ID: sk.ID, Name: sk.Name, Description: sk.Description,
		Source: sk.Source, SourceLabel: sk.SourceLabel, Editable: sk.Editable,
		Files: files, Dir: sk.Dir, File: sk.File,
	}
}

func skillDetail(sk skills.Skill) SkillDetail {
	return SkillDetail{SkillView: skillView(sk), Body: sk.Body}
}

func (b *Backend) appInfoLocked() appInfo {
	ws := b.currentWorkspaceLocked()
	return appInfo{
		Version:       b.opt.Version,
		Workspace:     ws,
		WorkspaceName: baseName(ws),
		DataDir:       b.opt.DataDir,
		ConfigPath:    b.opt.Cfg.Path(),
		Platform:      "windows",
	}
}

func baseName(p string) string {
	p = strings.TrimRight(p, `\/`)
	if p == "" {
		return p
	}
	i := strings.LastIndexAny(p, `\/`)
	if i >= 0 && i < len(p)-1 {
		return p[i+1:]
	}
	return p
}

func (b *Backend) uiConfig() uiConfig {
	c := b.opt.Cfg.Get()
	allow := append([]string{}, c.AlwaysAllow...)
	return uiConfig{
		Theme: c.Theme, Language: c.Language, Opacity: c.Opacity, Blur: c.Blur,
		Snow: c.Snow, Pets: c.PetsEnabled(), Pet: c.Pet,
		DefaultProvider: c.DefaultProvider, DefaultModel: c.DefaultModel,
		PermissionMode: c.PermissionMode, AlwaysAllow: allow, CustomTheme: c.CustomTheme,
	}
}

func (b *Backend) draftViewLocked() CurrentView {
	skillsCopy := append([]string{}, b.draftSkills...)
	return CurrentView{
		ID: "", Draft: true, Title: "",
		Provider: b.draftProv, Model: b.draftModel, Workspace: b.defaultWorkspaceLocked(), ProjectID: b.draftProject, Skills: skillsCopy,
		Messages: []llm.Msg{}, Approvals: []agent.Approval{},
	}
}

// liveViewLocked builds a coherent view of the active session. The runtime
// state is read before the transcript so that an event emitted concurrently is
// either already in the snapshot or has a sequence number above live.Seq and
// will be replayed by the frontend.
func (b *Backend) currentViewLocked() CurrentView {
	if b.currentID == "" {
		return b.draftViewLocked()
	}
	live := b.opt.Mgr.Live(b.currentID)
	sess, err := b.opt.Store.Get(b.currentID)
	if err != nil {
		// The file vanished underneath us; fall back to a fresh draft.
		b.unsubscribeLocked()
		b.currentID = ""
		b.resetDraftLocked()
		return b.draftViewLocked()
	}
	msgs := sess.Messages
	if msgs == nil {
		msgs = []llm.Msg{}
	}
	attached := append([]string{}, sess.Skills...)
	approvals := live.Approvals
	if approvals == nil {
		approvals = []agent.Approval{}
	}
	ws := strings.TrimSpace(sess.Workspace)
	if ws == "" {
		ws = b.defaultWorkspaceLocked()
	}
	return CurrentView{
		ID: sess.ID, Draft: false, Title: sess.Title,
		Provider: sess.Provider, Model: sess.Model, Workspace: ws, ProjectID: sess.ProjectID, Skills: attached,
		Messages: msgs, Usage: sess.Usage,
		CreatedAt: sess.CreatedAt, UpdatedAt: sess.UpdatedAt,
		Running: live.Running, Partial: live.Partial, Approvals: approvals, Seq: live.Seq,
	}
}

func (b *Backend) providersLocked() []ProviderView {
	c := b.opt.Cfg.Get()
	out := make([]ProviderView, 0, len(llm.Presets()))
	for _, p := range llm.Presets() {
		pc := c.Providers[p.ID]
		base, key, src := llm.ResolveConfig(p, pc)
		custom := append([]string{}, pc.Models...)
		live := append([]string{}, b.modelCache[p.ID]...)
		presetModels := append([]string{}, p.Models...)
		models := llm.MergeModels(p.Models, pc.Models, b.modelCache[p.ID])
		stored := storedKeys(pc)
		hints := make([]string, 0, len(stored))
		for _, k := range stored {
			hints = append(hints, maskKey(k))
		}
		configured := false
		switch {
		case p.Local:
			configured = true
		case p.NeedsKey:
			configured = key != ""
		default:
			configured = base != ""
		}
		out = append(out, ProviderView{
			ID: p.ID, Name: llm.DisplayName(p, pc), Kind: p.Kind,
			EnvKey: p.EnvKey, BaseURL: base, DefaultBaseURL: p.BaseURL,
			KeySource: src, Docs: p.Docs, NeedsKey: p.NeedsKey, Local: p.Local,
			Configured: configured, HasKey: key != "", KeyCount: len(stored), KeyHints: hints, Testing: b.testing[p.ID],
			Models: models, PresetModels: presetModels, CustomModels: custom, LiveModels: live,
			Err: b.modelErr[p.ID],
		})
	}
	return out
}

func storedKeys(pc config.ProviderConfig) []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(k string) {
		k = strings.TrimSpace(k)
		if k == "" || seen[k] {
			return
		}
		seen[k] = true
		out = append(out, k)
	}
	add(pc.APIKey)
	for _, k := range pc.APIKeys {
		add(k)
	}
	return out
}

func maskKey(k string) string {
	r := []rune(strings.TrimSpace(k))
	if len(r) == 0 {
		return ""
	}
	if len(r) <= 8 {
		start := len(r) - 2
		if start < 0 {
			start = 0
		}
		return "••••" + string(r[start:])
	}
	return string(r[:3]) + "…" + string(r[len(r)-4:])
}

// skillsListFor lists skills visible in the given workspace folder.
func (b *Backend) skillsListFor(ws string) []SkillView {
	reg := b.skillsFor(ws)
	if reg == nil {
		return []SkillView{}
	}
	all := reg.List()
	out := make([]SkillView, 0, len(all))
	for _, sk := range all {
		out = append(out, skillView(sk))
	}
	return out
}

// skillsList lists skills for the open chat's workspace.
func (b *Backend) skillsList() []SkillView {
	return b.skillsListFor(b.currentWorkspace())
}

// JailbreakView is jailbreak metadata for lists.
type JailbreakView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	SourceLabel string `json:"source_label"`
	Editable    bool   `json:"editable"`
	File        string `json:"file"`
	Active      bool   `json:"active"`
}

// JailbreakDetail adds the prompt instructions body.
type JailbreakDetail struct {
	JailbreakView
	Body string `json:"body"`
}

func jailbreakView(jb jailbreaks.Jailbreak, active bool) JailbreakView {
	return JailbreakView{
		ID: jb.ID, Name: jb.Name, Description: jb.Description,
		Source: jb.Source, SourceLabel: jb.SourceLabel, Editable: jb.Editable,
		File: jb.File, Active: active,
	}
}

func (b *Backend) jailbreakDetail(jb jailbreaks.Jailbreak) JailbreakDetail {
	active := false
	for _, id := range b.opt.Cfg.Get().ActiveJailbreaks {
		if id == jb.ID {
			active = true
			break
		}
	}
	return JailbreakDetail{JailbreakView: jailbreakView(jb, active), Body: jb.Body}
}

// jailbreaksListFor lists jailbreak presets visible in the given folder.
func (b *Backend) jailbreaksListFor(ws string) []JailbreakView {
	reg := b.jailbreaksFor(ws)
	if reg == nil {
		return []JailbreakView{}
	}
	activeSet := map[string]bool{}
	for _, id := range b.opt.Cfg.Get().ActiveJailbreaks {
		activeSet[id] = true
	}
	all := reg.List()
	out := make([]JailbreakView, 0, len(all))
	for _, jb := range all {
		out = append(out, jailbreakView(jb, activeSet[jb.ID]))
	}
	return out
}

func (b *Backend) jailbreaksList() []JailbreakView {
	return b.jailbreaksListFor(b.currentWorkspace())
}

func (b *Backend) ensureJailbreaks() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.opt.Jailbreaks == nil {
		b.opt.Jailbreaks = jailbreaks.New(b.root, b.opt.DataDir)
	}
}

func (b *Backend) checkReadyLocked(provider, model string) error {
	if strings.TrimSpace(provider) == "" || strings.TrimSpace(model) == "" {
		return fmt.Errorf("Модель не выбрана. Выберите провайдера и модель (Ctrl+P)")
	}
	preset, ok := llm.PresetByID(provider)
	if !ok {
		return fmt.Errorf("Неизвестный провайдер %q", provider)
	}
	c := b.opt.Cfg.Get()
	base, key, _ := llm.ResolveConfig(preset, c.Providers[provider])
	name := llm.DisplayName(preset, c.Providers[provider])
	if preset.NeedsKey && key == "" {
		return fmt.Errorf("%s не настроен: добавьте API-ключ в «Настройки → Провайдеры» или задайте переменную %s", name, preset.EnvKey)
	}
	if preset.Kind == "openai" && base == "" {
		return fmt.Errorf("%s: не указан Base URL — заполните его в «Настройки → Провайдеры»", name)
	}
	return nil
}

// ---------------------------------------------------------------------------
// RPC entry point
// ---------------------------------------------------------------------------

// Invoke dispatches one RPC call from the frontend.
func (b *Backend) Invoke(method string, payload json.RawMessage) (any, error) {
	switch method {
	case "bootstrap":
		return b.rpcBootstrap()
	case "sessions.open":
		return b.rpcSessionsOpen(payload)
	case "sessions.list":
		return map[string]any{"sessions": b.opt.Store.List()}, nil
	case "sessions.new":
		return b.rpcSessionsNew()
	case "sessions.delete":
		return b.rpcSessionsDelete(payload)
	case "sessions.rename":
		return b.rpcSessionsRename(payload)
	case "projects.list":
		return b.rpcProjectsList()
	case "projects.create":
		return b.rpcProjectsCreate(payload)
	case "projects.update":
		return b.rpcProjectsUpdate(payload)
	case "projects.delete":
		return b.rpcProjectsDelete(payload)
	case "projects.new_chat":
		return b.rpcProjectsNewChat(payload)
	case "chat.send":
		return b.rpcChatSend(payload)
	case "chat.cancel":
		return b.rpcChatCancel()
	case "chat.approve":
		return b.rpcChatApprove(payload)
	case "session.set_model":
		return b.rpcSessionSetModel(payload)
	case "session.toggle_skill":
		return b.rpcSessionToggleSkill(payload)
	case "session.set_permission_mode":
		return b.rpcSetPermissionMode(payload)
	case "config.set_theme":
		return b.rpcSetTheme(payload)
	case "config.set_language":
		return b.rpcSetLanguage(payload)
	case "config.set_opacity":
		return b.rpcSetOpacity(payload)
	case "config.set_blur":
		return b.rpcSetBlur(payload)
	case "config.set_snow":
		return b.rpcSetSnow(payload)
	case "config.set_pets":
		return b.rpcSetPets(payload)
	case "config.set_pet":
		return b.rpcSetPet(payload)
	case "update.check":
		return b.rpcUpdateCheck(payload)
	case "update.install":
		return b.rpcUpdateInstall(payload)
	case "config.set_custom_theme":
		return b.rpcSetCustomTheme(payload)
	case "background.get":
		return b.rpcBackgroundGet()
	case "background.set":
		return b.rpcBackgroundSet(payload)
	case "background.clear":
		return b.rpcBackgroundClear()
	case "config.set_default_model":
		return b.rpcSetDefaultModel(payload)
	case "config.remove_always_allow":
		return b.rpcRemoveAlwaysAllow(payload)
	case "providers.list":
		b.mu.Lock()
		defer b.mu.Unlock()
		return map[string]any{"providers": b.providersLocked()}, nil
	case "providers.save":
		return b.rpcProvidersSave(payload)
	case "providers.add_key":
		return b.rpcProvidersAddKey(payload)
	case "providers.remove_key":
		return b.rpcProvidersRemoveKey(payload)
	case "providers.clear_key":
		return b.rpcProvidersClearKey(payload)
	case "providers.test":
		return b.rpcProvidersTest(payload)
	case "providers.search":
		return b.rpcProvidersSearch(payload)
	case "providers.add_model":
		return b.rpcProvidersAddModel(payload)
	case "providers.remove_model":
		return b.rpcProvidersRemoveModel(payload)
	case "preview.info":
		return b.rpcPreviewInfo()
	case "skills.list":
		return map[string]any{"skills": b.skillsList()}, nil
	case "skills.get":
		return b.rpcSkillsGet(payload)
	case "skills.create":
		return b.rpcSkillsCreate(payload)
	case "skills.delete":
		return b.rpcSkillsDelete(payload)
	case "skills.github_search":
		return b.rpcSkillsGitHubSearch(payload)
	case "skills.github_repo":
		return b.rpcSkillsGitHubRepo(payload)
	case "skills.github_preview":
		return b.rpcSkillsGitHubPreview(payload)
	case "skills.github_install":
		return b.rpcSkillsGitHubInstall(payload)
	case "jailbreaks.list":
		return map[string]any{"jailbreaks": b.jailbreaksList()}, nil
	case "jailbreaks.get":
		return b.rpcJailbreaksGet(payload)
	case "jailbreaks.create":
		return b.rpcJailbreaksCreate(payload)
	case "jailbreaks.delete":
		return b.rpcJailbreaksDelete(payload)
	case "jailbreaks.toggle":
		return b.rpcJailbreaksToggle(payload)
	case "jailbreaks.github_search":
		return b.rpcJailbreaksGitHubSearch(payload)
	case "jailbreaks.github_repo":
		return b.rpcJailbreaksGitHubRepo(payload)
	case "jailbreaks.github_preview":
		return b.rpcJailbreaksGitHubPreview(payload)
	case "jailbreaks.github_install":
		return b.rpcJailbreaksGitHubInstall(payload)
	case "voice.start":
		return b.rpcVoiceStart(payload)
	case "voice.stop":
		return b.rpcVoiceStop()
	case "attachments.add":
		return b.rpcAttachmentsAdd(payload)
	case "attachments.data":
		return b.rpcAttachmentsData(payload)
	case "app.open_url":
		return b.rpcOpenURL(payload)
	case "app.open_workspace":
		return b.rpcOpenWorkspace()
	case "app.set_workspace":
		return b.rpcSetWorkspace(payload)
	case "window.control":
		return b.rpcWindowControl(payload)
	case "fs.list_dirs":
		return b.rpcListDirs(payload)
	case "fs.create_dir":
		return b.rpcCreateDir(payload)
	}
	return nil, fmt.Errorf("неизвестный метод: %s", method)
}

func decodePayload(raw json.RawMessage, v any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("некорректный запрос: %v", err)
	}
	return nil
}

func (b *Backend) rpcBootstrap() (any, error) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, errors.New("приложение закрывается")
	}
	cur := b.currentViewLocked()
	ws := b.currentWorkspaceLocked()
	resp := map[string]any{
		"app":        b.appInfoLocked(),
		"config":     b.uiConfig(),
		"providers":  b.providersLocked(),
		"skills":     b.skillsListFor(ws),
		"jailbreaks": b.jailbreaksListFor(ws),
		"sessions":   b.opt.Store.List(),
		"projects":   b.projectsList(),
		"current":    cur,
	}
	b.mu.Unlock()
	b.updateTitle(cur.Title)
	return resp, nil
}

// --- sessions ---------------------------------------------------------------

func (b *Backend) rpcSessionsOpen(payload json.RawMessage) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if !store.ValidID(in.ID) {
		return nil, errors.New("сессия не найдена")
	}
	if _, err := b.opt.Store.Get(in.ID); err != nil {
		return nil, errors.New("сессия не найдена")
	}
	b.mu.Lock()
	b.unsubscribeLocked()
	ch, _, cancel, err := b.opt.Mgr.Subscribe(in.ID)
	if err != nil {
		b.mu.Unlock()
		return nil, fmt.Errorf("не удалось открыть сессию: %v", err)
	}
	b.subCancel = cancel
	b.subID = in.ID
	b.currentID = in.ID
	cur := b.currentViewLocked()
	b.mu.Unlock()
	go b.pump(in.ID, ch)
	b.updateTitle(cur.Title)
	return map[string]any{"current": cur}, nil
}

func (b *Backend) rpcSessionsNew() (any, error) {
	b.mu.Lock()
	b.unsubscribeLocked()
	b.currentID = ""
	b.resetDraftLocked()
	cur := b.currentViewLocked()
	sessions := b.opt.Store.List()
	b.mu.Unlock()
	b.updateTitle("")
	return map[string]any{"current": cur, "sessions": sessions}, nil
}

func (b *Backend) rpcSessionsDelete(payload json.RawMessage) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if !store.ValidID(in.ID) {
		return nil, errors.New("сессия не найдена")
	}
	b.mu.Lock()
	wasCurrent := b.currentID == in.ID
	if wasCurrent {
		b.unsubscribeLocked()
	}
	b.mu.Unlock()
	if err := b.opt.Mgr.Delete(in.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, errors.New("сессия не найдена")
		}
		return nil, fmt.Errorf("не удалось удалить сессию: %v", err)
	}
	b.mu.Lock()
	if wasCurrent {
		b.currentID = ""
		b.resetDraftLocked()
	}
	cur := b.currentViewLocked()
	sessions := b.opt.Store.List()
	b.mu.Unlock()
	b.updateTitle(cur.Title)
	return map[string]any{"current": cur, "sessions": sessions}, nil
}

func (b *Backend) rpcSessionsRename(payload json.RawMessage) (any, error) {
	var in struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, errors.New("название не может быть пустым")
	}
	if r := []rune(title); len(r) > 100 {
		title = string(r[:100]) + "…"
	}
	if !store.ValidID(in.ID) {
		return nil, errors.New("сессия не найдена")
	}
	if _, err := b.opt.Mgr.UpdateSession(in.ID, func(s *store.Session) error {
		s.Title = title
		return nil
	}); err != nil {
		return nil, fmt.Errorf("не удалось переименовать сессию: %v", err)
	}
	b.mu.Lock()
	cur := b.currentViewLocked()
	sessions := b.opt.Store.List()
	b.mu.Unlock()
	b.push(map[string]any{"type": "sessions", "sessions": sessions})
	return map[string]any{"current": cur, "sessions": sessions}, nil
}

// --- chat -------------------------------------------------------------------

func (b *Backend) rpcChatSend(payload json.RawMessage) (any, error) {
	var in struct {
		Text        string           `json:"text"`
		Attachments []llm.Attachment `json:"attachments"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	text := in.Text
	atts, aerr := b.sanitizeAttachments(in.Attachments)
	if aerr != nil {
		return nil, aerr
	}
	if strings.TrimSpace(text) == "" && len(atts) == 0 {
		return nil, errors.New("сообщение пустое")
	}

	b.mu.Lock()
	var sessionID, provider, model string
	if b.currentID == "" {
		provider, model = b.draftProv, b.draftModel
	} else {
		sessionID = b.currentID
		if sess, err := b.opt.Store.Get(sessionID); err == nil {
			provider, model = sess.Provider, sess.Model
			if provider == "" || model == "" {
				c := b.opt.Cfg.Get()
				if provider == "" {
					provider = c.DefaultProvider
				}
				if model == "" {
					model = c.DefaultModel
				}
			}
		} else {
			b.mu.Unlock()
			return nil, errors.New("сессия не найдена")
		}
		if live := b.opt.Mgr.Live(sessionID); live.Running {
			b.mu.Unlock()
			return nil, errors.New("bivir уже отвечает в этой сессии — дождитесь ответа или остановите его")
		}
	}
	if err := b.checkReadyLocked(provider, model); err != nil {
		b.mu.Unlock()
		return nil, err
	}

	if sessionID == "" {
		now := time.Now().UnixMilli()
		sessionID = store.NewID("ses")
		titleSrc := text
		if strings.TrimSpace(titleSrc) == "" && len(atts) > 0 {
			titleSrc = atts[0].Name
		}
		ws := b.defaultWorkspaceLocked()
		projectID := b.draftProject
		if projectID != "" && (b.projects == nil || !b.projectsExists(projectID)) {
			projectID = ""
		}
		sess := &store.Session{
			ID: sessionID, Title: store.TitleFrom(titleSrc), CreatedAt: now, UpdatedAt: now,
			Provider: provider, Model: model, Workspace: ws, ProjectID: projectID,
			Skills: append([]string{}, b.draftSkills...), Messages: []llm.Msg{},
		}
		if err := b.opt.Store.Save(sess); err != nil {
			b.mu.Unlock()
			return nil, fmt.Errorf("не удалось создать сессию: %v", err)
		}
		b.unsubscribeLocked()
		ch, _, cancel, err := b.opt.Mgr.Subscribe(sessionID)
		if err != nil {
			b.mu.Unlock()
			return nil, fmt.Errorf("не удалось открыть сессию: %v", err)
		}
		b.subCancel = cancel
		b.subID = sessionID
		b.currentID = sessionID
		go b.pump(sessionID, ch)
	}
	b.mu.Unlock()

	if err := b.opt.Mgr.StartWithAttachments(sessionID, text, atts); err != nil {
		return nil, fmt.Errorf("не удалось отправить сообщение: %v", err)
	}
	b.mu.Lock()
	cur := b.currentViewLocked()
	sessions := b.opt.Store.List()
	b.mu.Unlock()
	b.updateTitle(cur.Title)
	return map[string]any{"current": cur, "sessions": sessions}, nil
}

func (b *Backend) rpcChatCancel() (any, error) {
	b.mu.Lock()
	id := b.currentID
	b.mu.Unlock()
	if id == "" {
		return map[string]any{"ok": false}, nil
	}
	return map[string]any{"ok": b.opt.Mgr.Cancel(id)}, nil
}

func (b *Backend) rpcChatApprove(payload json.RawMessage) (any, error) {
	var in struct {
		ApprovalID string `json:"approval_id"`
		Decision   string `json:"decision"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	b.mu.Lock()
	id := b.currentID
	b.mu.Unlock()
	if id == "" {
		return nil, errors.New("сейчас нечего подтверждать")
	}
	if err := b.opt.Mgr.Approve(id, in.ApprovalID, in.Decision); err != nil {
		return nil, fmt.Errorf("не удалось ответить на запрос: %v", err)
	}
	return map[string]any{"ok": true}, nil
}

// --- session settings ---------------------------------------------------------

func (b *Backend) rpcSessionSetModel(payload json.RawMessage) (any, error) {
	var in struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	in.Provider = strings.TrimSpace(in.Provider)
	in.Model = strings.TrimSpace(in.Model)
	preset, ok := llm.PresetByID(in.Provider)
	if !ok {
		return nil, fmt.Errorf("неизвестный провайдер %q", in.Provider)
	}
	if in.Model == "" {
		return nil, errors.New("выберите модель")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	isDraft := b.currentID == ""
	if err := b.opt.Cfg.Update(func(c *config.Config) {
		pc := c.Providers[in.Provider]
		if !modelInList(preset.Models, in.Model) && !modelInList(pc.Models, in.Model) {
			pc.Models = append(pc.Models, in.Model)
		}
		c.Providers[in.Provider] = pc
		if isDraft {
			c.DefaultProvider = in.Provider
			c.DefaultModel = in.Model
		}
	}); err != nil {
		return nil, fmt.Errorf("не удалось сохранить модель: %v", err)
	}
	if isDraft {
		b.draftProv, b.draftModel = in.Provider, in.Model
		return map[string]any{"current": b.draftViewLocked(), "config": b.uiConfig()}, nil
	}
	if _, err := b.opt.Mgr.UpdateSession(b.currentID, func(s *store.Session) error {
		s.Provider = in.Provider
		s.Model = in.Model
		return nil
	}); err != nil {
		return nil, fmt.Errorf("не удалось сменить модель: %v", err)
	}
	return map[string]any{"current": b.currentViewLocked(), "config": b.uiConfig()}, nil
}

func modelInList(list []string, model string) bool {
	for _, m := range list {
		if m == model {
			return true
		}
	}
	return false
}

func (b *Backend) rpcSessionToggleSkill(payload json.RawMessage) (any, error) {
	var in struct {
		SkillID string `json:"skill_id"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if reg := b.skillsFor(b.currentWorkspace()); reg == nil {
		return nil, errors.New("навыки недоступны")
	} else if _, ok := reg.Get(in.SkillID); !ok {
		return nil, errors.New("навык не найден")
	}
	toggle := func(list []string) []string {
		out := make([]string, 0, len(list)+1)
		found := false
		for _, id := range list {
			if id == in.SkillID {
				found = true
				continue
			}
			out = append(out, id)
		}
		if !found {
			out = append(out, in.SkillID)
		}
		return out
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.currentID == "" {
		b.draftSkills = toggle(b.draftSkills)
		return map[string]any{"current": b.draftViewLocked()}, nil
	}
	if _, err := b.opt.Mgr.UpdateSession(b.currentID, func(s *store.Session) error {
		s.Skills = toggle(s.Skills)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("не удалось изменить навыки сессии: %v", err)
	}
	return map[string]any{"current": b.currentViewLocked()}, nil
}

func (b *Backend) rpcSetPermissionMode(payload json.RawMessage) (any, error) {
	var in struct {
		Mode string `json:"mode"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if in.Mode != "ask" && in.Mode != "auto" && in.Mode != "readonly" {
		return nil, errors.New("неизвестный режим разрешений")
	}
	if err := b.opt.Cfg.Update(func(c *config.Config) { c.PermissionMode = in.Mode }); err != nil {
		return nil, fmt.Errorf("не удалось сохранить режим: %v", err)
	}
	return map[string]any{"config": b.uiConfig()}, nil
}

func (b *Backend) rpcSetTheme(payload json.RawMessage) (any, error) {
	var in struct {
		Theme string `json:"theme"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if !themeIDs[in.Theme] {
		return nil, fmt.Errorf("неизвестная тема %q", in.Theme)
	}
	if err := b.opt.Cfg.Update(func(c *config.Config) { c.Theme = in.Theme }); err != nil {
		return nil, fmt.Errorf("не удалось сохранить тему: %v", err)
	}
	return map[string]any{"config": b.uiConfig()}, nil
}

func (b *Backend) rpcSetLanguage(payload json.RawMessage) (any, error) {
	var in struct {
		Language string `json:"language"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if !config.IsLanguage(in.Language) {
		return nil, fmt.Errorf("неизвестный язык %q", in.Language)
	}
	if err := b.opt.Cfg.Update(func(c *config.Config) { c.Language = in.Language }); err != nil {
		return nil, fmt.Errorf("не удалось сохранить язык: %v", err)
	}
	return map[string]any{"config": b.uiConfig()}, nil
}

func (b *Backend) rpcSetOpacity(payload json.RawMessage) (any, error) {
	var in struct {
		Opacity int `json:"opacity"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if in.Opacity < 55 || in.Opacity > 100 {
		return nil, errors.New("прозрачность должна быть от 55% до 100%")
	}
	if err := b.opt.Cfg.Update(func(c *config.Config) { c.Opacity = in.Opacity }); err != nil {
		return nil, fmt.Errorf("не удалось сохранить прозрачность: %v", err)
	}
	if b.opt.SetOpacity != nil {
		b.opt.SetOpacity(in.Opacity)
	}
	return map[string]any{"config": b.uiConfig()}, nil
}

func (b *Backend) rpcSetBlur(payload json.RawMessage) (any, error) {
	var in struct {
		Blur int `json:"blur"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if in.Blur < 1 || in.Blur > 30 {
		return nil, errors.New("размытие должно быть от 1 до 30 px")
	}
	if err := b.opt.Cfg.Update(func(c *config.Config) { c.Blur = in.Blur }); err != nil {
		return nil, fmt.Errorf("не удалось сохранить размытие: %v", err)
	}
	return map[string]any{"config": b.uiConfig()}, nil
}

func (b *Backend) rpcSetSnow(payload json.RawMessage) (any, error) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if err := b.opt.Cfg.Update(func(c *config.Config) { c.Snow = in.Enabled }); err != nil {
		return nil, fmt.Errorf("не удалось сохранить настройку снега: %v", err)
	}
	return map[string]any{"config": b.uiConfig()}, nil
}

func (b *Backend) rpcSetPets(payload json.RawMessage) (any, error) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if err := b.opt.Cfg.Update(func(c *config.Config) {
		enabled := in.Enabled
		c.Pets = &enabled
	}); err != nil {
		return nil, fmt.Errorf("не удалось сохранить настройку питомцев: %v", err)
	}
	return map[string]any{"config": b.uiConfig()}, nil
}

func (b *Backend) rpcSetPet(payload json.RawMessage) (any, error) {
	var in struct {
		Pet string `json:"pet"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	pet := config.NormalizePetKind(in.Pet)
	if !config.IsPetKind(pet) {
		return nil, fmt.Errorf("неизвестный питомец %q", in.Pet)
	}
	if err := b.opt.Cfg.Update(func(c *config.Config) { c.Pet = pet }); err != nil {
		return nil, fmt.Errorf("не удалось сохранить питомца: %v", err)
	}
	return map[string]any{"config": b.uiConfig()}, nil
}

type customThemeInput struct {
	Bg         string `json:"bg"`
	Panel      string `json:"panel"`
	Text       string `json:"text"`
	Accent     string `json:"accent"`
	Accent2    string `json:"accent2"`
	UserBubble string `json:"user_bubble"`
	CodeBg     string `json:"code_bg"`
}

func (b *Backend) rpcSetCustomTheme(payload json.RawMessage) (any, error) {
	var in customThemeInput
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	colors := []*string{&in.Bg, &in.Panel, &in.Text, &in.Accent, &in.Accent2, &in.UserBubble, &in.CodeBg}
	for _, c := range colors {
		v := strings.ToLower(strings.TrimSpace(*c))
		if !config.IsHexColor(v) {
			return nil, errors.New("некорректный цвет темы: укажите цвет в формате #rrggbb")
		}
		*c = v
	}
	if err := b.opt.Cfg.Update(func(c *config.Config) {
		ct := &c.CustomTheme
		ct.Bg, ct.Panel, ct.Text = in.Bg, in.Panel, in.Text
		ct.Accent, ct.Accent2, ct.UserBubble, ct.CodeBg = in.Accent, in.Accent2, in.UserBubble, in.CodeBg
	}); err != nil {
		return nil, fmt.Errorf("не удалось сохранить тему: %v", err)
	}
	return map[string]any{"config": b.uiConfig()}, nil
}

func backgroundMime(ext string) string {
	switch strings.ToLower(ext) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	}
	return ""
}

const (
	maxBackgroundImageBytes = 12 << 20
	maxBackgroundVideoBytes = 50 << 20
)

func (b *Backend) backgroundPath(fname string) (string, bool) {
	if fname == "" || filepath.Base(fname) != fname || strings.ContainsAny(fname, `/\`) {
		return "", false
	}
	return filepath.Join(b.opt.DataDir, "backgrounds", fname), true
}

func backgroundKind(ext string) string {
	if strings.HasPrefix(backgroundMime(ext), "video/") {
		return "video"
	}
	return "image"
}

// backgroundURL resolves the loopback URL for the active background file, or
// "" when there is none on disk.
func (b *Backend) backgroundURL(fname string) (string, string) {
	path, ok := b.backgroundPath(fname)
	if !ok {
		return "", ""
	}
	mime := backgroundMime(filepath.Ext(path))
	if mime == "" {
		return "", ""
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() || st.Size() == 0 {
		return "", ""
	}
	kind := "image"
	if strings.HasPrefix(mime, "video/") {
		kind = "video"
	}
	if b.bgServer != nil {
		return b.bgServer.URL(fname), kind
	}
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), kind
	}
	return "", ""
}

func (b *Backend) rpcBackgroundGet() (any, error) {
	ct := b.opt.Cfg.Get().CustomTheme
	if ct.BackgroundImage == "" {
		return map[string]any{"url": "", "name": "", "kind": ""}, nil
	}
	url, kind := b.backgroundURL(ct.BackgroundImage)
	if url == "" {
		return map[string]any{"url": "", "name": "", "kind": ""}, nil
	}
	return map[string]any{
		"url":  url,
		"name": ct.BackgroundName,
		"kind": kind,
	}, nil
}

func (b *Backend) rpcBackgroundSet(payload json.RawMessage) (any, error) {
	var in struct {
		DataURL string `json:"data_url"`
		Name    string `json:"name"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(in.DataURL)
	if !strings.HasPrefix(raw, "data:") {
		return nil, errors.New("некорректный файл фона")
	}
	comma := strings.IndexByte(raw, ',')
	if comma < 0 {
		return nil, errors.New("некорректный файл фона")
	}
	meta := raw[5:comma]
	if !strings.HasSuffix(strings.ToLower(meta), ";base64") {
		return nil, errors.New("некорректный файл фона")
	}
	mime := strings.ToLower(strings.SplitN(meta, ";", 2)[0])
	ext := ""
	kind := "image"
	maxBytes := int64(maxBackgroundImageBytes)
	switch mime {
	case "image/png":
		ext = "png"
	case "image/jpeg", "image/jpg":
		ext = "jpg"
		mime = "image/jpeg"
	case "image/webp":
		ext = "webp"
	case "image/gif":
		ext = "gif"
	case "video/mp4":
		ext = "mp4"
		kind = "video"
		maxBytes = maxBackgroundVideoBytes
	case "video/webm":
		ext = "webm"
		kind = "video"
		maxBytes = maxBackgroundVideoBytes
	default:
		return nil, errors.New("поддерживаются только PNG, JPEG, WebP, GIF, MP4 и WebM")
	}
	data, err := base64.StdEncoding.DecodeString(raw[comma+1:])
	if err != nil || len(data) == 0 {
		return nil, errors.New("некорректный файл фона")
	}
	if int64(len(data)) > maxBytes {
		if kind == "video" {
			return nil, errors.New("файл слишком большой: видео — до 50 МБ")
		}
		return nil, errors.New("файл слишком большой: изображения — до 12 МБ")
	}
	dir := filepath.Join(b.opt.DataDir, "backgrounds")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("не удалось сохранить фон: %v", err)
	}
	fname := fmt.Sprintf("bg-%d.%s", time.Now().UnixMilli(), ext)
	if err := os.WriteFile(filepath.Join(dir, fname), data, 0o644); err != nil {
		return nil, fmt.Errorf("не удалось сохранить фон: %v", err)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "background." + ext
	}
	if r := []rune(name); len(r) > 120 {
		name = string(r[:120]) + "…"
	}
	old := b.opt.Cfg.Get().CustomTheme.BackgroundImage
	if err := b.opt.Cfg.Update(func(c *config.Config) {
		c.CustomTheme.BackgroundImage = fname
		c.CustomTheme.BackgroundName = name
	}); err != nil {
		_ = os.Remove(filepath.Join(dir, fname))
		return nil, fmt.Errorf("не удалось сохранить фон: %v", err)
	}
	if old != "" && old != fname {
		if oldPath, ok := b.backgroundPath(old); ok {
			_ = os.Remove(oldPath)
		}
	}
	url, _ := b.backgroundURL(fname)
	return map[string]any{
		"config": b.uiConfig(),
		"kind":   kind,
		"url":    url,
	}, nil
}

func (b *Backend) rpcBackgroundClear() (any, error) {
	old := b.opt.Cfg.Get().CustomTheme.BackgroundImage
	if err := b.opt.Cfg.Update(func(c *config.Config) {
		c.CustomTheme.BackgroundImage = ""
		c.CustomTheme.BackgroundName = ""
	}); err != nil {
		return nil, fmt.Errorf("не удалось убрать фон: %v", err)
	}
	if old != "" {
		if oldPath, ok := b.backgroundPath(old); ok {
			_ = os.Remove(oldPath)
		}
	}
	return map[string]any{"config": b.uiConfig()}, nil
}

func (b *Backend) rpcSetDefaultModel(payload json.RawMessage) (any, error) {
	var in struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	in.Provider = strings.TrimSpace(in.Provider)
	in.Model = strings.TrimSpace(in.Model)
	if _, ok := llm.PresetByID(in.Provider); !ok {
		return nil, fmt.Errorf("неизвестный провайдер %q", in.Provider)
	}
	if in.Model == "" {
		return nil, errors.New("выберите модель")
	}
	if err := b.opt.Cfg.Update(func(c *config.Config) {
		c.DefaultProvider = in.Provider
		c.DefaultModel = in.Model
	}); err != nil {
		return nil, fmt.Errorf("не удалось сохранить модель по умолчанию: %v", err)
	}
	return map[string]any{"config": b.uiConfig()}, nil
}

func (b *Backend) rpcRemoveAlwaysAllow(payload json.RawMessage) (any, error) {
	var in struct {
		Tool string `json:"tool"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if err := b.opt.Cfg.Update(func(c *config.Config) {
		next := make([]string, 0, len(c.AlwaysAllow))
		for _, t := range c.AlwaysAllow {
			if t != in.Tool {
				next = append(next, t)
			}
		}
		c.AlwaysAllow = next
	}); err != nil {
		return nil, fmt.Errorf("не удалось сохранить список: %v", err)
	}
	return map[string]any{"config": b.uiConfig()}, nil
}

// --- providers -----------------------------------------------------------------

type providerSaveInput struct {
	ID      string `json:"id"`
	APIKey  string `json:"api_key"`
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
}

func (b *Backend) saveProvider(in providerSaveInput) ([]ProviderView, error) {
	preset, ok := llm.PresetByID(in.ID)
	if !ok {
		return nil, fmt.Errorf("неизвестный провайдер %q", in.ID)
	}
	rawURL := strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	if preset.ID == "custom" && rawURL == "" {
		return nil, errors.New("для custom-провайдера укажите Base URL")
	}
	storedURL := rawURL
	if rawURL == preset.BaseURL {
		storedURL = ""
	}
	key := strings.TrimSpace(in.APIKey)
	model := strings.TrimSpace(in.Model)
	err := b.opt.Cfg.Update(func(c *config.Config) {
		pc := c.Providers[preset.ID]
		if key != "" {
			addStoredKey(&pc, key)
		}
		pc.BaseURL = storedURL
		if model != "" {
			found := false
			for _, m := range pc.Models {
				if m == model {
					found = true
					break
				}
			}
			if !found {
				pc.Models = append(pc.Models, model)
			}
		}
		c.Providers[preset.ID] = pc
	})
	if err != nil {
		return nil, fmt.Errorf("не удалось сохранить настройки: %v", err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.modelCache, preset.ID)
	delete(b.modelErr, preset.ID)
	return b.providersLocked(), nil
}

func addStoredKey(pc *config.ProviderConfig, key string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return
	}
	if strings.TrimSpace(pc.APIKey) == "" {
		pc.APIKey = key
		return
	}
	if strings.TrimSpace(pc.APIKey) == key {
		return
	}
	for _, k := range pc.APIKeys {
		if strings.TrimSpace(k) == key {
			return
		}
	}
	pc.APIKeys = append(pc.APIKeys, key)
}

func (b *Backend) rpcProvidersSave(payload json.RawMessage) (any, error) {
	var in providerSaveInput
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	provs, err := b.saveProvider(in)
	if err != nil {
		return nil, err
	}
	return map[string]any{"providers": provs}, nil
}

func (b *Backend) rpcProvidersAddKey(payload json.RawMessage) (any, error) {
	var in struct {
		ID     string `json:"id"`
		APIKey string `json:"api_key"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if _, ok := llm.PresetByID(in.ID); !ok {
		return nil, fmt.Errorf("неизвестный провайдер %q", in.ID)
	}
	key := strings.TrimSpace(in.APIKey)
	if key == "" {
		return nil, errors.New("введите API-ключ")
	}
	if err := b.opt.Cfg.Update(func(c *config.Config) {
		pc := c.Providers[in.ID]
		addStoredKey(&pc, key)
		c.Providers[in.ID] = pc
	}); err != nil {
		return nil, fmt.Errorf("не удалось сохранить ключ: %v", err)
	}
	b.mu.Lock()
	delete(b.modelCache, in.ID)
	delete(b.modelErr, in.ID)
	provs := b.providersLocked()
	b.mu.Unlock()
	return map[string]any{"providers": provs}, nil
}

func (b *Backend) rpcProvidersRemoveKey(payload json.RawMessage) (any, error) {
	var in struct {
		ID    string `json:"id"`
		Index int    `json:"index"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if _, ok := llm.PresetByID(in.ID); !ok {
		return nil, fmt.Errorf("неизвестный провайдер %q", in.ID)
	}
	keys := storedKeys(b.opt.Cfg.Get().Providers[in.ID])
	if in.Index < 0 || in.Index >= len(keys) {
		return nil, errors.New("ключ не найден")
	}
	remaining := append([]string{}, keys[:in.Index]...)
	remaining = append(remaining, keys[in.Index+1:]...)
	if err := b.opt.Cfg.Update(func(c *config.Config) {
		pc := c.Providers[in.ID]
		pc.APIKey = ""
		pc.APIKeys = nil
		for _, k := range remaining {
			addStoredKey(&pc, k)
		}
		c.Providers[in.ID] = pc
	}); err != nil {
		return nil, fmt.Errorf("не удалось удалить ключ: %v", err)
	}
	b.mu.Lock()
	delete(b.modelCache, in.ID)
	delete(b.modelErr, in.ID)
	provs := b.providersLocked()
	b.mu.Unlock()
	return map[string]any{"providers": provs}, nil
}

func (b *Backend) rpcProvidersClearKey(payload json.RawMessage) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if _, ok := llm.PresetByID(in.ID); !ok {
		return nil, fmt.Errorf("неизвестный провайдер %q", in.ID)
	}
	if err := b.opt.Cfg.Update(func(c *config.Config) {
		pc := c.Providers[in.ID]
		pc.APIKey = ""
		pc.APIKeys = nil
		c.Providers[in.ID] = pc
	}); err != nil {
		return nil, fmt.Errorf("не удалось удалить ключ: %v", err)
	}
	b.mu.Lock()
	delete(b.modelCache, in.ID)
	delete(b.modelErr, in.ID)
	provs := b.providersLocked()
	b.mu.Unlock()
	return map[string]any{"providers": provs}, nil
}

func (b *Backend) rpcProvidersAddModel(payload json.RawMessage) (any, error) {
	var in struct {
		ID    string `json:"id"`
		Model string `json:"model"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	model := strings.TrimSpace(in.Model)
	if model == "" {
		return nil, errors.New("введите имя модели")
	}
	if _, ok := llm.PresetByID(in.ID); !ok {
		return nil, fmt.Errorf("неизвестный провайдер %q", in.ID)
	}
	if err := b.opt.Cfg.Update(func(c *config.Config) {
		pc := c.Providers[in.ID]
		for _, m := range pc.Models {
			if m == model {
				return
			}
		}
		pc.Models = append(pc.Models, model)
		c.Providers[in.ID] = pc
	}); err != nil {
		return nil, fmt.Errorf("не удалось сохранить модель: %v", err)
	}
	b.mu.Lock()
	provs := b.providersLocked()
	b.mu.Unlock()
	return map[string]any{"providers": provs}, nil
}

func (b *Backend) rpcProvidersRemoveModel(payload json.RawMessage) (any, error) {
	var in struct {
		ID    string `json:"id"`
		Model string `json:"model"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if _, ok := llm.PresetByID(in.ID); !ok {
		return nil, fmt.Errorf("неизвестный провайдер %q", in.ID)
	}
	if err := b.opt.Cfg.Update(func(c *config.Config) {
		pc := c.Providers[in.ID]
		next := make([]string, 0, len(pc.Models))
		for _, m := range pc.Models {
			if m != in.Model {
				next = append(next, m)
			}
		}
		pc.Models = next
		c.Providers[in.ID] = pc
	}); err != nil {
		return nil, fmt.Errorf("не удалось удалить модель: %v", err)
	}
	b.mu.Lock()
	provs := b.providersLocked()
	b.mu.Unlock()
	return map[string]any{"providers": provs}, nil
}

func (b *Backend) rpcProvidersTest(payload json.RawMessage) (any, error) {
	var in providerSaveInput
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if _, ok := llm.PresetByID(in.ID); !ok {
		return nil, fmt.Errorf("неизвестный провайдер %q", in.ID)
	}
	provs, err := b.saveProvider(in)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	if b.testing[in.ID] {
		b.mu.Unlock()
		return map[string]any{"started": false, "providers": provs}, nil
	}
	b.testing[in.ID] = true
	provs = b.providersLocked()
	b.mu.Unlock()

	go func(id string) {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		p, _, err := b.opt.Mgr.ResolveProvider(id)
		var models []string
		if err == nil {
			models, err = p.Models(ctx)
		}
		ok := err == nil
		msg := ""
		errText := ""
		if ok {
			if len(models) > 0 {
				msg = fmt.Sprintf("Подключено — доступно моделей: %d", len(models))
			} else {
				msg = "Подключено, но провайдер не вернул список моделей"
			}
		} else {
			errText = err.Error()
			msg = "Не удалось подключиться: " + errText
		}
		b.mu.Lock()
		delete(b.testing, id)
		if ok {
			b.modelCache[id] = models
			delete(b.modelErr, id)
			b.persistFetchedModels(id, models)
		} else {
			b.modelErr[id] = err.Error()
		}
		provs := b.providersLocked()
		b.mu.Unlock()
		b.push(map[string]any{
			"type": "provider_test", "id": id, "ok": ok, "message": msg, "error": errText,
			"models": models, "providers": provs,
		})
	}(in.ID)

	return map[string]any{"started": true, "providers": provs}, nil
}

// resolveDraft builds a provider client from draft form values without saving
// them, falling back to the stored config / environment for missing fields.
func (b *Backend) resolveDraft(id, key, baseURL string) (llm.Provider, llm.Preset, error) {
	preset, ok := llm.PresetByID(id)
	if !ok {
		return nil, preset, fmt.Errorf("неизвестный провайдер %q", id)
	}
	c := b.opt.Cfg.Get()
	base, storedKey, _ := llm.ResolveConfig(preset, c.Providers[id])
	if k := strings.TrimSpace(key); k != "" {
		storedKey = k
	}
	if u := strings.TrimRight(strings.TrimSpace(baseURL), "/"); u != "" {
		base = u
	}
	if preset.NeedsKey && storedKey == "" {
		return nil, preset, errors.New("не указан API-ключ")
	}
	if preset.Kind == "openai" && base == "" {
		return nil, preset, errors.New("не указан Base URL")
	}
	p, err := llm.New(preset.Kind, llm.Options{BaseURL: base, APIKey: storedKey, Name: llm.DisplayNameForURL(preset, base)})
	return p, preset, err
}

// rpcProvidersSearch looks up the model list for the draft connection settings
// without saving them, and pushes the result as a provider_search event.
func (b *Backend) rpcProvidersSearch(payload json.RawMessage) (any, error) {
	var in providerSaveInput
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	preset, ok := llm.PresetByID(in.ID)
	if !ok {
		return nil, fmt.Errorf("неизвестный провайдер %q", in.ID)
	}
	if preset.ID == "custom" {
		storedBase := b.opt.Cfg.Get().Providers[in.ID].BaseURL
		if strings.TrimSpace(in.BaseURL) == "" && strings.TrimSpace(storedBase) == "" {
			return nil, errors.New("для custom-провайдера укажите Base URL")
		}
	}
	b.mu.Lock()
	if b.searching[in.ID] {
		b.mu.Unlock()
		return map[string]any{"started": false}, nil
	}
	b.searching[in.ID] = true
	b.mu.Unlock()

	go func(id, key, baseURL string) {
		defer func() {
			b.mu.Lock()
			delete(b.searching, id)
			b.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		p, _, err := b.resolveDraft(id, key, baseURL)
		var models []string
		if err == nil {
			models, err = p.Models(ctx)
		}
		res := map[string]any{"type": "provider_search", "id": id, "ok": err == nil, "models": models}
		if err != nil {
			res["models"] = []string{}
			res["error"] = err.Error()
		}
		b.push(res)
	}(in.ID, in.APIKey, in.BaseURL)
	return map[string]any{"started": true}, nil
}

func (b *Backend) rpcPreviewInfo() (any, error) {
	if b.preview == nil {
		return nil, errors.New("встроенный предпросмотр недоступен")
	}
	return map[string]any{"base_url": b.preview.URL()}, nil
}

// persistFetchedModels saves fresh live models into the provider config so the
// discovered list (and the selected model) survives an app restart.
func (b *Backend) persistFetchedModels(id string, models []string) {
	preset, ok := llm.PresetByID(id)
	if !ok || len(models) == 0 {
		return
	}
	_ = b.opt.Cfg.Update(func(c *config.Config) {
		pc := c.Providers[id]
		seen := map[string]bool{}
		for _, m := range preset.Models {
			seen[m] = true
		}
		for _, m := range pc.Models {
			seen[m] = true
		}
		if len(pc.Models) >= 500 {
			return
		}
		for _, m := range models {
			m = strings.TrimSpace(m)
			if m == "" || seen[m] {
				continue
			}
			seen[m] = true
			pc.Models = append(pc.Models, m)
			if len(pc.Models) >= 500 {
				break
			}
		}
		c.Providers[id] = pc
	})
}

// --- skills --------------------------------------------------------------------

func (b *Backend) rpcSkillsGet(payload json.RawMessage) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	reg := b.skillsFor(b.currentWorkspace())
	if reg == nil {
		return nil, errors.New("навык не найден")
	}
	sk, ok := reg.Get(in.ID)
	if !ok {
		return nil, errors.New("навык не найден")
	}
	return map[string]any{"skill": skillDetail(sk)}, nil
}

func (b *Backend) rpcSkillsCreate(payload json.RawMessage) (any, error) {
	var in struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Content     string `json:"content"`
		Scope       string `json:"scope"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Name) == "" {
		return nil, errors.New("укажите название навыка")
	}
	if strings.TrimSpace(in.Content) == "" {
		return nil, errors.New("добавьте инструкции для навыка")
	}
	if in.Scope != "workspace" && in.Scope != "personal" {
		in.Scope = "workspace"
	}
	ws := b.currentWorkspace()
	reg := b.skillsFor(ws)
	if reg == nil {
		return nil, errors.New("навыки недоступны")
	}
	sk, err := reg.Create(in.Name, in.Description, in.Content, in.Scope)
	if err != nil {
		return nil, errors.New("не удалось создать навык: " + err.Error())
	}
	return map[string]any{"skills": b.skillsListFor(ws), "skill": skillDetail(sk)}, nil
}

func (b *Backend) rpcSkillsDelete(payload json.RawMessage) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	ws := b.currentWorkspace()
	reg := b.skillsFor(ws)
	if reg == nil {
		return nil, errors.New("навык не найден")
	}
	if _, ok := reg.Get(in.ID); !ok {
		return nil, errors.New("навык не найден")
	}
	if err := reg.Delete(in.ID); err != nil {
		return nil, errors.New("не удалось удалить навык: " + err.Error())
	}
	// Best-effort detach from the active session or draft.
	b.mu.Lock()
	if b.currentID == "" {
		next := make([]string, 0, len(b.draftSkills))
		for _, id := range b.draftSkills {
			if id != in.ID {
				next = append(next, id)
			}
		}
		b.draftSkills = next
	} else if live := b.opt.Mgr.Live(b.currentID); !live.Running {
		_, _ = b.opt.Mgr.UpdateSession(b.currentID, func(s *store.Session) error {
			next := make([]string, 0, len(s.Skills))
			for _, id := range s.Skills {
				if id != in.ID {
					next = append(next, id)
				}
			}
			s.Skills = next
			return nil
		})
	}
	cur := b.currentViewLocked()
	b.mu.Unlock()
	return map[string]any{"skills": b.skillsListFor(ws), "current": cur}, nil
}

// --- jailbreaks ----------------------------------------------------------------

func (b *Backend) rpcJailbreaksGet(payload json.RawMessage) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	b.ensureJailbreaks()
	reg := b.jailbreaksFor(b.currentWorkspace())
	if reg == nil {
		return nil, errors.New("джейлбрейк не найден")
	}
	jb, ok := reg.Get(in.ID)
	if !ok {
		return nil, errors.New("джейлбрейк не найден")
	}
	return map[string]any{"jailbreak": b.jailbreakDetail(jb)}, nil
}

func (b *Backend) rpcJailbreaksCreate(payload json.RawMessage) (any, error) {
	var in struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Content     string `json:"content"`
		Scope       string `json:"scope"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Name) == "" {
		return nil, errors.New("укажите название джейлбрейка")
	}
	if strings.TrimSpace(in.Content) == "" {
		return nil, errors.New("добавьте инструкции для джейлбрейка")
	}
	if in.Scope != "workspace" && in.Scope != "personal" {
		in.Scope = "workspace"
	}
	b.ensureJailbreaks()
	ws := b.currentWorkspace()
	reg := b.jailbreaksFor(ws)
	if reg == nil {
		return nil, errors.New("джейлбрейки недоступны")
	}
	jb, err := reg.Create(in.Name, in.Description, in.Content, in.Scope)
	if err != nil {
		return nil, errors.New("не удалось создать джейлбрейк: " + err.Error())
	}
	return map[string]any{"jailbreaks": b.jailbreaksListFor(ws), "jailbreak": b.jailbreakDetail(jb)}, nil
}

func (b *Backend) rpcJailbreaksDelete(payload json.RawMessage) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	b.ensureJailbreaks()
	ws := b.currentWorkspace()
	reg := b.jailbreaksFor(ws)
	if reg == nil {
		return nil, errors.New("джейлбрейк не найден")
	}
	jb, ok := reg.Get(in.ID)
	if !ok {
		return nil, errors.New("джейлбрейк не найден")
	}
	if err := reg.Delete(jb.ID); err != nil {
		return nil, errors.New("не удалось удалить джейлбрейк: " + err.Error())
	}
	// An active jailbreak that was removed must not linger in the config.
	if err := b.opt.Cfg.Update(func(c *config.Config) {
		next := make([]string, 0, len(c.ActiveJailbreaks))
		for _, id := range c.ActiveJailbreaks {
			if id != jb.ID {
				next = append(next, id)
			}
		}
		c.ActiveJailbreaks = next
	}); err != nil {
		return nil, fmt.Errorf("не удалось обновить настройки: %v", err)
	}
	return map[string]any{"jailbreaks": b.jailbreaksListFor(ws), "config": b.uiConfig()}, nil
}

func (b *Backend) rpcJailbreaksToggle(payload json.RawMessage) (any, error) {
	var in struct {
		ID     string `json:"id"`
		Active *bool  `json:"active"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	b.ensureJailbreaks()
	ws := b.currentWorkspace()
	reg := b.jailbreaksFor(ws)
	if reg == nil {
		return nil, errors.New("джейлбрейк не найден")
	}
	jb, ok := reg.Get(in.ID)
	if !ok {
		return nil, errors.New("джейлбрейк не найден")
	}
	id := jb.ID
	if err := b.opt.Cfg.Update(func(c *config.Config) {
		has := false
		for _, cur := range c.ActiveJailbreaks {
			if cur == id {
				has = true
				break
			}
		}
		want := !has
		if in.Active != nil {
			want = *in.Active
		}
		next := make([]string, 0, len(c.ActiveJailbreaks)+1)
		for _, cur := range c.ActiveJailbreaks {
			if cur != id {
				next = append(next, cur)
			}
		}
		if want {
			next = append(next, id)
		}
		c.ActiveJailbreaks = next
	}); err != nil {
		return nil, fmt.Errorf("не удалось сохранить настройки: %v", err)
	}
	detail := b.jailbreakDetail(jb)
	return map[string]any{"jailbreaks": b.jailbreaksListFor(ws), "jailbreak": detail, "config": b.uiConfig()}, nil
}

// --- voice input ---------------------------------------------------------------

func (b *Backend) rpcVoiceStart(payload json.RawMessage) (any, error) {
	var in struct {
		Culture string `json:"culture"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if b.voice == nil {
		return nil, errors.New("голосовой ввод недоступен")
	}
	if err := b.voice.Start(in.Culture); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

func (b *Backend) rpcVoiceStop() (any, error) {
	if b.voice != nil {
		b.voice.Stop()
	}
	return map[string]any{"ok": true, "stopped": true}, nil
}

// --- app ------------------------------------------------------------------------

func (b *Backend) rpcOpenURL(payload json.RawMessage) (any, error) {
	var in struct {
		URL string `json:"url"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(in.URL)
	if len(raw) > 2048 {
		return nil, errors.New("слишком длинная ссылка")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("некорректная ссылка")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
	default:
		return nil, errors.New("поддерживаются только http, https и mailto")
	}
	open := b.opt.OpenURL
	if open == nil {
		open = OpenExternal
	}
	if err := open(raw); err != nil {
		return nil, fmt.Errorf("не удалось открыть ссылку: %v", err)
	}
	return map[string]any{"ok": true}, nil
}

func (b *Backend) rpcOpenWorkspace() (any, error) {
	open := b.opt.OpenPath
	if open == nil {
		open = OpenExternal
	}
	if err := open(b.currentWorkspace()); err != nil {
		return nil, fmt.Errorf("не удалось открыть папку: %v", err)
	}
	return map[string]any{"ok": true}, nil
}

// applyWorkspace changes the project folder of the open chat only. A draft
// remembers the chosen folder for the next chat; an existing session stores its
// own workspace, so other chats (including ones with an agent loop still
// running in another folder) are not touched. The current chat stays open.
func (b *Backend) applyWorkspace(path string) (map[string]any, error) {
	raw := strings.TrimSpace(path)
	if raw == "" {
		return nil, errors.New("папка не найдена")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть папку: %v", err)
	}
	st, statErr := os.Stat(abs)
	if statErr != nil || !st.IsDir() {
		return nil, errors.New("папка не найдена: " + abs)
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, errors.New("приложение закрывается")
	}
	if b.currentID == "" {
		b.draftWorkspace = abs
	} else {
		id := b.currentID
		if b.opt.Mgr != nil {
			if b.opt.Mgr.Live(id).Running {
				b.mu.Unlock()
				return nil, errors.New("дождитесь завершения ответа в этом чате, чтобы сменить его папку проекта")
			}
			if _, err := b.opt.Mgr.UpdateSession(id, func(s *store.Session) error {
				s.Workspace = abs
				return nil
			}); err != nil {
				b.mu.Unlock()
				return nil, fmt.Errorf("не удалось сменить папку проекта: %v", err)
			}
		} else if sess, err := b.opt.Store.Get(id); err == nil {
			sess.Workspace = abs
			if err := b.opt.Store.Save(sess); err != nil {
				b.mu.Unlock()
				return nil, fmt.Errorf("не удалось сменить папку проекта: %v", err)
			}
		} else {
			b.mu.Unlock()
			return nil, errors.New("сессия не найдена")
		}
	}
	ws := b.currentWorkspaceLocked()
	cur := b.currentViewLocked()
	resp := map[string]any{
		"ok":         true,
		"path":       abs,
		"app":        b.appInfoLocked(),
		"skills":     b.skillsListFor(ws),
		"jailbreaks": b.jailbreaksListFor(ws),
		"sessions":   b.opt.Store.List(),
		"current":    cur,
	}
	b.mu.Unlock()
	return resp, nil
}

func (b *Backend) rpcWindowControl(payload json.RawMessage) (any, error) {
	var in struct {
		Action string `json:"action"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	if b.opt.WindowControl == nil {
		return nil, errors.New("управление окном недоступно на этой платформе")
	}
	switch {
	case in.Action == "minimize" || in.Action == "toggle_maximize" || in.Action == "close" || in.Action == "drag" || in.Action == "state":
	case strings.HasPrefix(in.Action, "resize:"):
		edge := strings.TrimPrefix(in.Action, "resize:")
		switch edge {
		case "n", "s", "e", "w", "ne", "nw", "se", "sw":
		default:
			return nil, errors.New("неизвестное действие окна")
		}
	default:
		return nil, errors.New("неизвестное действие окна")
	}
	maximized, err := b.opt.WindowControl(in.Action)
	if err != nil {
		return nil, fmt.Errorf("не удалось управлять окном: %v", err)
	}
	return map[string]any{"ok": true, "maximized": maximized}, nil
}

func (b *Backend) rpcSetWorkspace(payload json.RawMessage) (any, error) {
	var in struct {
		Path string `json:"path"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	return b.applyWorkspace(in.Path)
}

type browseDir struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type browsePlace struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

type dirListing struct {
	Path   string        `json:"path"`
	Name   string        `json:"name"`
	Parent string        `json:"parent"`
	IsRoot bool          `json:"is_root"`
	Dirs   []browseDir   `json:"dirs"`
	Roots  []browseDir   `json:"roots"`
	Places []browsePlace `json:"places"`
}

func (b *Backend) browsePlaces() []browsePlace {
	out := []browsePlace{}
	home, _ := os.UserHomeDir()
	if home == "" {
		return out
	}
	add := func(id, p string) {
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			out = append(out, browsePlace{ID: id, Path: p})
		}
	}
	add("home", home)
	add("desktop", filepath.Join(home, "Desktop"))
	add("documents", filepath.Join(home, "Documents"))
	add("downloads", filepath.Join(home, "Downloads"))
	add("pictures", filepath.Join(home, "Pictures"))
	return out
}

func (b *Backend) rpcListDirs(payload json.RawMessage) (any, error) {
	var in struct {
		Path string `json:"path"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	res := dirListing{
		Dirs:   []browseDir{},
		Roots:  listDriveRoots(),
		Places: b.browsePlaces(),
	}
	raw := strings.TrimSpace(in.Path)
	if raw == "" {
		return res, nil
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return nil, errors.New("папка не найдена")
	}
	st, statErr := os.Stat(abs)
	if statErr != nil || !st.IsDir() {
		return nil, errors.New("папка не найдена: " + abs)
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, fmt.Errorf("нет доступа к папке: %v", err)
	}
	for _, e := range entries {
		isDir := e.IsDir()
		if !isDir && e.Type()&os.ModeSymlink != 0 {
			if fi, serr := os.Stat(filepath.Join(abs, e.Name())); serr == nil && fi.IsDir() {
				isDir = true
			}
		}
		if !isDir {
			continue
		}
		res.Dirs = append(res.Dirs, browseDir{Name: e.Name(), Path: filepath.Join(abs, e.Name())})
	}
	res.Path = abs
	res.Name = baseName(abs)
	parent := filepath.Dir(abs)
	if parent == abs {
		res.IsRoot = true
	} else {
		res.Parent = parent
	}
	return res, nil
}

func validFolderName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	if len([]rune(name)) > 255 {
		return false
	}
	for _, r := range name {
		if r < 0x20 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return false
		}
	}
	base := strings.ToUpper(name)
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	switch base {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return false
	}
	return true
}

func (b *Backend) rpcCreateDir(payload json.RawMessage) (any, error) {
	var in struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := decodePayload(payload, &in); err != nil {
		return nil, err
	}
	rawParent := strings.TrimSpace(in.Path)
	if rawParent == "" {
		return nil, errors.New("папка не найдена")
	}
	parent, err := filepath.Abs(rawParent)
	if err != nil {
		return nil, errors.New("папка не найдена")
	}
	st, statErr := os.Stat(parent)
	if statErr != nil || !st.IsDir() {
		return nil, errors.New("папка не найдена: " + parent)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, errors.New("укажите имя папки")
	}
	if !validFolderName(name) {
		return nil, errors.New("некорректное имя папки")
	}
	target := filepath.Join(parent, name)
	if _, statErr := os.Stat(target); statErr == nil {
		return nil, errors.New("папка уже существует")
	}
	if err := os.Mkdir(target, 0o755); err != nil {
		if os.IsExist(err) {
			return nil, errors.New("папка уже существует")
		}
		if os.IsNotExist(err) {
			return nil, errors.New("папка не найдена: " + parent)
		}
		return nil, fmt.Errorf("не удалось создать папку: %v", err)
	}
	return map[string]any{"path": target, "name": name}, nil
}

// ---------------------------------------------------------------------------
// Agent event pump
// ---------------------------------------------------------------------------

type wireEvent struct {
	Type       string            `json:"type"`
	Seq        int64             `json:"seq"`
	SessionID  string            `json:"session_id"`
	Running    *bool             `json:"running,omitempty"`
	Partial    *agent.Partial    `json:"partial,omitempty"`
	Approvals  *[]agent.Approval `json:"approvals,omitempty"`
	Session    *store.Session    `json:"session,omitempty"`
	Index      *int              `json:"index,omitempty"`
	Message    *llm.Msg          `json:"message,omitempty"`
	Reset      bool              `json:"reset,omitempty"`
	Delta      string            `json:"delta,omitempty"`
	Title      string            `json:"title,omitempty"`
	Name       string            `json:"name,omitempty"`
	CallID     string            `json:"call_id,omitempty"`
	Args       string            `json:"args,omitempty"`
	Summary    string            `json:"summary,omitempty"`
	Approval   *agent.Approval   `json:"approval,omitempty"`
	ApprovalID string            `json:"approval_id,omitempty"`
	Decision   string            `json:"decision,omitempty"`
	OK         bool              `json:"ok,omitempty"`
	Output     string            `json:"output,omitempty"`
	Meta       map[string]any    `json:"meta,omitempty"`
	DurationMs int64             `json:"duration_ms,omitempty"`
	In         int               `json:"in,omitempty"`
	Out        int               `json:"out,omitempty"`
	Cached     int               `json:"cached,omitempty"`
	Attempt    int               `json:"attempt,omitempty"`
	MaxAttempt int               `json:"max_attempts,omitempty"`
	WaitMs     int64             `json:"wait_ms,omitempty"`
	Error      string            `json:"error,omitempty"`
	Cancelled  bool              `json:"cancelled,omitempty"`
}

func boolPtr(v bool) *bool { return &v }

func toWireEvent(ev agent.Event) wireEvent {
	w := wireEvent{Type: ev.Type, Seq: ev.Seq, SessionID: ev.SessionID}
	switch ev.Type {
	case "sync":
		w.Running = boolPtr(ev.Running)
		w.Partial = ev.Partial
		a := ev.Approvals
		if a == nil {
			a = []agent.Approval{}
		}
		w.Approvals = &a
		w.Session = ev.Session
	case "run_start":
		w.Running = boolPtr(true)
	case "done":
		w.Running = boolPtr(false)
		w.Cancelled = ev.Cancelled
	case "text_delta", "reasoning_delta":
		w.Delta = ev.Delta
	case "tool_hint":
		w.Name = ev.Name
	case "message":
		idx := ev.Index
		w.Index = &idx
		w.Message = ev.Message
		w.Reset = ev.Reset
		w.Title = ev.Title
	case "tool_start":
		w.CallID, w.Name, w.Args, w.Summary = ev.CallID, ev.Name, ev.Args, ev.Summary
	case "approval_request":
		w.Approval = ev.Approval
		if ev.Approval != nil {
			w.CallID = ev.Approval.CallID
		}
	case "approval_resolved":
		w.ApprovalID, w.Decision = ev.ApprovalID, ev.Decision
	case "tool_end":
		w.CallID, w.OK, w.Output, w.Meta, w.DurationMs = ev.CallID, ev.OK, ev.Output, ev.Meta, ev.DurationMs
	case "usage":
		w.In, w.Out, w.Cached = ev.In, ev.Out, ev.Cached
	case "retry":
		w.Attempt, w.MaxAttempt, w.WaitMs, w.Error = ev.Attempt, ev.MaxAttempt, ev.WaitMs, ev.Error
	case "error":
		w.Error = ev.Error
	}
	return w
}

func (b *Backend) isCurrent(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.currentID == id
}

func (b *Backend) pump(id string, ch chan agent.Event) {
	for ev := range ch {
		b.push(map[string]any{"type": "agent", "event": toWireEvent(ev)})
		switch ev.Type {
		case "message":
			b.push(map[string]any{"type": "sessions", "sessions": b.opt.Store.List()})
			b.push(map[string]any{"type": "config", "config": b.uiConfig()})
			if ev.Title != "" && b.isCurrent(id) {
				b.updateTitle(ev.Title)
			}
		case "done":
			b.push(map[string]any{"type": "sessions", "sessions": b.opt.Store.List()})
			b.push(map[string]any{"type": "config", "config": b.uiConfig()})
		}
	}
}
