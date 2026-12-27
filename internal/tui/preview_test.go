package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"bivir.local/code/internal/agent"
	"bivir.local/code/internal/config"
	"bivir.local/code/internal/llm"
	"bivir.local/code/internal/skills"
	"bivir.local/code/internal/store"
)

// previewEnv builds a self-contained App against temporary directories.
func previewEnv(t *testing.T, w, h int) (*App, string) {
	t.Helper()
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	ws := filepath.Join(dir, "workspace")
	mustMkdir(t, filepath.Join(home, ".bivir"))
	mustMkdir(t, ws)
	t.Setenv("BIVIR_HOME", filepath.Join(home, ".bivir"))
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENROUTER_API_KEY", "")

	_ = os.WriteFile(filepath.Join(ws, "README.md"), []byte("# acme-cli\n\nA tiny command line tool.\n"), 0o644)

	// Seed a workspace skill and a personal skill.
	writeFile(t, filepath.Join(ws, ".bivir", "skills", "code-review", "SKILL.md"),
		"---\nname: code-review\ndescription: Review a diff for bugs, missing tests and unclear naming before it lands.\n---\n\n# Code review\n\nRead the changed files, list real problems first, then nits.\n")
	writeFile(t, filepath.Join(home, ".bivir", "skills", "release-notes", "SKILL.md"),
		"---\nname: release-notes\ndescription: Turn merged changes into short, friendly release notes grouped by theme.\n---\n\n# Release notes\n\nGroup changes into Added, Changed and Fixed.\n")

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.New(filepath.Join(config.Dir(), "sessions"))
	if err != nil {
		t.Fatal(err)
	}
	reg := skills.New(ws, config.Dir())
	mgr := agent.NewManager(ws, cfg, st, reg)
	a := New(Options{Version: "0.1.0", Root: ws, DataDir: config.Dir(), Cfg: cfg, Store: st, Skills: reg, Mgr: mgr})
	a.profile = termenv.TrueColor
	lipgloss.SetColorProfile(termenv.TrueColor)
	a.width, a.height = w, h
	a.sidebarInit = true
	a.sidebarOpen = w >= 104
	a.resizeInput()
	t.Cleanup(func() { a.cancelSub() })
	return a, ws
}

func mustMkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	mustMkdir(t, filepath.Dir(p))
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedSessions(t *testing.T, a *App) {
	t.Helper()
	now := time.Now().UnixMilli()
	mk := func(id, title string, ageMs int64, provider, model string) {
		s := &store.Session{ID: id, Title: title, CreatedAt: now - ageMs - 60000, UpdatedAt: now - ageMs, Provider: provider, Model: model, Workspace: a.root(), Messages: []llm.Msg{}}
		if err := a.opt.Store.Save(s); err != nil {
			t.Fatal(err)
		}
	}
	mk("ses_aa11bb22cc33", "Add a --version flag to the CLI", 1000*60*12, "openai", "gpt-5.1")
	mk("ses_bb22cc33dd44", "Why does the login test flake?", 1000*60*60*3, "anthropic", "claude-sonnet-4-5")
	mk("ses_cc33dd44ee55", "Refactor the config loader", 1000*60*60*24*2, "openai", "gpt-5.1")
	mk("ses_dd44ee55ff66", "Write release notes for 0.4", 1000*60*60*24*9, "openrouter", "anthropic/claude-sonnet-4.5")
	a.sessions = a.opt.Store.List()
}

func sampleMessages(t *testing.T, ws string, st *store.Store) *store.Session {
	t.Helper()
	now := time.Now().UnixMilli()
	msgs := []llm.Msg{
		{ID: "msg_u1", Role: "user", Content: "Add a `--version` flag to the CLI, wire it into the root command, and show me where it's handled.", CreatedAt: now - 40000},
		{
			ID: "msg_a1", Role: "assistant", CreatedAt: now - 36000, DurationMs: 2400,
			Reasoning: "The user wants a --version flag on the CLI. Let me find where flags are defined and where version info already lives, then make a focused edit.",
			Content:   "I'll find where the CLI parses flags first.",
			ToolCalls: []llm.ToolCall{{ID: "call_1", Name: "grep", Args: `{"pattern":"flag\\.|Flags\\(\\)","include":"*.go"}`}},
			Usage:     &llm.Usage{Input: 1840, Output: 64},
		},
		{
			ID: "msg_t1", Role: "tool", ToolCallID: "call_1", ToolName: "grep", CreatedAt: now - 35000, DurationMs: 38,
			Content: "cmd/root.go:24: rootCmd.Flags().BoolP(\"verbose\", \"v\", false, \"verbose output\")\ncmd/root.go:31: rootCmd.Flags().StringP(\"config\", \"c\", \"\", \"config file\")\ncmd/root.go:40: version := buildinfo.Version\ninternal/buildinfo/buildinfo.go:9: var Version = \"dev\"",
			Meta:    map[string]any{"matches": float64(4), "files": float64(2)},
		},
		{
			ID: "msg_a2", Role: "assistant", CreatedAt: now - 33000, DurationMs: 6100,
			Reasoning: "Two files matter: cmd/root.go defines the flags, and internal/buildinfo exposes Version. I'll read cmd/root.go and then add the flag.",
			ToolCalls: []llm.ToolCall{{ID: "call_2", Name: "read_file", Args: `{"path":"cmd/root.go","offset":1,"limit":60}`}},
		},
		{
			ID: "msg_t2", Role: "tool", ToolCallID: "call_2", ToolName: "read_file", CreatedAt: now - 32000, DurationMs: 12,
			Content: "cmd/root.go (42 lines)\n 1| package cmd\n 2|\n 3| import (\n 4| \t\"fmt\"\n 5| \t\"os\"\n 6|\n 7| \t\"github.com/spf13/cobra\"\n 8| )\n 9|\n10| var rootCmd = &cobra.Command{\n11| \tUse:   \"acme\",\n12| \tShort: \"Acme developer tools\",\n13| \tRunE: func(cmd *cobra.Command, args []string) error {\n14| \t\treturn run(cmd, args)\n15| \t},\n16| }",
			Meta:    map[string]any{"path": "cmd/root.go", "lines": float64(42), "shown": float64(16)},
		},
		{
			ID: "msg_a3", Role: "assistant", CreatedAt: now - 28000, DurationMs: 5200,
			Content: "Now I'll add the flag next to the existing ones and handle it before the command runs.",
			ToolCalls: []llm.ToolCall{
				{ID: "call_3", Name: "edit_file", Args: `{"path":"cmd/root.go","old_string":"\trootCmd.Flags().BoolP(\"verbose\", \"v\", false, \"verbose output\")\n","new_string":"\trootCmd.Flags().BoolP(\"verbose\", \"v\", false, \"verbose output\")\n\trootCmd.Flags().BoolP(\"version\", \"V\", false, \"print version and exit\")\n"}`},
				{ID: "call_4", Name: "bash", Args: `{"command":"go build ./... && go run . --version"}`},
			},
		},
		{
			ID: "msg_t3", Role: "tool", ToolCallID: "call_3", ToolName: "edit_file", CreatedAt: now - 26000, DurationMs: 9,
			Content: "Edited cmd/root.go: replaced 1 occurrence(s) (+2 -1 lines)",
			Meta: map[string]any{
				"path": "cmd/root.go", "added": float64(2), "removed": float64(1), "replaced": float64(1),
				"diff": []any{
					map[string]any{"t": " ", "s": "\trootCmd.Flags().StringP(\"config\", \"c\", \"\", \"config file\")"},
					map[string]any{"t": "-", "s": "\trootCmd.Flags().BoolP(\"verbose\", \"v\", false, \"verbose output\")"},
					map[string]any{"t": "+", "s": "\trootCmd.Flags().BoolP(\"verbose\", \"v\", false, \"verbose output\")"},
					map[string]any{"t": "+", "s": "\trootCmd.Flags().BoolP(\"version\", \"V\", false, \"print version and exit\")"},
				},
			},
		},
		{
			ID: "msg_t4", Role: "tool", ToolCallID: "call_4", ToolName: "bash", CreatedAt: now - 25000, DurationMs: 1840,
			Content: "acme version dev\nbuild: 8f2c1ab (2026-12-24)\ngo version go1.27.4 windows/amd64",
			Meta:    map[string]any{"exit_code": float64(0), "duration_ms": float64(1840)},
		},
		{
			ID: "msg_a4", Role: "assistant", CreatedAt: now - 20000, DurationMs: 7300, Usage: &llm.Usage{Input: 4210, Output: 238},
			Content: "Done. The `--version` flag is wired into the root command and prints the build info before any work runs.\n\n### What changed\n\n- Added `--version` / `-V` in `cmd/root.go:25` next to the existing flags.\n- The handler reads `buildinfo.Version` and exits `0` before `run()` is called.\n\n```go\nif showVersion, _ := cmd.Flags().GetBool(\"version\"); showVersion {\n\tfmt.Printf(\"acme version %s\\nbuild: %s (%s)\\n\", buildinfo.Version, buildinfo.Commit, buildinfo.Date)\n\treturn nil\n}\n```\n\n| Command | Output |\n| --- | --- |\n| `acme --version` | `acme version dev` |\n| `acme -V` | same, short form |\n\nI verified with `go build ./...` and `go run . --version`, both passed.\n",
		},
	}
	sess := &store.Session{
		ID: "ses_aa11bb22cc33", Title: "Add a --version flag to the CLI", CreatedAt: now - 45000, UpdatedAt: now - 20000,
		Provider: "openai", Model: "gpt-5.1", Workspace: ws, Messages: msgs,
		Skills: []string{"code-review"},
		Usage:  llm.Usage{Input: 6050, Output: 302},
	}
	if err := st.Save(sess); err != nil {
		t.Fatal(err)
	}
	return sess
}

func loadConversation(t *testing.T, a *App) {
	t.Helper()
	sess := sampleMessages(t, a.root(), a.opt.Store)
	a.cancelSub()
	a.sess = sess
	a.messages = append([]llm.Msg{}, sess.Messages...)
	a.sess.Messages = a.messages
	a.usage = sess.Usage
	a.rebuildTools()
	a.sessions = a.opt.Store.List()
}

func renderPreview(a *App) string {
	return a.View()
}

// TestPreview writes ANSI frames for visual review when BIVIR_PREVIEW_DIR is set.
func TestPreview(t *testing.T) {
	outDir := os.Getenv("BIVIR_PREVIEW_DIR")
	if outDir == "" {
		t.Skip("set BIVIR_PREVIEW_DIR to write preview frames")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name string, a *App) {
		frame := renderPreview(a)
		if err := os.WriteFile(filepath.Join(outDir, name+".ansi"), []byte(frame), 0o644); err != nil {
			t.Fatal(err)
		}
		lines := len(splitNoTrim(frame, "\n"))
		if lines != a.height {
			t.Errorf("%s: rendered %d lines, want %d", name, lines, a.height)
		}
		for i, ln := range splitNoTrim(frame, "\n") {
			if w := ansi.StringWidth(ln); w != a.width {
				t.Errorf("%s: line %d width %d (stripped %d), want %d: %q", name, i, w, ansi.StringWidth(ansi.Strip(ln)), a.width, ansi.Strip(ln))
			}
		}
		_ = os.WriteFile(filepath.Join(outDir, name+".txt"), []byte(ansi.Strip(frame)), 0o644)
	}

	// 1. Home / hero
	a, _ := previewEnv(t, 140, 38)
	seedSessions(t, a)
	a.sessions = nil
	write("01-home-foundry", a)

	// 2. Conversation
	a, _ = previewEnv(t, 140, 42)
	loadConversation(t, a)
	write("02-chat-foundry", a)

	// 3. Conversation in light theme
	a, _ = previewEnv(t, 140, 42)
	loadConversation(t, a)
	a.applyTheme(ThemeByID("pine"))
	a.savedTheme = "pine"
	write("03-chat-pine", a)

	// 4. Midnight, medium width
	a, _ = previewEnv(t, 116, 34)
	loadConversation(t, a)
	a.applyTheme(ThemeByID("midnight"))
	a.savedTheme = "midnight"
	write("04-chat-midnight", a)

	// 5. Live streaming + approval modal
	a, _ = previewEnv(t, 124, 36)
	loadConversation(t, a)
	a.messages = a.messages[:len(a.messages)-1] // drop final answer
	a.sess.Messages = a.messages
	a.running = true
	a.live = agent.Partial{
		Reasoning: "The edit worked and the command printed the version. I'll add a short note about the flag to the README so the docs stay accurate.",
		Text:      "The build passes and `acme --version` prints the version correctly. Let me also update the README:\n\n",
		Tools:     []string{"edit_file"},
	}
	ap := agent.Approval{ID: "apr_1", CallID: "call_live", Name: "bash", Args: `{"command":"go test ./... && go vet ./..."}`, Summary: "go test ./... && go vet ./..."}
	a.running = true
	a.approvals = []agent.Approval{ap}
	a.tools["call_live"] = &toolState{name: "bash", args: ap.Args, summary: ap.Summary, status: "approval"}
	a.overlay = ovApproval
	a.aprCursor = 0
	write("05-approval", a)

	// 6. Model picker
	a, _ = previewEnv(t, 130, 36)
	loadConversation(t, a)
	a.conf.Providers["openrouter"] = config.ProviderConfig{APIKey: "sk-or-demo"}
	a.conf.Providers["anthropic"] = config.ProviderConfig{APIKey: "sk-ant-demo"}
	a.rebuildProviders()
	a.modelCache["openrouter"] = []string{"anthropic/claude-sonnet-4.5", "anthropic/claude-opus-4.1", "google/gemini-2.5-pro", "deepseek/deepseek-chat", "deepseek/deepseek-r1", "meta-llama/llama-4-maverick", "mistralai/codestral-2508", "openai/gpt-5.1", "openai/gpt-5-mini", "qwen/qwen3-coder", "x-ai/grok-4"}
	a.rebuildProviders()
	a.overlay = ovModel
	a.mpProvider = "openrouter"
	a.mpSearch.Prompt = ""
	a.mpSearch.Focus()
	a.mpCursor = 0
	a.rebuildModelList()
	write("06-model-picker", a)

	// 7. Theme picker (previewing plum)
	a, _ = previewEnv(t, 124, 36)
	loadConversation(t, a)
	a.overlay = ovThemes
	a.thCursor = 3
	a.applyTheme(ThemeList[3])
	write("07-themes", a)

	// 8. Settings — providers with a connection test result
	a, _ = previewEnv(t, 140, 40)
	loadConversation(t, a)
	a.conf.Providers["openrouter"] = config.ProviderConfig{APIKey: "sk-or-demo"}
	a.rebuildProviders()
	a.modelCache["openrouter"] = []string{"anthropic/claude-sonnet-4.5", "google/gemini-2.5-pro", "openai/gpt-5.1"}
	a.rebuildProviders()
	a.overlay = ovSettings
	a.setTab = 0
	a.provInit = true
	a.provIdx = a.providerIndex("openrouter")
	a.provSide = 1
	a.provField = 0
	a.loadProviderForm()
	a.testState = "ok"
	a.testMsg = "Connected — 318 models available"
	a.provSide = 1
	a.provField = 0
	a.syncAllFocus()
	write("08-settings-providers", a)

	// 9. Settings — skills
	a, _ = previewEnv(t, 140, 40)
	loadConversation(t, a)
	a.overlay = ovSettings
	a.setTab = 1
	a.skillsIdx = 0
	write("09-settings-skills", a)

	// 10. Settings — behavior
	a, _ = previewEnv(t, 140, 40)
	loadConversation(t, a)
	a.conf.AlwaysAllow = []string{"bash"}
	a.overlay = ovSettings
	a.setTab = 3
	a.behaviorIdx = 0
	write("10-settings-behavior", a)

	// 11. Command palette
	a, _ = previewEnv(t, 124, 36)
	loadConversation(t, a)
	a.openPalette()
	write("11-palette", a)

	// 12. Help
	a, _ = previewEnv(t, 124, 40)
	loadConversation(t, a)
	a.openHelp()
	write("12-help", a)

	// 13. Skill viewer
	a, _ = previewEnv(t, 132, 38)
	loadConversation(t, a)
	a.overlay = ovSettings
	a.setTab = 1
	a.openSkillView("code-review")
	write("13-skill-view", a)

	// 14. Settings — add new skill editor
	a, _ = previewEnv(t, 140, 40)
	loadConversation(t, a)
	a.overlay = ovSettings
	a.setTab = 1
	a.startSkillEditor()
	a.editor.nameInput.SetValue("changelog-writer")
	a.editor.descInput.SetValue("Draft a changelog entry from the current git diff")
	a.editor.content.SetValue("# Changelog writer\n\nRun `git diff --stat`, group changes into Added / Changed / Fixed and keep each line under 80 characters.")
	write("14-skill-editor", a)
}

// splitNoTrim splits on sep without stripping anything (strings.Split with a
// clearer name for the preview assertions).
func splitNoTrim(s, sep string) []string { return strings.Split(s, sep) }
