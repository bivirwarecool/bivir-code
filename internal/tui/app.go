package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"bivir.local/code/internal/agent"
	"bivir.local/code/internal/config"
	"bivir.local/code/internal/llm"
	"bivir.local/code/internal/skills"
	"bivir.local/code/internal/store"
)

// Options carries the dependencies the TUI needs.
type Options struct {
	Version string
	Root    string
	DataDir string
	Cfg     *config.Store
	Store   *store.Store
	Skills  *skills.Registry
	Mgr     *agent.Manager
}

type overlayKind int

const (
	ovNone overlayKind = iota
	ovModel
	ovThemes
	ovSettings
	ovPalette
	ovSkillView
	ovApproval
	ovHelp
	ovConfirm
)

// ProviderInfo is the merged view of a provider catalog entry and user config.
type ProviderInfo struct {
	Preset     llm.Preset
	Name       string // display name ("custom" is named after its Base URL host)
	Configured bool
	KeySource  string
	HasKey     bool
	BaseURL    string
	Models     []string
	Err        string
}

type paletteItem struct {
	icon  string
	label string
	hint  string
	run   func() tea.Cmd
}

// toolState is the UI-side state of one tool call.
type toolState struct {
	name, args, summary string
	status              string
	output              string
	meta                map[string]any
	duration            int64
}

type skillEditor struct {
	nameInput textinput.Model
	descInput textinput.Model
	content   textarea.Model
	scope     int // 0 workspace, 1 personal
	field     int // 0 name, 1 description, 2 scope, 3 instructions
	err       string
}

// App is the bubbletea model for the whole interface.
type App struct {
	opt           Options
	width, height int
	profile       termenv.Profile
	theme         *Theme
	savedTheme    string

	conf       config.Config
	providers  []ProviderInfo
	modelCache map[string][]string
	modelErr   map[string]string
	fetching   map[string]bool
	sessions   []store.Summary
	skillsList []skills.Skill

	// Active session state
	sess      *store.Session
	messages  []llm.Msg
	running   bool
	live      agent.Partial
	approvals []agent.Approval
	tools     map[string]*toolState
	usage     llm.Usage
	lastSeq   int64

	events       chan agent.Event
	cancelEvents func()

	// Transcript viewport
	scrollFromBottom int
	verbose          bool

	input textarea.Model

	sidebarOpen bool
	sidebarInit bool
	sbScroll    int

	overlay overlayKind

	mpProvider string
	mpSearch   textinput.Model
	mpCursor   int
	mpList     []string
	mpCustomOK bool

	thCursor       int
	thFromSettings bool

	palInput  textinput.Model
	palItems  []paletteItem
	palCursor int

	provInit     bool
	setTab       int
	provIdx      int
	provSide     int // 0 = provider list, 1 = form
	provField    int // 0 key, 1 base URL, 2 save, 3 test
	keyInput     textinput.Model
	urlInput     textinput.Model
	testState    string
	testMsg      string
	skillsIdx    int
	skillConfirm string
	editor       *skillEditor
	behaviorIdx  int

	svSkill   skills.Skill
	svContent string
	svFiles   []string
	svScroll  int
	svReturn  overlayKind

	aprCursor int

	confirmAction string

	toast     string
	toastKind string
	toastSeq  int
	frame     int

	chatCache *chatCache

	initialCmd tea.Cmd
}

// New creates the application model.
func New(opts Options) *App {
	a := &App{
		opt:        opts,
		profile:    termenv.ColorProfile(),
		modelCache: map[string][]string{},
		modelErr:   map[string]string{},
		fetching:   map[string]bool{},
		tools:      map[string]*toolState{},
	}
	a.conf = opts.Cfg.Get()
	a.theme = ThemeByID(a.conf.Theme)
	a.savedTheme = a.theme.ID
	a.thCursor = ThemeIndex(a.theme.ID)
	a.rebuildProviders()
	a.sessions = opts.Store.List()
	a.skillsList = opts.Skills.List()

	ta := textarea.New()
	ta.Prompt = ""
	ta.ShowLineNumbers = false
	ta.CharLimit = 0
	ta.MaxHeight = 8
	ta.MaxWidth = 500
	ta.Placeholder = "Ask bivir to build, fix, or explain…"
	ta.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("alt+enter", "ctrl+j"))
	ta.SetHeight(1)
	ta.Cursor.SetMode(cursor.CursorStatic)
	ta.Focus()
	a.input = ta

	a.palInput = textinput.New()
	a.palInput.Prompt = "› "
	a.palInput.Placeholder = "Type a command…"
	a.palInput.CharLimit = 120
	a.mpSearch = textinput.New()
	a.mpSearch.Prompt = ""
	a.mpSearch.Placeholder = "Search models, or type a custom model id…"
	a.mpSearch.CharLimit = 120
	a.keyInput = textinput.New()
	a.keyInput.Prompt = ""
	a.keyInput.EchoMode = textinput.EchoPassword
	a.keyInput.EchoCharacter = '•'
	a.keyInput.CharLimit = 400
	a.keyInput.Cursor.SetMode(cursor.CursorStatic)
	a.urlInput = textinput.New()
	a.urlInput.Prompt = ""
	a.urlInput.CharLimit = 400
	a.urlInput.Cursor.SetMode(cursor.CursorStatic)
	for _, in := range []*textinput.Model{&a.palInput, &a.mpSearch} {
		in.Cursor.SetMode(cursor.CursorStatic)
	}
	a.styleInputs()

	if len(a.sessions) > 0 {
		a.initialCmd = a.openSession(a.sessions[0].ID, false)
	} else {
		a.startDraft()
	}
	return a
}

// Init implements tea.Model.
func (a *App) Init() tea.Cmd { return a.initialCmd }

// update state accessors -----------------------------------------------------

func (a *App) sessionID() string {
	if a.sess == nil {
		return ""
	}
	return a.sess.ID
}

func (a *App) root() string { return a.opt.Root }

func baseName(p string) string {
	p = strings.TrimRight(p, `\/`)
	if p == "" {
		return p
	}
	b := filepath.Base(p)
	if b == "." || b == string(filepath.Separator) {
		return p
	}
	return b
}

func fmtTokens(n int) string {
	switch {
	case n >= 1000000:
		return fmt.Sprintf("%.1fM", float64(n)/1000000)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprintf("%d", n)
}

func modeLabel(mode string) string {
	switch mode {
	case "auto":
		return "auto-approve tools"
	case "readonly":
		return "read-only mode"
	}
	return "changes need approval"
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func (a *App) resizeInput() {
	cw := a.chatW()
	inner := cw - 4 // border (2) + horizontal padding (2)
	if inner < 10 {
		inner = 10
	}
	a.input.SetWidth(inner)
	h := a.input.LineCount()
	if h < 1 {
		h = 1
	}
	if h > 8 {
		h = 8
	}
	a.input.SetHeight(h)
}

func (a *App) sidebarW() int {
	if !a.sidebarOpen || a.width < 76 {
		return 0
	}
	if a.width >= 116 {
		return 28
	}
	return 24
}

func (a *App) mainW() int { return a.width - a.sidebarW() }

func (a *App) chatW() int {
	mw := a.mainW()
	cw := mw - 4
	if cw > 108 {
		cw = 108
	}
	if cw < 20 {
		cw = maxInt(16, mw-2)
	}
	return cw
}

func (a *App) chatLeft() int {
	l := (a.mainW() - a.chatW()) / 2
	if l < 0 {
		l = 0
	}
	// leave room for the sidebar: chatLeft is relative to main column
	return l
}

func (a *App) topbarHeight() int { return 2 }

func (a *App) composerHeight() int {
	h := a.input.Height() + 3
	return h
}

// providers ------------------------------------------------------------------

func (a *App) rebuildProviders() {
	a.providers = a.providers[:0]
	for _, p := range llm.Presets() {
		pc := a.conf.Providers[p.ID]
		base, key, src := llm.ResolveConfig(p, pc)
		live := a.modelCache[p.ID]
		models := llm.MergeModels(p.Models, pc.Models, live)
		configured := false
		switch {
		case p.Local:
			configured = true
		case p.NeedsKey:
			configured = key != ""
		default:
			configured = base != ""
		}
		a.providers = append(a.providers, ProviderInfo{
			Preset: p, Name: llm.DisplayName(p, pc), Configured: configured, KeySource: src, HasKey: key != "",
			BaseURL: base, Models: models, Err: a.modelErr[p.ID],
		})
	}
}

func (a *App) providerByID(id string) *ProviderInfo {
	for i := range a.providers {
		if a.providers[i].Preset.ID == id {
			return &a.providers[i]
		}
	}
	return nil
}

func (a *App) currentProvider() string {
	if a.sess != nil && a.sess.Provider != "" {
		return a.sess.Provider
	}
	return a.conf.DefaultProvider
}

func (a *App) currentProviderInfo() *ProviderInfo { return a.providerByID(a.currentProvider()) }

func (a *App) modelOf() string {
	if a.sess != nil && a.sess.Model != "" {
		return a.sess.Model
	}
	if a.currentProvider() == a.conf.DefaultProvider {
		return a.conf.DefaultModel
	}
	if p := a.currentProviderInfo(); p != nil && len(p.Models) > 0 {
		return p.Models[0]
	}
	return ""
}

// theme & inputs ---------------------------------------------------------------

func (a *App) styleInputs() {
	t := a.theme
	ta := &a.input
	ta.FocusedStyle.Base = st(t.Text, "")
	ta.FocusedStyle.Text = st(t.Text, "")
	ta.FocusedStyle.CursorLine = st(t.Text, "")
	ta.FocusedStyle.Placeholder = st(t.Faint, "")
	ta.FocusedStyle.EndOfBuffer = st(t.Text, "")
	ta.FocusedStyle.Prompt = st(t.Accent, "")
	ta.Cursor.Style = lipgloss.NewStyle().Foreground(lipgloss.Color(t.Accent))
	ta.BlurredStyle = ta.FocusedStyle

	for _, in := range []*textinput.Model{&a.palInput, &a.mpSearch, &a.keyInput, &a.urlInput} {
		in.TextStyle = st(t.Text, "")
		in.PlaceholderStyle = st(t.Faint, "")
		in.PromptStyle = st(t.Accent, "")
		in.CompletionStyle = st(t.Muted, "")
		in.Cursor.Style = lipgloss.NewStyle().Foreground(lipgloss.Color(t.Accent))
	}
	if a.editor != nil {
		a.styleEditor()
	}
}

func (a *App) styleEditor() {
	if a.editor == nil {
		return
	}
	t := a.theme
	a.editor.nameInput.TextStyle = st(t.Text, "")
	a.editor.nameInput.PlaceholderStyle = st(t.Faint, "")
	a.editor.nameInput.PromptStyle = st(t.Accent, "")
	a.editor.descInput.TextStyle = st(t.Text, "")
	a.editor.descInput.PlaceholderStyle = st(t.Faint, "")
	a.editor.descInput.PromptStyle = st(t.Accent, "")
	ct := &a.editor.content
	ct.FocusedStyle.Base = st(t.Text, "")
	ct.FocusedStyle.Text = st(t.Text, "")
	ct.FocusedStyle.CursorLine = st(t.Text, "")
	ct.FocusedStyle.Placeholder = st(t.Faint, "")
	ct.FocusedStyle.EndOfBuffer = st(t.Text, "")
	ct.FocusedStyle.Prompt = st(t.Accent, "")
	ct.Cursor.Style = lipgloss.NewStyle().Foreground(lipgloss.Color(t.Accent))
	ct.BlurredStyle = ct.FocusedStyle
}

func (a *App) applyTheme(t *Theme) {
	a.theme = t
	a.styleInputs()
	a.invalidateChat()
}

// toast -------------------------------------------------------------------------

func (a *App) toastMsg(msg, kind string) tea.Cmd {
	a.toastSeq++
	a.toast = msg
	a.toastKind = kind
	return expireToastCmd(a.toastSeq, 3800*time.Millisecond)
}

// sessions ----------------------------------------------------------------------

func (a *App) cancelSub() {
	if a.cancelEvents != nil {
		a.cancelEvents()
		a.cancelEvents = nil
	}
	a.events = nil
}

func (a *App) startDraft() {
	a.cancelSub()
	a.sess = &store.Session{
		Provider: a.conf.DefaultProvider, Model: a.conf.DefaultModel,
		Workspace: a.root(), Messages: []llm.Msg{},
	}
	a.messages = nil
	a.tools = map[string]*toolState{}
	a.running = false
	a.live = agent.Partial{}
	a.approvals = nil
	a.usage = llm.Usage{}
	a.lastSeq = 0
	a.scrollFromBottom = 0
	a.overlay = ovNone
	a.input.Reset()
	a.resizeInput()
}

func (a *App) subscribe(id string) tea.Cmd {
	a.cancelSub()
	ch, syncEv, cancel, err := a.opt.Mgr.Subscribe(id)
	if err != nil {
		return a.toastMsg("Cannot open session: "+err.Error(), "err")
	}
	a.events = ch
	a.cancelEvents = cancel
	a.lastSeq = 0
	a.applyEvent(syncEv)
	return waitEvent(ch)
}

func (a *App) openSession(id string, _ bool) tea.Cmd {
	sess, err := a.opt.Store.Get(id)
	if err != nil {
		return a.toastMsg("Session not found", "err")
	}
	a.cancelSub()
	a.sess = sess
	a.messages = append([]llm.Msg{}, sess.Messages...)
	a.sess.Messages = a.messages
	a.tools = map[string]*toolState{}
	a.live = agent.Partial{}
	a.approvals = nil
	a.usage = sess.Usage
	a.running = false
	a.lastSeq = 0
	a.scrollFromBottom = 0
	a.overlay = ovNone
	a.input.Reset()
	a.resizeInput()
	return a.subscribe(id)
}

func (a *App) newSession() tea.Cmd {
	a.startDraft()
	return nil
}

func (a *App) stepSession(dir int) tea.Cmd {
	if len(a.sessions) == 0 {
		return nil
	}
	idx := -1
	for i, s := range a.sessions {
		if s.ID == a.sessionID() {
			idx = i
			break
		}
	}
	next := idx + dir
	if idx == -1 {
		next = 0
	}
	if next < 0 {
		next = 0
	}
	if next >= len(a.sessions) {
		next = len(a.sessions) - 1
	}
	if a.sessions[next].ID == a.sessionID() {
		return nil
	}
	return a.openSession(a.sessions[next].ID, true)
}

func (a *App) sendCurrent() tea.Cmd {
	text := strings.TrimSpace(a.input.Value())
	if text == "" {
		return nil
	}
	if a.sess == nil {
		a.startDraft()
	}
	var cmds []tea.Cmd
	if a.sess.ID == "" {
		now := time.Now().UnixMilli()
		sess := &store.Session{
			ID: store.NewID("ses"), Title: "New session", CreatedAt: now, UpdatedAt: now,
			Provider: a.sess.Provider, Model: a.sess.Model, Workspace: a.root(),
			Messages: []llm.Msg{}, Skills: append([]string(nil), a.sess.Skills...),
		}
		if err := a.opt.Store.Save(sess); err != nil {
			return a.toastMsg("Cannot create session: "+err.Error(), "err")
		}
		a.sess = sess
		a.messages = sess.Messages
		cmds = append(cmds, a.subscribe(sess.ID))
	}
	a.input.Reset()
	a.resizeInput()
	if err := a.opt.Mgr.Start(a.sess.ID, text); err != nil {
		cmds = append(cmds, a.toastMsg(err.Error(), "err"))
	}
	return tea.Batch(cmds...)
}

func (a *App) stopRun() tea.Cmd {
	if a.sess != nil && a.sess.ID != "" && a.running {
		a.opt.Mgr.Cancel(a.sess.ID)
		return a.toastMsg("Stopping…", "info")
	}
	return nil
}

func (a *App) updateSessionSummary(sess *store.Session) {
	for i := range a.sessions {
		if a.sessions[i].ID == sess.ID {
			a.sessions[i].Title = sess.Title
			a.sessions[i].Provider = sess.Provider
			a.sessions[i].Model = sess.Model
			a.sessions[i].UpdatedAt = sess.UpdatedAt
			return
		}
	}
	a.sessions = append([]store.Summary{{
		ID: sess.ID, Title: sess.Title, CreatedAt: sess.CreatedAt, UpdatedAt: sess.UpdatedAt,
		Provider: sess.Provider, Model: sess.Model, MessageCount: len(sess.Messages),
	}}, a.sessions...)
}

// agent events ------------------------------------------------------------------

func (a *App) toolState(id string) *toolState {
	st, ok := a.tools[id]
	if !ok {
		st = &toolState{}
		a.tools[id] = st
	}
	return st
}

func statusFromToolMsg(m llm.Msg) string {
	if metaBool(m.Meta, "error") {
		return "error"
	}
	if metaBool(m.Meta, "denied") {
		return "denied"
	}
	if metaBool(m.Meta, "cancelled") {
		return "cancelled"
	}
	if code, ok := metaInt(m.Meta, "exit_code"); ok && code != 0 {
		return "error"
	}
	return "done"
}

func (a *App) rebuildTools() {
	a.tools = map[string]*toolState{}
	for _, m := range a.messages {
		switch m.Role {
		case "assistant":
			for _, tc := range m.ToolCalls {
				a.tools[tc.ID] = &toolState{
					name: tc.Name, args: tc.Args, summary: agent.ToolSummary(tc.Name, tc.Args), status: "queued",
				}
			}
		case "tool":
			st := a.toolState(m.ToolCallID)
			if m.ToolName != "" {
				st.name = m.ToolName
			}
			st.output = m.Content
			st.meta = m.Meta
			st.duration = m.DurationMs
			st.status = statusFromToolMsg(m)
		}
	}
	for _, ap := range a.approvals {
		st := a.toolState(ap.CallID)
		st.name = ap.Name
		st.args = ap.Args
		st.summary = ap.Summary
		st.status = "approval"
	}
	if a.running {
		for _, st := range a.tools {
			if st.status == "queued" {
				st.status = "running"
			}
		}
	}
}

func removeApproval(list []agent.Approval, id string) []agent.Approval {
	out := list[:0]
	for _, ap := range list {
		if ap.ID != id {
			out = append(out, ap)
		}
	}
	return out
}

func (a *App) applyEvent(ev agent.Event) {
	if ev.Seq != 0 {
		if ev.Seq <= a.lastSeq {
			return
		}
		a.lastSeq = ev.Seq
	}
	switch ev.Type {
	case "sync":
		if ev.Session != nil {
			a.sess = ev.Session
			a.messages = append([]llm.Msg{}, ev.Session.Messages...)
			a.sess.Messages = a.messages
			a.tools = map[string]*toolState{}
		}
		a.running = ev.Running
		if ev.Partial != nil {
			a.live = *ev.Partial
		} else {
			a.live = agent.Partial{}
		}
		if ev.Approvals != nil {
			a.approvals = ev.Approvals
		} else {
			a.approvals = nil
		}
		a.rebuildTools()
		if a.running {
			a.ensureApprovalOverlay()
		}
	case "run_start":
		a.running = true
		a.live = agent.Partial{}
		a.approvals = nil
	case "text_delta":
		a.live.Text += ev.Delta
	case "reasoning_delta":
		a.live.Reasoning += ev.Delta
	case "tool_hint":
		found := false
		for _, n := range a.live.Tools {
			if n == ev.Name {
				found = true
				break
			}
		}
		if !found {
			a.live.Tools = append(a.live.Tools, ev.Name)
		}
	case "message":
		if ev.Message != nil {
			m := *ev.Message
			if ev.Index >= 0 {
				for len(a.messages) < ev.Index {
					a.messages = append(a.messages, llm.Msg{})
				}
				if len(a.messages) == ev.Index {
					a.messages = append(a.messages, m)
				} else {
					a.messages[ev.Index] = m
				}
				if a.sess != nil {
					a.sess.Messages = a.messages
				}
			}
			if m.Role == "tool" {
				st := a.toolState(m.ToolCallID)
				if m.ToolName != "" {
					st.name = m.ToolName
				}
				if st.output == "" {
					st.output = m.Content
				}
				if m.Meta != nil && st.meta == nil {
					st.meta = m.Meta
				}
				if m.DurationMs > 0 && st.duration == 0 {
					st.duration = m.DurationMs
				}
			}
		}
		if ev.Reset {
			a.live = agent.Partial{}
		}
		if ev.Title != "" && a.sess != nil {
			a.sess.Title = ev.Title
			a.updateSessionSummary(a.sess)
		}
	case "tool_start":
		st := a.toolState(ev.CallID)
		st.name = ev.Name
		st.args = ev.Args
		st.summary = ev.Summary
		st.status = "running"
	case "approval_request":
		if ev.Approval != nil {
			a.approvals = append(a.approvals, *ev.Approval)
			st := a.toolState(ev.Approval.CallID)
			st.name = ev.Approval.Name
			st.args = ev.Approval.Args
			st.summary = ev.Approval.Summary
			st.status = "approval"
			a.ensureApprovalOverlay()
		}
	case "approval_resolved":
		callID := ""
		for _, ap := range a.approvals {
			if ap.ID == ev.ApprovalID {
				callID = ap.CallID
			}
		}
		a.approvals = removeApproval(a.approvals, ev.ApprovalID)
		if ev.Decision == "always" {
			// "Always allow" was persisted by the agent; refresh our config mirror.
			a.conf = a.opt.Cfg.Get()
			a.rebuildProviders()
		}
		if st, ok := a.tools[callID]; ok {
			if ev.Decision == "deny" || ev.Decision == "" {
				st.status = "denied"
			} else {
				st.status = "running"
			}
		}
		if a.overlay == ovApproval {
			if len(a.approvals) > 0 {
				a.aprCursor = 2
			} else {
				a.closeOverlay()
			}
		}
	case "tool_end":
		st := a.toolState(ev.CallID)
		st.output = ev.Output
		st.meta = ev.Meta
		st.duration = ev.DurationMs
		switch {
		case ev.OK:
			st.status = "done"
		case metaBool(ev.Meta, "denied"):
			st.status = "denied"
		case metaBool(ev.Meta, "cancelled"):
			st.status = "cancelled"
		default:
			st.status = "error"
		}
	case "usage":
		a.usage = llm.Usage{Input: ev.In, Output: ev.Out}
		if a.sess != nil {
			a.sess.Usage = a.usage
		}
	case "done":
		a.running = false
		a.live = agent.Partial{}
		a.approvals = nil
		if a.overlay == ovApproval {
			a.closeOverlay()
		}
	}
}

// ensureApprovalOverlay opens the approval modal when a request is pending.
func (a *App) ensureApprovalOverlay() {
	if len(a.approvals) == 0 {
		return
	}
	if a.overlay == ovNone || a.overlay == ovApproval {
		a.overlay = ovApproval
		a.aprCursor = 2 // default to Deny; y / a allow directly
	}
}

// ---------------------------------------------------------------------------
// Update
// ---------------------------------------------------------------------------

// Update implements tea.Model.
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
		if !a.sidebarInit {
			a.sidebarInit = true
			a.sidebarOpen = msg.Width >= 104
			a.resizeInput()
		}
		a.resizeInput()
		return a, nil

	case tea.KeyMsg:
		if cmd, handled := a.handleKey(msg); handled {
			return a, cmd
		}

	case agent.Event:
		if a.events != nil && msg.SessionID == a.sessionID() {
			a.applyEvent(msg)
			cmds = append(cmds, waitEvent(a.events))
			if msg.Type == "done" {
				cmds = append(cmds, loadSessionsCmd(a.opt.Store), loadSkillsCmd(a.opt.Skills))
			}
		} else if a.events != nil {
			cmds = append(cmds, waitEvent(a.events))
		}
		return a, tea.Batch(cmds...)

	case eventsClosedMsg:
		return a, nil

	case sessionsLoadedMsg:
		a.sessions = msg.sessions
		return a, nil

	case skillsLoadedMsg:
		a.skillsList = msg.skills
		return a, nil

	case modelsFetchedMsg:
		a.fetching[msg.provider] = false
		if msg.err != nil {
			a.modelErr[msg.provider] = msg.err.Error()
		} else {
			delete(a.modelErr, msg.provider)
			a.modelCache[msg.provider] = msg.models
		}
		a.rebuildProviders()
		if a.overlay == ovModel && a.mpProvider == msg.provider {
			a.rebuildModelList()
		}
		if a.overlay == ovSettings && a.setTab == 0 && a.providerByID(a.settingsProviderID()) != nil && a.settingsProviderID() == msg.provider && a.testState == "loading" {
			if msg.err != nil {
				a.testState = "err"
				a.testMsg = msg.err.Error()
			} else {
				a.testState = "ok"
				a.testMsg = fmt.Sprintf("Connected — %d models available", len(msg.models))
			}
		}
		return a, nil

	case toastExpiredMsg:
		if msg.seq == a.toastSeq {
			a.toast = ""
		}
		return a, nil

	case spinnerTickMsg:
		a.frame++
		if a.running {
			return a, spinnerTickCmd()
		}
		return a, nil
	}

	// Route remaining messages (typing, paste, cursor blink) to the focused input.
	if a.overlay == ovNone {
		var cmd tea.Cmd
		a.input, cmd = a.input.Update(msg)
		a.resizeInput()
		cmds = append(cmds, cmd)
	} else {
		cmds = append(cmds, a.updateOverlayInput(msg)...)
	}
	return a, tea.Batch(cmds...)
}

// handleKey processes global and overlay-level key presses. It returns
// handled=false when the key should go to the textarea.
func (a *App) handleKey(msg tea.KeyMsg) (tea.Cmd, bool) {
	key := msg.String()
	if key == "ctrl+c" {
		if a.sess != nil && a.sess.ID != "" {
			a.opt.Mgr.Cancel(a.sess.ID)
		}
		return tea.Quit, true
	}
	if a.overlay != ovNone {
		return a.handleOverlayKey(msg), true
	}
	switch key {
	case "ctrl+k":
		return a.openPalette(), true
	case "ctrl+p":
		return a.openModelPicker(), true
	case "ctrl+t":
		return a.openThemes(ovNone), true
	case "ctrl+,":
		return a.openSettings(0), true
	case "ctrl+b":
		if a.width >= 76 {
			a.sidebarOpen = !a.sidebarOpen
			a.resizeInput()
		}
		return nil, true
	case "ctrl+o":
		a.verbose = !a.verbose
		a.invalidateChat()
		return a.toastMsg("Details "+onOff(a.verbose), "info"), true
	case "alt+n":
		return a.newSession(), true
	case "alt+up":
		return a.stepSession(-1), true
	case "alt+down":
		return a.stepSession(1), true
	case "f1":
		a.openHelp()
		return nil, true
	case "pgup":
		a.scrollChat(a.chatViewHeight() - 2)
		return nil, true
	case "pgdown":
		a.scrollChat(-(a.chatViewHeight() - 2))
		return nil, true
	case "ctrl+home":
		a.scrollChat(1 << 30)
		return nil, true
	case "ctrl+end":
		a.scrollFromBottom = 0
		return nil, true
	case "esc":
		if a.running {
			return a.stopRun(), true
		}
		return nil, true
	case "enter":
		if a.running {
			return a.toastMsg("Still responding — press Esc to stop", "info"), true
		}
		return a.sendCurrent(), true
	}
	return nil, false
}

// scrollChat moves the transcript viewport; positive delta scrolls up (older).
func (a *App) scrollChat(delta int) {
	cw := a.chatW()
	total := len(a.chatContentLines(cw))
	viewH := a.chatViewHeight()
	maxScroll := maxInt(0, total-viewH)
	a.scrollFromBottom += delta
	if a.scrollFromBottom < 0 {
		a.scrollFromBottom = 0
	}
	if a.scrollFromBottom > maxScroll {
		a.scrollFromBottom = maxScroll
	}
}

// ---------------------------------------------------------------------------
// View
// ---------------------------------------------------------------------------

// View implements tea.Model.
func (a *App) View() string {
	if a.width <= 0 || a.height <= 0 {
		return ""
	}
	t := a.theme
	mw := a.mainW()
	var main []string
	main = append(main, a.topbarLines()...)
	main = append(main, a.chatViewLines()...)
	main = append(main, a.composerLines()...)
	main = append(main, a.hintLine())
	// Normalize to exactly height lines of width mw.
	for len(main) < a.height {
		main = append(main, paint("", t.BG, mw))
	}
	if len(main) > a.height {
		main = main[:a.height]
	}

	if sw := a.sidebarW(); sw > 0 {
		sb := a.sidebarLines(sw, a.height)
		for i := 0; i < a.height; i++ {
			if i < len(sb) {
				main[i] = sb[i] + main[i]
			}
		}
	}

	body := strings.Join(main, "\n")
	if a.overlay != ovNone {
		body = a.compositeOverlay(body)
	}
	return body
}

// ---------------------------------------------------------------------------
// Chrome: top bar, composer, hint line, sidebar
// ---------------------------------------------------------------------------

func (a *App) topbarLines() []string {
	t := a.theme
	mw := a.mainW()
	ws := baseName(a.root())
	left := fg(t.Accent, true, false, "◆") + " " + fg(t.Text, true, false, ws)

	prov := a.currentProviderInfo()
	provName := a.currentProvider()
	dotColor := t.Faint
	if prov != nil {
		provName = prov.Name
		if prov.Configured {
			dotColor = t.OK
		}
	}
	modelText := a.modelOf()
	if modelText == "" {
		modelText = "choose model"
	}
	right := ""
	if a.running {
		right += fg(t.Accent, false, false, a.spinner()) + " "
	}
	right += fg(dotColor, false, false, "●") + " " + fg(t.TextSub, false, false, provName) +
		fg(t.Faint, false, false, " / ") + fg(t.Text, false, false, truncate(modelText, 36))
	line := " " + lrLine(left, right+" ", mw-2) + " "
	sep := fg(t.Border, false, false, strings.Repeat("─", mw))
	return []string{paint(line, t.BG, mw), paint(sep, t.BG, mw)}
}

func (a *App) composerLines() []string {
	t := a.theme
	cw := a.chatW()
	inner := cw - 2
	if inner < 10 {
		inner = 10
	}
	borderColor := blend(t.BG, t.Accent, 0.42)
	border := func(s string) string { return fg(borderColor, false, false, s) }
	left := a.chatLeft()
	right := a.mainW() - cw - left
	marginL := paint("", t.BG, left)
	marginR := paint("", t.BG, maxInt(0, right))

	var out []string
	out = append(out, marginL+paint(border("╭"+strings.Repeat("─", inner)+"╮"), t.BG, cw)+marginR)

	tv := strings.Split(a.input.View(), "\n")
	for len(tv) < a.input.Height() {
		tv = append(tv, "")
	}
	if len(tv) > a.input.Height() {
		tv = tv[:a.input.Height()]
	}
	for _, ln := range tv {
		row := border("│") + " " + pad(ln, inner-2) + " " + border("│")
		out = append(out, marginL+paint(row, t.Panel2, cw)+marginR)
	}

	// Status row inside the composer
	var leftStr string
	if a.sess != nil && len(a.sess.Skills) > 0 {
		leftStr = fg(t.Accent, false, false, "◈ "+truncate(strings.Join(a.sess.Skills, ", "), maxInt(8, inner/2-14)))
	} else {
		leftStr = fg(t.Faint, false, false, modeLabel(a.conf.PermissionMode))
	}
	var rp []string
	if a.usage.Input+a.usage.Output > 0 {
		rp = append(rp, fg(t.Faint, false, false, fmt.Sprintf("↑%s ↓%s", fmtTokens(a.usage.Input), fmtTokens(a.usage.Output))))
	}
	if a.running {
		rp = append(rp, fg(t.Warn, false, false, "esc stop"))
	} else {
		rp = append(rp, fg(t.Faint, false, false, "enter send"))
	}
	status := lrLine(leftStr, strings.Join(rp, "  "), inner-4)
	row := border("│") + " " + pad(status, inner-2) + " " + border("│")
	out = append(out, marginL+paint(row, t.Panel2, cw)+marginR)
	out = append(out, marginL+paint(border("╰"+strings.Repeat("─", inner)+"╯"), t.BG, cw)+marginR)
	return out
}

func (a *App) hintLine() string {
	t := a.theme
	mw := a.mainW()
	var left, right string
	if a.toast != "" {
		color := t.TextSub
		switch a.toastKind {
		case "ok":
			color = t.OK
		case "err":
			color = t.Danger
		case "warn":
			color = t.Warn
		}
		left = fg(color, false, false, " "+truncate(a.toast, maxInt(10, mw-2)))
	} else if a.scrollFromBottom > 0 {
		left = " " + fg(t.Accent, false, false, fmt.Sprintf("scrolled up — %d lines below · PgDn to return", a.scrollFromBottom))
	} else {
		left = " " + fg(t.Faint, false, false, "Ctrl+K commands · Ctrl+P model · Ctrl+T theme · F1 help")
	}
	if a.toast != "" && a.scrollFromBottom > 0 {
		right = fg(t.Accent, false, false, fmt.Sprintf("%d lines below ", a.scrollFromBottom))
	} else {
		right = fg(t.Faint, false, false, "Ctrl+O details ")
	}
	return paint(lrLine(left, right, mw), t.BG, mw)
}

// sidebarLines renders the left column.
func (a *App) sidebarLines(w, h int) []string {
	t := a.theme
	bg := t.Panel
	blank := paint("", bg, w)
	row := func(s string) string { return paint(s, bg, w) }

	head := make([]string, 0, 8)
	head = append(head, blank)
	head = append(head, row(" "+fg(t.Accent, true, false, "◆")+" "+fg(t.Text, true, false, "bivir")+" "+fg(t.Muted, false, false, "code")))
	head = append(head, blank)
	newRow := " " + lrLine(fg(t.Accent, true, false, "+")+" "+fg(t.Text, false, false, "New session"), fg(t.Faint, false, false, "Alt N"), w-2)
	head = append(head, row(newRow))
	head = append(head, blank)

	foot := []string{
		blank,
		row(" " + fg(t.Border, false, false, strings.Repeat("─", w-2))),
		row(" " + fg(t.Muted, false, false, "◈") + " " + fg(t.TextSub, false, false, "Skills") + " " + fg(t.Faint, false, false, fmt.Sprintf("%d", len(a.skillsList)))),
		row(" " + fg(t.Muted, false, false, "⚙") + " " + fg(t.TextSub, false, false, "Settings") + " " + fg(t.Faint, false, false, "Ctrl+,")),
		row(" " + fg(t.Faint, false, false, "v"+a.opt.Version)),
	}
	avail := h - len(head) - len(foot)
	if avail < 1 {
		avail = 1
	}

	// Build session list rows: (text, isActive)
	type srow struct {
		text   string
		active bool
	}
	var list []srow
	now := time.Now()
	startOfToday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).UnixMilli()
	type group struct {
		name  string
		items []store.Summary
	}
	groups := []group{{"Today", nil}, {"Yesterday", nil}, {"Previous 7 days", nil}, {"Older", nil}}
	for _, s := range a.sessions {
		switch {
		case s.UpdatedAt >= startOfToday:
			groups[0].items = append(groups[0].items, s)
		case s.UpdatedAt >= startOfToday-86400000:
			groups[1].items = append(groups[1].items, s)
		case s.UpdatedAt >= startOfToday-7*86400000:
			groups[2].items = append(groups[2].items, s)
		default:
			groups[3].items = append(groups[3].items, s)
		}
	}
	activeRow := -1
	for _, g := range groups {
		if len(g.items) == 0 {
			continue
		}
		list = append(list, srow{text: " " + fg(t.Faint, false, false, g.name)})
		for _, s := range g.items {
			title := truncate(s.Title, w-4)
			if s.ID == a.sessionID() {
				activeRow = len(list)
				list = append(list, srow{text: " " + fg(t.Accent, true, false, "▸") + " " + fg(t.Text, true, false, title), active: true})
			} else {
				list = append(list, srow{text: "   " + fg(t.TextSub, false, false, title)})
			}
		}
		list = append(list, srow{text: ""})
	}
	if len(list) == 0 {
		list = append(list, srow{text: " " + fg(t.Faint, false, true, "No sessions yet")})
	}

	// Keep active row visible.
	if activeRow >= 0 {
		if activeRow < a.sbScroll {
			a.sbScroll = activeRow
		}
		if activeRow >= a.sbScroll+avail {
			a.sbScroll = activeRow - avail + 1
		}
	}
	maxScroll := maxInt(0, len(list)-avail)
	if a.sbScroll > maxScroll {
		a.sbScroll = maxScroll
	}
	if a.sbScroll < 0 {
		a.sbScroll = 0
	}

	out := make([]string, 0, h)
	out = append(out, head...)
	for i := 0; i < avail; i++ {
		idx := a.sbScroll + i
		if idx < len(list) {
			it := list[idx]
			if it.active {
				out = append(out, paint(it.text, t.Sel, w))
			} else {
				out = append(out, row(it.text))
			}
		} else {
			out = append(out, blank)
		}
	}
	out = append(out, foot...)
	for len(out) < h {
		out = append(out, blank)
	}
	if len(out) > h {
		out = out[:h]
	}
	return out
}

// compositeOverlay draws the active modal centered over the base frame.
func (a *App) compositeOverlay(base string) string {
	modal := a.renderOverlay()
	if len(modal) == 0 {
		return base
	}
	baseLines := strings.Split(base, "\n")
	mh := len(modal)
	mw := 0
	for _, l := range modal {
		if w := ansiWidth(l); w > mw {
			mw = w
		}
	}
	if mw > a.width {
		mw = a.width
	}
	x := (a.width - mw) / 2
	y := (a.height - mh) / 2
	if y < 0 {
		y = 0
	}
	sw := a.sidebarW()
	t := a.theme
	for i := 0; i < mh; i++ {
		row := y + i
		if row >= len(baseLines) {
			break
		}
		line := baseLines[row]
		left := ansiCut(line, 0, x)
		rightRaw := ansiCut(line, x+mw, a.width)
		var leftPainted, rightPainted string
		if x > sw {
			leftPainted = paint(left, t.BG, x)
		} else {
			leftPainted = padANSI(left, x)
		}
		if x+mw >= sw {
			rightPainted = paint(rightRaw, t.BG, a.width-x-mw)
		} else {
			rightPainted = padANSI(rightRaw, a.width-x-mw)
		}
		baseLines[row] = leftPainted + modal[i] + rightPainted
	}
	return strings.Join(baseLines, "\n")
}
