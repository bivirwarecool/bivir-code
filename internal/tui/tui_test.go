package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"bivir.local/code/internal/config"
	"bivir.local/code/internal/llm"
	"bivir.local/code/internal/store"
)

func TestThemeCatalog(t *testing.T) {
	want := []string{"foundry", "midnight", "ember", "plum", "nord", "gruvbox", "terminal", "pine", "daylight", "mist"}
	if len(ThemeList) != len(want) {
		t.Fatalf("ThemeList has %d themes, want %d", len(ThemeList), len(want))
	}
	hexRe := regexp.MustCompile(`^#[0-9a-f]{6}$`)
	light := 0
	for i, id := range want {
		th := ThemeList[i]
		if th.ID != id {
			t.Errorf("ThemeList[%d].ID = %q, want %q", i, th.ID, id)
		}
		if th.Name == "" {
			t.Errorf("theme %q has no display name", id)
		}
		if ThemeByID(id) != th {
			t.Errorf("ThemeByID(%q) did not return the catalog entry", id)
		}
		if ThemeIndex(id) != i {
			t.Errorf("ThemeIndex(%q) = %d, want %d", id, ThemeIndex(id), i)
		}
		if th.Light {
			light++
		}
		colors := map[string]string{
			"BG": th.BG, "Panel": th.Panel, "Panel2": th.Panel2, "Panel3": th.Panel3,
			"Text": th.Text, "TextSub": th.TextSub, "Muted": th.Muted, "Faint": th.Faint,
			"Accent": th.Accent, "AccentInk": th.AccentInk, "OK": th.OK, "Warn": th.Warn,
			"Danger": th.Danger, "Info": th.Info, "CodeBG": th.CodeBG,
			"Border": th.Border, "BorderBright": th.BorderBright, "Sel": th.Sel,
		}
		for name, v := range colors {
			if !hexRe.MatchString(v) {
				t.Errorf("theme %s: %s = %q, want #rrggbb", id, name, v)
			}
		}
		if th.SynStyle == nil || th.SynStyle.Name != "bivir-"+id {
			t.Errorf("theme %s: chroma style not built", id)
		}
	}
	if light != 3 {
		t.Errorf("light themes = %d, want 3 (pine, daylight, mist)", light)
	}
	if ThemeByID("does-not-exist") != ThemeList[0] {
		t.Error("unknown theme id should fall back to foundry")
	}
	if ThemeIndex("does-not-exist") != 0 {
		t.Error("unknown theme index should fall back to 0")
	}
}

func TestColorHelpers(t *testing.T) {
	if r, g, b := hexToRGB("#ff8000"); r != 255 || g != 128 || b != 0 {
		t.Errorf("hexToRGB(#ff8000) = %d,%d,%d", r, g, b)
	}
	if r, g, b := hexToRGB("#abc"); r != 0xaa || g != 0xbb || b != 0xcc {
		t.Errorf("hexToRGB(#abc) = %d,%d,%d", r, g, b)
	}
	if r, g, b := hexToRGB("nope"); r != 128 || g != 128 || b != 128 {
		t.Errorf("invalid hex should be grey, got %d,%d,%d", r, g, b)
	}
	if got := rgbToHex(-5, 128, 300); got != "#0080ff" {
		t.Errorf("rgbToHex clamp = %q", got)
	}
	if got := blend("#000000", "#ffffff", 0.5); got != "#808080" {
		t.Errorf("blend mid = %q, want #808080", got)
	}
	if got := blend("#000000", "#ffffff", 0); got != "#000000" {
		t.Errorf("blend t=0 = %q", got)
	}
	if got := blend("#000000", "#ffffff", 1); got != "#ffffff" {
		t.Errorf("blend t=1 = %q", got)
	}
	if esc := ansiTrueColor("#ff0000", true, true); !strings.Contains(esc, "38;2;255;0;0m") || !strings.Contains(esc, "1;") || !strings.Contains(esc, "3;") {
		t.Errorf("ansiTrueColor = %q", esc)
	}
}

func TestTextHelpers(t *testing.T) {
	if got := sanitize("a\x1b[31mb\r\nc\td\x00e\x7f\u0085f"); got != "a[31mb\nc\tdef" {
		t.Errorf("sanitize = %q", got)
	}
	if got := sanitize("plain текст"); got != "plain текст" {
		t.Errorf("sanitize changed unicode: %q", got)
	}

	painted := paint("hi", "#000000", 6)
	if w := ansi.StringWidth(painted); w != 6 {
		t.Errorf("paint width = %d, want 6", w)
	}
	if got := ansi.Strip(painted); got != "hi    " {
		t.Errorf("paint stripped = %q", got)
	}
	if got := ansi.Strip(paint("abcdefgh", "#000000", 5)); len([]rune(got)) != 5 {
		t.Errorf("paint should truncate to 5: %q", got)
	}

	if got := pad("ab", 5); got != "ab   " {
		t.Errorf("pad = %q", got)
	}
	if got := pad("abcdef", 4); ansi.StringWidth(got) != 4 {
		t.Errorf("pad truncate = %q", got)
	}

	if got := truncate("hello", 10); got != "hello" {
		t.Errorf("truncate fitting = %q", got)
	}
	if got := truncate("hello world", 8); got != "hello w…" {
		t.Errorf("truncate = %q", got)
	}
	if got := truncate("hello", 0); got != "" {
		t.Errorf("truncate width 0 = %q", got)
	}
	if got := truncate("hello", 1); got != "…" {
		t.Errorf("truncate width 1 = %q", got)
	}

	if got := wrapText("the quick brown fox", 10); strings.Join(got, "|") != "the quick|brown fox" {
		t.Errorf("wrapText = %q", got)
	}
	if got := wrapText("line1\n\nline2", 20); strings.Join(got, "|") != "line1||line2" {
		t.Errorf("wrapText newlines = %q", got)
	}
	hw := hardWrap(strings.Repeat("x", 25), 10)
	if len(hw) != 3 {
		t.Errorf("hardWrap chunks = %d, want 3", len(hw))
	}
	for _, c := range hw {
		if ansi.StringWidth(c) > 10 {
			t.Errorf("hardWrap chunk too wide: %q", c)
		}
	}
}

func TestInlineFormatting(t *testing.T) {
	a, _ := previewEnv(t, 100, 30)
	a.applyTheme(ThemeByID("foundry"))

	styled := a.mdInline("**bold** and *ital* and `code` and ~~gone~~ and https://example.com/x and [site](https://example.org)", a.theme)
	plain := ansi.Strip(styled)
	want := "bold and ital and code and gone and https://example.com/x and site"
	if plain != want {
		t.Errorf("plain = %q, want %q", plain, want)
	}
	for _, seq := range []string{"\x1b[1m", "\x1b[3m", "\x1b[9m", "\x1b[4m"} {
		if !strings.Contains(styled, seq) {
			t.Errorf("styled text missing %q", seq)
		}
	}
	// Relative links keep only the label.
	if got := ansi.Strip(a.mdInline("see [docs](./docs/x.md)", a.theme)); got != "see docs" {
		t.Errorf("relative link = %q", got)
	}
	// Malformed markers should be left as plain text.
	if got := ansi.Strip(a.mdInline("2 * 3 * 4 and snake_case_name", a.theme)); got != "2 * 3 * 4 and snake_case_name" {
		t.Errorf("math/identifiers were mangled: %q", got)
	}
}

func TestRenderMarkdownWidthsAndContent(t *testing.T) {
	a, _ := previewEnv(t, 120, 40)
	src := "# Big heading that is quite long and should wrap across lines when narrow\n\n" +
		"Intro paragraph with **bold**, *italic*, `inline code`, ~~strike~~, [link](https://example.com) and https://example.org/path.\n\n" +
		"> quoted line that is long enough to wrap inside the quote block when space runs out\n\n" +
		"- item one with enough text to wrap nicely in the list rendering\n  - nested item\n- [x] done task\n- [ ] open task\n\n" +
		"1. first\n2. second\n\n" +
		"| Name | Description |\n| --- | --- |\n| alpha | a fairly long cell description that must wrap inside the table column |\n\n" +
		"```go\nfunc VeryLongFunctionName(argumentOne string, argumentTwo int, argumentThree bool) (string, error) {\n\treturn fmt.Sprintf(\"a long string literal %s %d %t that keeps going and going beyond any reasonable column width\", argumentOne, argumentTwo, argumentThree), nil\n}\n```\n\n" +
		"---\n\nFinal paragraph."

	wants := []string{
		"Big heading", "bold", "italic", "inline code", "strike", "link", "https://example.org/path",
		"quoted line", "item one", "nested item", "done task", "open task", "first", "second",
		"alpha", "Description", "VeryLongFunctionName", "argumentThree", "Final paragraph",
	}
	for _, th := range ThemeList {
		a.applyTheme(th)
		for _, width := range []int{40, 60, 80} {
			lines := a.renderMarkdown(src, width)
			if len(lines) < 20 {
				t.Errorf("%s width %d: only %d lines", th.ID, width, len(lines))
			}
			for i, ln := range lines {
				if w := ansi.StringWidth(ln); w > width {
					t.Errorf("%s width %d: line %d overflows (%d cells): %q", th.ID, width, i, w, ansi.Strip(ln))
				}
			}
			joined := ansi.Strip(strings.Join(lines, "\n"))
			for _, want := range wants {
				if !strings.Contains(joined, want) {
					t.Errorf("%s width %d: output missing %q", th.ID, width, want)
				}
			}
			if strings.Contains(joined, "**bold**") || strings.Contains(joined, "`inline code`") {
				t.Errorf("%s width %d: raw markdown leaked into output", th.ID, width)
			}
			if strings.Contains(joined, "```") || strings.Contains(joined, "| --- |") {
				t.Errorf("%s width %d: raw fence/table separator leaked", th.ID, width)
			}
		}
	}
}

func TestRenderCodeBlockHangingWrap(t *testing.T) {
	a, _ := previewEnv(t, 100, 30)
	a.applyTheme(ThemeByID("foundry"))
	width := 44
	inner := width - 4
	code := "x := someLongName(firstArg, secondArg, thirdArg, fourthArg, fifthArg)\nshort := 1"
	rows := renderCodeBlock(code, "go", width, a.theme)
	// opening border + 3 wrapped content rows + 1 short row + closing border
	if len(rows) != 6 {
		t.Fatalf("expected 1 logical line to wrap into 3 rows (6 total), got %d rows: %#v", len(rows), rows)
	}
	for i, row := range rows {
		if w := ansi.StringWidth(row); w != width {
			t.Errorf("row %d width = %d, want %d", i, w, width)
		}
	}
	content := rows[1 : len(rows)-1]
	var bodies []string
	indented := 0
	for i, row := range content {
		plain := ansi.Strip(row)
		if !strings.HasPrefix(plain, "│ ") || !strings.HasSuffix(plain, " │") {
			t.Fatalf("content row %d has wrong frame: %q", i, plain)
		}
		body := strings.TrimSuffix(strings.TrimPrefix(plain, "│ "), " │")
		if ansi.StringWidth(body) > inner {
			t.Errorf("content row %d overflows inner %d: %q", i, inner, body)
		}
		trimmed := strings.TrimRight(body, " ")
		if strings.HasPrefix(trimmed, "  ") {
			indented++
		}
		bodies = append(bodies, strings.TrimSpace(trimmed))
	}
	if indented != 2 {
		t.Errorf("expected 2 continuation rows indented by two spaces, got %d: %#v", indented, bodies)
	}
	want := []string{"x := someLongName(firstArg,", "secondArg, thirdArg, fourthArg,", "fifthArg)", "short := 1"}
	for i, w := range want {
		if bodies[i] != w {
			t.Errorf("row %d = %q, want %q", i, bodies[i], w)
		}
	}
}

func TestProviderPaneAlignment(t *testing.T) {
	a, _ := previewEnv(t, 140, 40)
	a.applyTheme(ThemeByID("foundry"))
	a.rebuildProviders()
	a.provSide = 0
	a.provIdx = a.providerIndex("openrouter")
	a.loadProviderForm()
	a.syncAllFocus()

	rows := a.viewProvidersPane(96, 18)
	if len(rows) != 18 {
		t.Fatalf("rows = %d, want 18", len(rows))
	}
	leftOf := func(row string) string {
		s := ansi.Strip(strings.TrimPrefix(row, "SEL:"))
		return ansi.Truncate(s, 22, "")
	}
	sawSelected := false
	for i, row := range rows {
		if i == 0 {
			continue
		}
		l := leftOf(row)
		r := []rune(l)
		if len(r) < 4 || strings.TrimSpace(l) == "" {
			continue
		}
		mark, dot := r[0], r[2]
		if r[1] != ' ' || r[3] != ' ' || (mark != ' ' && mark != '▸') || (dot != '●' && dot != '○') {
			t.Errorf("provider row %d misaligned (mark/dot/name columns): %q", i, l)
		}
		if mark == '▸' {
			sawSelected = true
			if !strings.HasPrefix(row, "SEL:") {
				t.Errorf("selected provider row missing SEL marker: %q", row)
			}
			// Selected row name starts at the same column as every other row.
			if strings.TrimSpace(string(r[4:])) == "" {
				t.Errorf("selected provider row has no name: %q", l)
			}
		}
		if mark == ' ' && strings.HasPrefix(row, "SEL:") {
			t.Errorf("non-selected provider row marked SEL: %q", row)
		}
	}
	if !sawSelected {
		t.Error("selected provider row not found")
	}
	// The selected provider's row uses the same marker/dot/name columns.
	selRow := ansi.Strip(strings.TrimPrefix(rows[1+a.provIdx], "SEL:"))
	if !regexp.MustCompile(`^▸ [●○] OpenRouter\b`).MatchString(selRow) {
		t.Errorf("selected row = %q", selRow)
	}
}

func TestProviderPaneCopy(t *testing.T) {
	a, _ := previewEnv(t, 140, 40)
	a.applyTheme(ThemeByID("foundry"))
	a.rebuildProviders()
	a.provSide = 0
	a.provIdx = a.providerIndex("anthropic")
	a.loadProviderForm()
	a.syncAllFocus()
	plain := ansi.Strip(strings.Join(a.viewProvidersPane(96, 18), "\n"))
	if strings.Contains(plain, "offline demo") {
		t.Error("removed demo provider copy still rendered")
	}
	for _, want := range []string{"Anthropic", "API key"} {
		if !strings.Contains(plain, want) {
			t.Errorf("provider pane missing %q", want)
		}
	}

	// Real providers render Save / Test connection as action chips.
	a.provIdx = a.providerIndex("openrouter")
	a.loadProviderForm()
	a.syncAllFocus()
	plain = ansi.Strip(strings.Join(a.viewProvidersPane(96, 18), "\n"))
	rowWithButtons := ""
	for _, ln := range strings.Split(plain, "\n") {
		if strings.Contains(ln, "Save") && strings.Contains(ln, "Test connection") {
			rowWithButtons = ln
			break
		}
	}
	if rowWithButtons == "" {
		t.Fatalf("action buttons not found in provider pane:\n%s", plain)
	}
	for _, ln := range a.viewProvidersPane(96, 18) {
		if strings.Contains(ansi.Strip(ln), "Save") && strings.Contains(ansi.Strip(ln), "Test connection") {
			if !strings.Contains(ln, "\x1b[4") && !strings.Contains(ln, "\x1b[7m") && !strings.Contains(ln, "48;") {
				t.Errorf("action buttons are not styled chips: %q", ln)
			}
		}
	}
}

func TestHelpHintsNotTruncated(t *testing.T) {
	a, _ := previewEnv(t, 124, 40)
	a.openHelp()
	plain := ansi.Strip(strings.Join(a.viewHelp(), "\n"))
	for _, want := range []string{
		"Keyboard shortcuts",
		"toggle reasoning / tool details",
		"settings and providers",
		"pick provider and model",
		"allow once / always allow / deny",
		"previous / next session",
		"close or go back",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("help text missing full hint %q", want)
		}
	}
}

func TestPaletteHasPlaceholder(t *testing.T) {
	a, _ := previewEnv(t, 124, 36)
	a.openPalette()
	if a.overlay != ovPalette {
		t.Fatalf("overlay = %v, want palette", a.overlay)
	}
	if strings.TrimSpace(a.palInput.Placeholder) == "" {
		t.Fatal("palette input has no placeholder")
	}
	plain := ansi.Strip(strings.Join(a.viewPalette(), "\n"))
	if !strings.Contains(plain, a.palInput.Placeholder) {
		t.Errorf("palette view should show placeholder %q", a.palInput.Placeholder)
	}
	if !strings.Contains(plain, "New session") {
		t.Error("palette should list commands")
	}
	a.closeOverlay()
	if a.overlay != ovNone {
		t.Errorf("overlay after close = %v, want none", a.overlay)
	}
}

func TestSkillEditorHasSingleHint(t *testing.T) {
	a, _ := previewEnv(t, 140, 40)
	a.overlay = ovSettings
	a.setTab = 1
	a.startSkillEditor()
	plain := ansi.Strip(strings.Join(a.viewSettings(), "\n"))
	if strings.Contains(plain, "create skill") {
		t.Error("status bar inside the editor body should be gone; the modal footer owns the hint")
	}
	if n := strings.Count(plain, "Ctrl+S"); n != 1 {
		t.Errorf("Ctrl+S hint appears %d times, want once", n)
	}
	for _, want := range []string{"New skill", "Name", "Description", "Instructions"} {
		if !strings.Contains(plain, want) {
			t.Errorf("skill editor missing %q", want)
		}
	}
}

func TestCreateSkillThroughEditor(t *testing.T) {
	a, ws := previewEnv(t, 140, 40)
	a.overlay = ovSettings
	a.setTab = 1

	// Validation: empty name and empty content keep the editor open with an error.
	a.startSkillEditor()
	a.editor.content.SetValue("Some instructions")
	a.saveEditor()
	if a.editor == nil || a.editor.err == "" {
		t.Fatal("saving without a name should fail and keep the editor open")
	}
	a.editor.nameInput.SetValue("My New Skill")
	a.editor.content.SetValue("   ")
	a.saveEditor()
	if a.editor == nil || a.editor.err == "" {
		t.Fatal("saving without instructions should fail")
	}

	a.editor.nameInput.SetValue("changelog-writer")
	a.editor.descInput.SetValue("Draft a changelog entry from the git diff")
	a.editor.content.SetValue("# Changelog writer\n\nGroup changes into Added / Changed / Fixed.")
	cmd := a.saveEditor()
	if a.editor != nil {
		t.Fatal("editor should close after a successful save")
	}
	if cmd == nil {
		t.Error("expected a toast command after saving")
	}
	sk, ok := a.opt.Skills.Get("changelog-writer")
	if !ok {
		t.Fatal("new skill was not discovered")
	}
	if sk.Source != "workspace" || sk.Description != "Draft a changelog entry from the git diff" {
		t.Errorf("saved skill = %+v", sk)
	}
	if _, err := os.Stat(filepath.Join(ws, ".bivir", "skills", "changelog-writer", "SKILL.md")); err != nil {
		t.Errorf("SKILL.md not written: %v", err)
	}
	found := false
	for _, s := range a.skillsList {
		if s.ID == "changelog-writer" {
			found = true
		}
	}
	if !found {
		t.Error("skills list not refreshed after save")
	}
	if a.skillsIdx >= len(a.skillsList) || a.skillsList[a.skillsIdx].ID != "changelog-writer" {
		t.Errorf("selection not moved to the new skill: idx=%d", a.skillsIdx)
	}

	// New skill starts out unattached to the current (draft) session; toggle it.
	if a.sess == nil {
		t.Fatal("previewEnv should start with a draft session")
	}
	a.toggleSkillAttach("changelog-writer")
	attached := false
	for _, id := range a.sess.Skills {
		attached = attached || id == "changelog-writer"
	}
	if !attached {
		t.Error("toggleSkillAttach did not attach the skill")
	}
	a.toggleSkillAttach("changelog-writer")
	for _, id := range a.sess.Skills {
		if id == "changelog-writer" {
			t.Error("toggleSkillAttach did not detach the skill")
		}
	}
}

func TestThemeSavePersists(t *testing.T) {
	a, _ := previewEnv(t, 120, 36)
	if a.theme.ID != "foundry" {
		t.Fatalf("default theme = %q, want foundry", a.theme.ID)
	}
	a.openThemes(ovSettings)
	if a.overlay != ovThemes {
		t.Fatalf("overlay = %v, want themes", a.overlay)
	}
	// Previewing a theme does not persist it yet.
	a.applyTheme(ThemeByID("nord"))
	if a.theme.ID != "nord" || a.savedTheme != "foundry" {
		t.Errorf("preview state: theme=%q saved=%q", a.theme.ID, a.savedTheme)
	}
	// Esc reverts to the saved theme.
	a.closeOverlay()
	if a.overlay != ovNone || a.theme.ID != "foundry" {
		t.Errorf("after cancel: overlay=%v theme=%q", a.overlay, a.theme.ID)
	}

	a.saveTheme("nord")
	if a.theme.ID != "nord" || a.savedTheme != "nord" || a.conf.Theme != "nord" {
		t.Errorf("after save: theme=%q saved=%q conf=%q", a.theme.ID, a.savedTheme, a.conf.Theme)
	}
	reloaded, err := config.Load()
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if got := reloaded.Get().Theme; got != "nord" {
		t.Errorf("persisted theme = %q, want nord", got)
	}
	// Closing after saving must not revert.
	a.openThemes(ovSettings)
	a.applyTheme(ThemeByID("plum"))
	a.closeOverlay()
	if a.theme.ID != "nord" {
		t.Errorf("close should restore saved theme nord, got %q", a.theme.ID)
	}
}

func TestDraftSessionBasics(t *testing.T) {
	a, _ := previewEnv(t, 120, 36)
	if a.sess == nil || a.sess.ID != "" {
		t.Fatalf("expected an unsaved draft session, got %+v", a.sess)
	}
	if a.sess.Provider != "" || a.sess.Model != "" {
		t.Errorf("draft defaults = %q / %q, want empty", a.sess.Provider, a.sess.Model)
	}
	// The sidebar starts empty and the input is focused.
	if len(a.sessions) != 0 {
		t.Errorf("sessions = %d, want 0", len(a.sessions))
	}
	// openSession on a stored session loads it and subscribes.
	now := time.Now().UnixMilli()
	seed := &store.Session{
		ID: "ses_0123456789ab", Title: "Seeded", CreatedAt: now, UpdatedAt: now,
		Provider: "custom", Model: "seeded-model", Workspace: a.root(),
		Messages: []llm.Msg{{ID: "msg_0123456789ab", Role: "user", Content: "hello", CreatedAt: now}},
	}
	if err := a.opt.Store.Save(seed); err != nil {
		t.Fatal(err)
	}
	a.sessions = a.opt.Store.List()
	if len(a.sessions) != 1 || a.sessions[0].Title != "Seeded" {
		t.Fatalf("sessions = %+v", a.sessions)
	}
}

func TestToastAndFormatHelpers(t *testing.T) {
	if got := fmtTokens(999); got != "999" {
		t.Errorf("fmtTokens(999) = %q", got)
	}
	if got := fmtTokens(1500); got != "1.5k" {
		t.Errorf("fmtTokens(1500) = %q", got)
	}
	if got := fmtTokens(2300000); got != "2.3M" {
		t.Errorf("fmtTokens(2300000) = %q", got)
	}
	if modeLabel("auto") != "auto-approve tools" || modeLabel("readonly") != "read-only mode" || modeLabel("ask") != "changes need approval" {
		t.Error("modeLabel mismatch")
	}
	if onOff(true) != "on" || onOff(false) != "off" {
		t.Error("onOff mismatch")
	}
	if got := baseName(`C:\Users\me\project\`); got != "project" {
		t.Errorf("baseName windows = %q", got)
	}
	if got := baseName("/home/me/project/"); got != "project" {
		t.Errorf("baseName posix = %q", got)
	}
}

// Ensure the preview fixtures and references stay valid even outside TestPreview.
func TestSampleFixtures(t *testing.T) {
	a, _ := previewEnv(t, 140, 42)
	sess := sampleMessages(t, a.root(), a.opt.Store)
	if sess.ID == "" || len(sess.Messages) < 5 {
		t.Fatalf("sample session = %+v", sess)
	}
	loadConversation(t, a)
	if a.sess == nil || len(a.messages) != len(sess.Messages) {
		t.Fatalf("loadConversation: sess=%v messages=%d", a.sess != nil, len(a.messages))
	}
	frame := a.View()
	if lines := strings.Count(frame, "\n") + 1; lines != a.height {
		t.Errorf("view height = %d lines, want %d", lines, a.height)
	}
}
