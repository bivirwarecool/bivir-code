package tui

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"bivir.local/code/internal/agent"
	"bivir.local/code/internal/config"
	"bivir.local/code/internal/store"
)

func ansiWidth(s string) int            { return ansi.StringWidth(s) }
func ansiCut(s string, l, r int) string { return ansi.Cut(s, l, r) }

// padANSI right-pads s with plain spaces to w visible cells (no background).
func padANSI(s string, w int) string {
	if w <= 0 {
		return ""
	}
	width := ansi.StringWidth(s)
	if width > w {
		return ansi.Truncate(s, w, "…")
	}
	return s + strings.Repeat(" ", w-width)
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		hi = lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// topBorder renders a rounded top border, optionally with an embedded title.
func topBorder(title string, w int, t *Theme, borderColor string, boldTitle bool) string {
	if title == "" {
		return fg(borderColor, false, false, "╭"+strings.Repeat("─", maxInt(0, w-2))+"╮")
	}
	lab := " " + sanitize(title) + " "
	if lw := ansi.StringWidth(lab); lw > w-6 {
		lab = " " + truncate(sanitize(title), maxInt(1, w-7)) + " "
	}
	lw := ansi.StringWidth(lab)
	fill := w - 3 - lw
	if fill < 1 {
		fill = 1
	}
	return fg(borderColor, false, false, "╭─") + fg(t.Accent, boldTitle, false, lab) + fg(borderColor, false, false, strings.Repeat("─", fill)+"╮")
}

// modal draws a rounded panel with content rows on the modal background.
// Content rows may be prefixed with "P3:" (input surface) or "SEL:" (selected
// row) to switch the row background.
func (a *App) modal(title string, content []string, boxW int, hint string) []string {
	t := a.theme
	if boxW > a.width {
		boxW = a.width
	}
	if boxW < 16 {
		boxW = 16
	}
	inner := boxW - 4
	bg := t.Panel
	borderColor := t.BorderBright
	out := []string{paint(topBorder(title, boxW, t, borderColor, true), bg, boxW)}
	for _, c := range content {
		cellBG := bg
		row := c
		switch {
		case strings.HasPrefix(c, "P3:"):
			cellBG = t.Panel3
			row = c[3:]
		case strings.HasPrefix(c, "SEL:"):
			cellBG = t.Sel
			row = c[4:]
		}
		line := fg(borderColor, false, false, "│") + " " + paint(row, cellBG, inner) + " " + fg(borderColor, false, false, "│")
		out = append(out, paint(line, bg, boxW))
	}
	if hint != "" {
		row := " " + fg(t.Faint, false, false, truncate(hint, inner-1))
		line := fg(borderColor, false, false, "│") + " " + pad(row, inner) + " " + fg(borderColor, false, false, "│")
		out = append(out, paint(line, bg, boxW))
	}
	out = append(out, paint(fg(borderColor, false, false, "╰"+strings.Repeat("─", boxW-2)+"╯"), bg, boxW))
	return out
}

// closeOverlay dismisses the active overlay and restores the composer.
func (a *App) closeOverlay() {
	if a.savedTheme != "" && a.theme.ID != a.savedTheme {
		a.applyTheme(ThemeByID(a.savedTheme))
	}
	a.overlay = ovNone
	a.editor = nil
	a.skillConfirm = ""
	a.testState = ""
	a.testMsg = ""
	a.palInput.Blur()
	a.mpSearch.Blur()
	a.keyInput.Blur()
	a.urlInput.Blur()
	a.input.Focus()
	a.resizeInput()
}

func (a *App) renderOverlay() []string {
	switch a.overlay {
	case ovApproval:
		return a.viewApproval()
	case ovPalette:
		return a.viewPalette()
	case ovModel:
		return a.viewModelPicker()
	case ovThemes:
		return a.viewThemes()
	case ovSettings:
		return a.viewSettings()
	case ovSkillView:
		return a.viewSkillView()
	case ovHelp:
		return a.viewHelp()
	case ovConfirm:
		return a.viewConfirm()
	}
	return nil
}

func (a *App) handleOverlayKey(msg tea.KeyMsg) tea.Cmd {
	key := msg.String()
	switch a.overlay {
	case ovApproval:
		return a.keyApproval(key)
	case ovPalette:
		return a.keyPalette(key, msg)
	case ovModel:
		return a.keyModelPicker(key, msg)
	case ovThemes:
		return a.keyThemes(key)
	case ovSettings:
		return a.keySettings(key, msg)
	case ovSkillView:
		return a.keySkillView(key)
	case ovHelp:
		switch key {
		case "esc", "enter", "f1", "q":
			a.closeOverlay()
		}
		return nil
	case ovConfirm:
		switch strings.ToLower(key) {
		case "y", "enter":
			action := a.confirmAction
			a.confirmAction = ""
			a.closeOverlay()
			return a.runConfirm(action)
		case "n", "esc":
			a.confirmAction = ""
			a.closeOverlay()
		}
		return nil
	}
	return nil
}

func (a *App) updateOverlayInput(msg tea.Msg) []tea.Cmd {
	switch a.overlay {
	case ovPalette:
		before := a.palInput.Value()
		var cmd tea.Cmd
		a.palInput, cmd = a.palInput.Update(msg)
		if a.palInput.Value() != before {
			a.palCursor = 0
			a.rebuildPalette()
		}
		return []tea.Cmd{cmd}
	case ovModel:
		before := a.mpSearch.Value()
		var cmd tea.Cmd
		a.mpSearch, cmd = a.mpSearch.Update(msg)
		if a.mpSearch.Value() != before {
			a.mpCursor = 0
			a.rebuildModelList()
		}
		return []tea.Cmd{cmd}
	case ovSettings:
		if a.setTab == 0 && a.provSide == 1 {
			if p := a.providerByID(a.settingsProviderID()); p != nil {
				if a.provField == 0 && p.Preset.NeedsKey {
					var cmd tea.Cmd
					a.keyInput, cmd = a.keyInput.Update(msg)
					return []tea.Cmd{cmd}
				}
				if a.provField == 1 {
					var cmd tea.Cmd
					a.urlInput, cmd = a.urlInput.Update(msg)
					return []tea.Cmd{cmd}
				}
			}
		}
		if a.setTab == 1 && a.editor != nil {
			var cmd tea.Cmd
			switch a.editor.field {
			case 0:
				a.editor.nameInput, cmd = a.editor.nameInput.Update(msg)
			case 1:
				a.editor.descInput, cmd = a.editor.descInput.Update(msg)
			case 3:
				a.editor.content, cmd = a.editor.content.Update(msg)
			}
			return []tea.Cmd{cmd}
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Help
// ---------------------------------------------------------------------------

func (a *App) openHelp() {
	a.overlay = ovHelp
}

func (a *App) viewHelp() []string {
	t := a.theme
	boxW := clamp(a.width-8, 54, 78)
	inner := boxW - 4

	var lines []string
	section := func(title string, rows ...[2]string) {
		lines = append(lines, " "+fg(t.Accent, true, false, title))
		for _, r := range rows {
			left := "   " + fg(t.Text, false, false, truncate(r[0], inner/2-2))
			right := fg(t.Muted, false, false, truncate(r[1], inner/2-2))
			lines = append(lines, lrLine(left, right, inner))
		}
		lines = append(lines, "")
	}
	section("Chat",
		[2]string{"Enter", "send message"},
		[2]string{"Alt+Enter / Ctrl+J", "insert a new line"},
		[2]string{"Esc", "stop generating"},
		[2]string{"PgUp / PgDn", "scroll the transcript"},
		[2]string{"Ctrl+Home / Ctrl+End", "jump to top / bottom"},
		[2]string{"Ctrl+O", "toggle reasoning / tool details"},
	)
	section("Sessions & panels",
		[2]string{"Alt+N", "new session"},
		[2]string{"Alt+Up / Alt+Down", "previous / next session"},
		[2]string{"Ctrl+B", "toggle sidebar"},
		[2]string{"Ctrl+K", "command palette"},
		[2]string{"Ctrl+P", "pick provider and model"},
		[2]string{"Ctrl+T", "change theme"},
		[2]string{"Ctrl+,", "settings and providers"},
	)
	section("Approvals & pickers",
		[2]string{"y / a / n", "allow once / always allow / deny"},
		[2]string{"← → + Enter", "choose an option"},
		[2]string{"↑ ↓", "move the selection"},
		[2]string{"Tab / Shift+Tab", "switch tabs or providers"},
		[2]string{"Esc", "close or go back"},
	)
	lines = append(lines, " "+fg(t.Faint, false, false, truncate("Workspace "+a.root(), inner-2)))

	return a.modal("Keyboard shortcuts", lines, boxW, "Esc close")
}

// ---------------------------------------------------------------------------
// Confirm
// ---------------------------------------------------------------------------

func (a *App) openConfirm(action, text string) {
	a.confirmAction = action
	a.overlay = ovConfirm
}

func (a *App) viewConfirm() []string {
	t := a.theme
	boxW := clamp(a.width-12, 44, 64)
	inner := boxW - 4
	lines := []string{""}
	for _, l := range wrapText(a.confirmText(), inner-2) {
		lines = append(lines, " "+fg(t.Text, false, false, l))
	}
	lines = append(lines, "")
	lines = append(lines, " "+fg(t.Faint, false, false, "y confirm · n or Esc cancel"))
	return a.modal("Are you sure?", lines, boxW, "")
}

func (a *App) confirmText() string {
	switch a.confirmAction {
	case "delete-session":
		title := "this session"
		if a.sess != nil && a.sess.Title != "" {
			title = "“" + a.sess.Title + "”"
		}
		return "Delete " + title + " and its whole transcript? This cannot be undone."
	}
	return "Continue?"
}

func (a *App) runConfirm(action string) tea.Cmd {
	switch action {
	case "delete-session":
		if a.sess == nil || a.sess.ID == "" {
			return nil
		}
		id := a.sess.ID
		a.cancelSub()
		if err := a.opt.Mgr.Delete(id); err != nil {
			return a.toastMsg("Could not delete: "+err.Error(), "err")
		}
		a.sessions = a.opt.Store.List()
		a.startDraft()
		return a.toastMsg("Session deleted", "ok")
	}
	return nil
}

// ---------------------------------------------------------------------------
// Approval modal
// ---------------------------------------------------------------------------

func (a *App) currentApproval() *agent.Approval {
	if len(a.approvals) == 0 {
		return nil
	}
	return &a.approvals[0]
}

func (a *App) viewApproval() []string {
	ap := a.currentApproval()
	if ap == nil {
		return nil
	}
	t := a.theme
	boxW := clamp(a.width-10, 48, 76)
	inner := boxW - 4

	args := map[string]any{}
	_ = json.Unmarshal([]byte(ap.Args), &args)

	action := "use " + ap.Name
	switch ap.Name {
	case "bash":
		action = "run a command"
	case "write_file":
		action = "create or overwrite a file"
	case "edit_file":
		action = "edit a file"
	}
	var lines []string
	lines = append(lines, "")
	lines = append(lines, " "+fg(t.Warn, true, false, "◆")+" "+fg(t.Text, true, false, "bivir wants to "+action))
	lines = append(lines, "")

	preview := approvalPreview(ap.Name, args, ap.Summary, inner-3)
	for _, pl := range preview {
		lines = append(lines, "P3: "+fg(t.TextSub, false, false, pl))
	}
	lines = append(lines, "")

	// Buttons
	alwaysLabel := "Always allow"
	if ansi.StringWidth("  Allow once    "+alwaysLabel+"    Deny  ")+8 <= inner {
		alwaysLabel = "Always allow " + ap.Name
	}
	labels := []string{"Allow once", alwaysLabel, "Deny"}
	var btns []string
	for i, lab := range labels {
		if i == a.aprCursor {
			color := t.AccentInk
			bgc := t.Accent
			if i == 2 {
				bgc = t.Danger
				color = t.BG
			}
			btns = append(btns, st(color, bgc).Bold(true).Render(" "+lab+" "))
		} else {
			btns = append(btns, fg(t.Muted, false, false, " "+lab+" "))
		}
	}
	lines = append(lines, " "+strings.Join(btns, " "))
	if len(a.approvals) > 1 {
		lines = append(lines, " "+fg(t.Faint, false, false, fmt.Sprintf("+%d more requests waiting", len(a.approvals)-1)))
	}
	return a.modal("Permission needed", lines, boxW, "y allow once · a always allow · n deny · ←/→ then Enter")
}

func approvalPreview(name string, args map[string]any, summary string, width int) []string {
	if width < 8 {
		width = 8
	}
	var out []string
	switch name {
	case "bash":
		cmd := sanitize(strings.ReplaceAll(argString(args, "command"), "\t", "  "))
		for _, l := range wrapText(cmd, width-2) {
			out = append(out, l)
		}
	case "write_file":
		out = append(out, "path: "+sanitize(argString(args, "path")))
		content := strings.ReplaceAll(sanitize(argString(args, "content")), "\t", "  ")
		cl := strings.Split(strings.TrimRight(content, "\n"), "\n")
		if len(cl) > 6 {
			cl = cl[:6]
		}
		for _, l := range cl {
			out = append(out, "+ "+truncate(l, width-2))
		}
	case "edit_file":
		out = append(out, "path: "+sanitize(argString(args, "path")))
		for _, l := range wrapText("- "+strings.ReplaceAll(sanitize(argString(args, "old_string")), "\t", "  "), width-2) {
			out = append(out, truncate(l, width))
		}
		for _, l := range wrapText("+ "+strings.ReplaceAll(sanitize(argString(args, "new_string")), "\t", "  "), width-2) {
			out = append(out, truncate(l, width))
		}
	default:
		for _, l := range wrapText(sanitize(summary), width-2) {
			out = append(out, l)
		}
	}
	if len(out) > 9 {
		out = append(out[:8], "…")
	}
	return out
}

func (a *App) keyApproval(key string) tea.Cmd {
	ap := a.currentApproval()
	if ap == nil {
		a.closeOverlay()
		return nil
	}
	switch key {
	case "left", "shift+tab", "h":
		a.aprCursor = (a.aprCursor + 2) % 3
	case "right", "tab", "l":
		a.aprCursor = (a.aprCursor + 1) % 3
	case "esc", "n", "N":
		return a.decideApproval("deny")
	case "y", "Y", "1":
		return a.decideApproval("once")
	case "a", "A", "2":
		return a.decideApproval("always")
	case "3":
		return a.decideApproval("deny")
	case "enter":
		switch a.aprCursor {
		case 0:
			return a.decideApproval("once")
		case 1:
			return a.decideApproval("always")
		default:
			return a.decideApproval("deny")
		}
	}
	return nil
}

func (a *App) decideApproval(decision string) tea.Cmd {
	ap := a.currentApproval()
	if ap == nil || a.sess == nil {
		return nil
	}
	if err := a.opt.Mgr.Approve(a.sess.ID, ap.ID, decision); err != nil {
		return a.toastMsg(err.Error(), "warn")
	}
	return nil
}

// ---------------------------------------------------------------------------
// Command palette
// ---------------------------------------------------------------------------

func (a *App) openPalette() tea.Cmd {
	a.palInput.SetValue("")
	a.palInput.Focus()
	a.palInput.CursorEnd()
	a.palCursor = 0
	a.rebuildPalette()
	a.overlay = ovPalette
	return nil
}

func (a *App) rebuildPalette() {
	type cmd struct {
		icon, label, hint string
		run               func() tea.Cmd
	}
	cmds := []cmd{
		{"＋", "New session", "Alt N", func() tea.Cmd { return a.newSession() }},
		{"◉", "Pick provider and model…", "Ctrl P", func() tea.Cmd { return a.openModelPicker() }},
		{"◐", "Change theme…", "Ctrl T", func() tea.Cmd { return a.openThemes(ovNone) }},
		{"⚙", "Open settings", "Ctrl ,", func() tea.Cmd { return a.openSettings(0) }},
		{"◈", "Manage skills", "", func() tea.Cmd { return a.openSettings(1) }},
		{"◧", "Toggle sidebar", "Ctrl B", func() tea.Cmd {
			if a.width >= 76 {
				a.sidebarOpen = !a.sidebarOpen
				a.resizeInput()
			}
			return nil
		}},
		{"◫", "Toggle details (reasoning, tool output)", "Ctrl O", func() tea.Cmd {
			a.verbose = !a.verbose
			a.invalidateChat()
			return a.toastMsg("Details "+onOff(a.verbose), "info")
		}},
		{"?", "Keyboard shortcuts", "F1", func() tea.Cmd { a.openHelp(); return nil }},
	}
	if a.sess != nil && a.sess.ID != "" {
		cmds = append(cmds, cmd{"✕", "Delete current session…", "", func() tea.Cmd {
			a.openConfirm("delete-session", "")
			return nil
		}})
	}
	if a.sess != nil {
		for _, sk := range a.skillsList {
			id := sk.ID
			attached := false
			for _, x := range a.sess.Skills {
				if x == id {
					attached = true
				}
			}
			label := "Attach skill: " + id
			if attached {
				label = "Detach skill: " + id
			}
			cmds = append(cmds, cmd{"◈", label, "skill", func() tea.Cmd { return a.toggleSkillAttach(id) }})
		}
	}
	for _, s := range a.sessions {
		if s.ID == a.sessionID() {
			continue
		}
		id, title := s.ID, s.Title
		cmds = append(cmds, cmd{"›", "Open session: " + title, "session", func() tea.Cmd { return a.openSession(id, true) }})
		if len(cmds) > 60 {
			break
		}
	}
	for _, th := range ThemeList {
		id := th.ID
		name := th.Name
		cmds = append(cmds, cmd{"◐", "Theme: " + name, "theme", func() tea.Cmd { return a.saveTheme(id) }})
	}

	q := strings.ToLower(strings.TrimSpace(a.palInput.Value()))
	words := strings.Fields(q)
	a.palItems = a.palItems[:0]
	for _, c := range cmds {
		label := strings.ToLower(c.label + " " + c.hint)
		ok := true
		for _, w := range words {
			if !strings.Contains(label, w) {
				ok = false
				break
			}
		}
		if ok {
			a.palItems = append(a.palItems, paletteItem{icon: c.icon, label: c.label, hint: c.hint, run: c.run})
		}
	}
	a.palCursor = clamp(a.palCursor, 0, maxInt(0, len(a.palItems)-1))
}

func (a *App) viewPalette() []string {
	t := a.theme
	boxW := clamp(a.width-10, 52, 74)
	inner := boxW - 4
	maxRows := clamp(a.height-12, 4, 14)

	lines := []string{"P3: " + a.palInput.View()}
	lines = append(lines, fg(t.Border, false, false, strings.Repeat("╌", inner)))
	a.rebuildPalette()
	if len(a.palItems) == 0 {
		lines = append(lines, " "+fg(t.Faint, false, true, "Nothing matches. Try “theme”, “model”, “session”…"))
	} else {
		offset := 0
		if a.palCursor >= maxRows {
			offset = a.palCursor - maxRows + 1
		}
		rows := 0
		for i := offset; i < len(a.palItems) && rows < maxRows; i, rows = i+1, rows+1 {
			it := a.palItems[i]
			sel := i == a.palCursor
			mark := "  "
			label := fg(t.TextSub, false, false, it.label)
			icon := fg(t.Muted, false, false, it.icon)
			if sel {
				mark = fg(t.Accent, true, false, "▸") + " "
				label = fg(t.Text, true, false, it.label)
				icon = fg(t.Accent, false, false, it.icon)
			}
			prefix := mark + icon + " "
			hint := ""
			if it.hint != "" && it.hint != "theme" && it.hint != "skill" && it.hint != "session" {
				hint = fg(t.Faint, false, false, it.hint)
			}
			row := lrLine(prefix+label, hint, inner)
			if sel {
				lines = append(lines, "SEL:"+row)
			} else {
				lines = append(lines, row)
			}
		}
	}
	return a.modal("Commands", lines, boxW, "↑↓ navigate · Enter run · Esc close")
}

func (a *App) keyPalette(key string, msg tea.KeyMsg) tea.Cmd {
	switch key {
	case "esc":
		a.closeOverlay()
	case "up", "ctrl+p":
		if a.palCursor > 0 {
			a.palCursor--
		}
	case "down", "ctrl+n":
		if a.palCursor < len(a.palItems)-1 {
			a.palCursor++
		}
	case "enter":
		if a.palCursor >= 0 && a.palCursor < len(a.palItems) {
			run := a.palItems[a.palCursor].run
			a.closeOverlay()
			if run != nil {
				return run()
			}
		}
	default:
		return tea.Batch(a.updateOverlayInput(msg)...)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Themes overlay
// ---------------------------------------------------------------------------

func (a *App) openThemes(returnTo overlayKind) tea.Cmd {
	a.thFromSettings = returnTo == ovSettings
	a.thCursor = ThemeIndex(a.conf.Theme)
	a.applyTheme(ThemeList[a.thCursor])
	a.overlay = ovThemes
	return nil
}

func (a *App) saveTheme(id string) tea.Cmd {
	if err := a.opt.Cfg.Update(func(c *config.Config) { c.Theme = id }); err != nil {
		return a.toastMsg("Could not save theme: "+err.Error(), "err")
	}
	a.conf = a.opt.Cfg.Get()
	th := ThemeByID(id)
	a.savedTheme = th.ID
	a.applyTheme(th)
	return nil
}

func swatch(hex string) string {
	return st("", hex).Render("  ")
}

// themeRow renders one theme row (width <= inner) using the current theme.
func (a *App) themeRow(i int, inner int) string {
	th := ThemeList[i]
	t := a.theme
	sel := i == a.thCursor
	mark := "  "
	if sel {
		mark = fg(t.Accent, true, false, "▸") + " "
	}
	name := pad(th.Name, 11)
	nameStyled := fg(t.TextSub, false, false, name)
	if sel {
		nameStyled = fg(t.Text, true, false, name)
	}
	sw := swatch(th.BG) + swatch(th.Panel2) + swatch(th.Accent) + swatch(th.Text)
	mode := "dark"
	if th.Light {
		mode = "light"
	}
	tail := fg(t.Faint, false, false, mode)
	if th.ID == a.savedTheme {
		tail += " " + fg(t.OK, true, false, "✓")
	}
	row := pad(mark+nameStyled, 15) + sw + "  " + tail
	return pad(row, inner)
}

func (a *App) viewThemes() []string {
	boxW := clamp(a.width-16, 46, 58)
	inner := boxW - 4
	var lines []string
	for i := range ThemeList {
		row := a.themeRow(i, inner)
		if i == a.thCursor {
			lines = append(lines, "SEL:"+row)
		} else {
			lines = append(lines, row)
		}
	}
	return a.modal("Theme", lines, boxW, "↑↓ preview live · Enter save · Esc cancel")
}

func (a *App) keyThemes(key string) tea.Cmd {
	switch key {
	case "up", "k":
		if a.thCursor > 0 {
			a.thCursor--
			a.applyTheme(ThemeList[a.thCursor])
		}
	case "down", "j":
		if a.thCursor < len(ThemeList)-1 {
			a.thCursor++
			a.applyTheme(ThemeList[a.thCursor])
		}
	case "enter":
		id := ThemeList[a.thCursor].ID
		a.savedTheme = id
		cmd := a.saveTheme(id)
		if a.thFromSettings {
			a.overlay = ovSettings
			a.setTab = 2
		} else {
			a.overlay = ovNone
			a.input.Focus()
			a.resizeInput()
		}
		if cmd == nil {
			return a.toastMsg(ThemeByID(id).Name+" theme saved", "ok")
		}
		return cmd
	case "esc":
		a.thCursor = ThemeIndex(a.savedTheme)
		a.applyTheme(ThemeByID(a.savedTheme))
		if a.thFromSettings {
			a.overlay = ovSettings
			a.setTab = 2
		} else {
			a.overlay = ovNone
			a.input.Focus()
			a.resizeInput()
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Model picker
// ---------------------------------------------------------------------------

func (a *App) openModelPicker() tea.Cmd {
	a.mpProvider = a.currentProvider()
	a.mpSearch.SetValue("")
	a.mpSearch.Focus()
	a.mpCursor = 0
	a.rebuildModelList()
	// preselect the current model
	cur := a.modelOf()
	for i, m := range a.mpList {
		if m == cur {
			a.mpCursor = i
			break
		}
	}
	a.overlay = ovModel
	return a.ensureModels(a.mpProvider, false)
}

func (a *App) ensureModels(id string, force bool) tea.Cmd {
	if id == "" || a.fetching[id] {
		return nil
	}
	if _, ok := a.modelCache[id]; ok && !force {
		return nil
	}
	p := a.providerByID(id)
	if p == nil || !p.Configured {
		return nil
	}
	a.fetching[id] = true
	return fetchModelsCmd(a.opt.Mgr, id)
}

func (a *App) rebuildModelList() {
	p := a.providerByID(a.mpProvider)
	a.mpList = a.mpList[:0]
	a.mpCustomOK = false
	if p == nil {
		return
	}
	q := strings.ToLower(strings.TrimSpace(a.mpSearch.Value()))
	exact := false
	for _, m := range p.Models {
		lm := strings.ToLower(m)
		if q == "" || strings.Contains(lm, q) {
			a.mpList = append(a.mpList, m)
			if lm == q {
				exact = true
			}
		}
	}
	a.mpCustomOK = q != "" && !exact
	a.mpCursor = clamp(a.mpCursor, 0, a.mpRowCount()-1)
}

func (a *App) mpRowCount() int {
	n := len(a.mpList)
	if a.mpCustomOK {
		n++
	}
	return n
}

func (a *App) viewModelPicker() []string {
	t := a.theme
	boxW := clamp(a.width-8, 54, 78)
	inner := boxW - 4
	maxRows := clamp(a.height-13, 4, 14)

	p := a.providerByID(a.mpProvider)
	idx := a.providerIndex(a.mpProvider)

	var lines []string
	provName := "—"
	status := ""
	if p != nil {
		provName = p.Name
		if p.Configured {
			status = fg(t.OK, false, false, "● connected")
		} else {
			status = fg(t.Warn, false, false, "○ not connected")
		}
	}
	provLine := fg(t.Faint, false, false, "‹ ") + fg(t.Accent, true, false, provName) + fg(t.Faint, false, false, " ›") +
		"  " + fg(t.Faint, false, false, fmt.Sprintf("%d/%d", idx+1, len(a.providers)))
	lines = append(lines, lrLine(" "+provLine, status+" ", inner))
	a.mpSearch.Width = maxInt(20, inner-4)
	lines = append(lines, "P3: "+a.mpSearch.View())
	lines = append(lines, fg(t.Border, false, false, strings.Repeat("╌", inner)))

	bodyRows := maxRows
	if p == nil {
		lines = append(lines, " "+fg(t.Danger, false, false, "Provider not found"))
	} else if !p.Configured {
		lines = append(lines, "")
		lines = append(lines, " "+fg(t.Text, true, false, p.Name+" isn't connected yet"))
		for _, l := range wrapText(providerUnconfiguredHint(p), inner-3) {
			lines = append(lines, " "+fg(t.Muted, false, false, l))
		}
		lines = append(lines, "")
		lines = append(lines, " "+fg(t.Accent, false, false, "Enter")+fg(t.Muted, false, false, "  open provider settings"))
		bodyRows -= 7
	} else {
		if p.Err != "" {
			for _, l := range wrapText("Model list error: "+p.Err, inner-3) {
				lines = append(lines, " "+fg(t.Warn, false, false, l))
			}
		} else if a.fetching[a.mpProvider] && len(p.Models) == 0 {
			lines = append(lines, " "+fg(t.Muted, false, false, a.spinner()+" Loading models from the provider…"))
		}
		// Windowed list
		n := a.mpRowCount()
		offset := 0
		if a.mpCursor >= maxRows {
			offset = a.mpCursor - maxRows + 1
		}
		shown := 0
		for i := offset; i < n && shown < maxRows; i, shown = i+1, shown+1 {
			sel := i == a.mpCursor
			var row string
			if i < len(a.mpList) {
				m := a.mpList[i]
				mark := "  "
				if sel {
					mark = fg(t.Accent, true, false, "▸") + " "
				}
				current := m == a.modelOf() && a.mpProvider == a.currentProvider()
				name := fg(t.TextSub, false, false, truncate(m, inner-6))
				if sel {
					name = fg(t.Text, true, false, truncate(m, inner-6))
				} else if current {
					name = fg(t.Text, false, false, truncate(m, inner-6))
				}
				tail := ""
				if current {
					tail = fg(t.OK, true, false, "✓ current")
				}
				row = lrLine(mark+name, tail+" ", inner)
			} else {
				q := strings.TrimSpace(a.mpSearch.Value())
				mark := "  "
				if sel {
					mark = fg(t.Accent, true, false, "▸") + " "
				}
				row = mark + fg(t.Accent, false, false, "Use custom model: ") + fg(t.Text, true, false, truncate(q, inner-30))
			}
			if sel {
				lines = append(lines, "SEL:"+row)
			} else {
				lines = append(lines, row)
			}
		}
		if n == 0 {
			lines = append(lines, " "+fg(t.Faint, false, true, "No models match “"+truncate(a.mpSearch.Value(), inner-24)+"”"))
			lines = append(lines, " "+fg(t.Muted, false, false, "Type a full model id and press Enter to use it as a custom model."))
		}
	}
	_ = bodyRows
	hint := "↑↓ select · Enter use · Tab switch provider · Esc close"
	if p != nil && !p.Configured {
		hint = "Enter open provider settings · Tab switch provider · Esc close"
	}
	return a.modal("Choose model", lines, boxW, hint)
}

func providerUnconfiguredHint(p *ProviderInfo) string {
	if p == nil {
		return ""
	}
	if p.Preset.NeedsKey && p.Preset.EnvKey != "" {
		return "Add an API key in Settings → Providers, or set the " + p.Preset.EnvKey + " environment variable."
	}
	if p.Preset.NeedsKey {
		return "Add an API key in Settings → Providers."
	}
	return "Set the base URL in Settings → Providers."
}

func (a *App) keyModelPicker(key string, msg tea.KeyMsg) tea.Cmd {
	switch key {
	case "esc":
		a.closeOverlay()
	case "up", "ctrl+p":
		if a.mpCursor > 0 {
			a.mpCursor--
		}
	case "down", "ctrl+n":
		if a.mpCursor < a.mpRowCount()-1 {
			a.mpCursor++
		}
	case "tab", "shift+tab":
		idx := a.providerIndex(a.mpProvider)
		n := len(a.providers)
		if n == 0 {
			return nil
		}
		if key == "tab" {
			idx = (idx + 1) % n
		} else {
			idx = (idx - 1 + n) % n
		}
		a.mpProvider = a.providers[idx].Preset.ID
		a.mdSearchReset()
		return a.ensureModels(a.mpProvider, false)
	case "enter":
		p := a.providerByID(a.mpProvider)
		if p == nil {
			return nil
		}
		if !p.Configured {
			// open provider settings for this provider
			a.closeOverlay()
			a.provInit = true
			a.provIdx = a.providerIndex(a.mpProvider)
			return a.openSettings(0)
		}
		if len(a.mpList) == 0 && !a.mpCustomOK {
			return a.toastMsg("No model selected — type a model id first", "warn")
		}
		var model string
		if a.mpCursor < len(a.mpList) {
			model = a.mpList[a.mpCursor]
		} else {
			model = strings.TrimSpace(a.mpSearch.Value())
		}
		if model == "" {
			return nil
		}
		pid := a.mpProvider
		a.closeOverlay()
		cmd := a.setSessionModel(pid, model)
		if cmd != nil {
			return cmd
		}
		return nil
	default:
		return tea.Batch(a.updateOverlayInput(msg)...)
	}
	return nil
}

func (a *App) mdSearchReset() {
	a.mpSearch.SetValue("")
	a.mpSearch.Focus()
	a.mpCursor = 0
	a.rebuildModelList()
}

func (a *App) setSessionModel(pid, model string) tea.Cmd {
	if a.sess == nil {
		a.startDraft()
	}
	if a.sess.ID == "" {
		a.sess.Provider = pid
		a.sess.Model = model
		return nil
	}
	if a.running {
		return a.toastMsg("Still responding — press Esc to stop before switching models", "warn")
	}
	sess, err := a.opt.Mgr.UpdateSession(a.sess.ID, func(s *store.Session) error {
		s.Provider = pid
		s.Model = model
		return nil
	})
	if err != nil {
		return a.toastMsg(err.Error(), "err")
	}
	a.sess.Provider = sess.Provider
	a.sess.Model = sess.Model
	a.sess.UpdatedAt = sess.UpdatedAt
	a.updateSessionSummary(a.sess)
	return nil
}

// ---------------------------------------------------------------------------
// Skill viewer
// ---------------------------------------------------------------------------

func (a *App) openSkillView(id string) tea.Cmd {
	sk, ok := a.opt.Skills.Get(id)
	if !ok {
		return a.toastMsg("Skill not found", "err")
	}
	a.svSkill = sk
	a.svContent = sk.Body
	a.svFiles = append([]string(nil), sk.Files...)
	a.svScroll = 0
	if a.overlay == ovSettings {
		a.svReturn = ovSettings
	} else {
		a.svReturn = ovNone
	}
	a.overlay = ovSkillView
	return nil
}

func (a *App) viewSkillView() []string {
	t := a.theme
	boxW := clamp(a.width-8, 56, 88)
	inner := boxW - 4
	maxBody := clamp(a.height-5, 14, 30) - 7
	md := a.renderMarkdown(a.svContent, inner-2)
	md = append(md, "", fg(t.Faint, false, true, "Bundled files: "+fileListText(a.svFiles)))
	bodyH := clamp(len(md), 4, maxBody)

	lines := []string{
		" " + fg(t.Text, true, false, a.svSkill.Name) + "  " + fg(t.Faint, false, false, a.svSkill.SourceLabel),
		" " + fg(t.Faint, false, false, truncate(a.svSkill.Dir, inner-2)),
		fg(t.Border, false, false, strings.Repeat("╌", inner)),
	}
	maxScroll := maxInt(0, len(md)-bodyH)
	a.svScroll = clamp(a.svScroll, 0, maxScroll)
	end := minInt(len(md), a.svScroll+bodyH)
	for i := a.svScroll; i < end; i++ {
		lines = append(lines, " "+md[i])
	}
	for len(lines) < 3+bodyH {
		lines = append(lines, "")
	}
	hint := "↑↓ scroll · PgUp/PgDn page · Esc back"
	if maxScroll > 0 {
		hint = fmt.Sprintf("lines %d–%d of %d · ↑↓ scroll · Esc back", a.svScroll+1, clamp(end, 1, len(md)), len(md))
	}
	return a.modal("Skill", lines, boxW, hint)
}

func fileListText(files []string) string {
	if len(files) == 0 {
		return "none"
	}
	if len(files) > 6 {
		return strings.Join(files[:6], ", ") + fmt.Sprintf(" (+%d more)", len(files)-6)
	}
	return strings.Join(files, ", ")
}

func (a *App) keySkillView(key string) tea.Cmd {
	switch key {
	case "esc", "enter", "q":
		if a.svReturn == ovSettings {
			a.overlay = ovSettings
			a.setTab = 1
		} else {
			a.closeOverlay()
		}
	case "up", "k":
		a.svScroll -= 1
	case "down", "j":
		a.svScroll += 1
	case "pgup", "b":
		a.svScroll -= a.skillPage()
	case "pgdown", " ":
		a.svScroll += a.skillPage()
	case "g", "home":
		a.svScroll = 0
	case "G", "end":
		a.svScroll = 1 << 30
	}
	return nil
}

func (a *App) skillPage() int {
	h := clamp(a.height-5, 14, 30) - 7
	if h < 4 {
		h = 4
	}
	return h - 2
}

// ---------------------------------------------------------------------------
// Settings
// ---------------------------------------------------------------------------

func (a *App) providerIndex(id string) int {
	for i := range a.providers {
		if a.providers[i].Preset.ID == id {
			return i
		}
	}
	return 0
}

func (a *App) settingsProviderID() string {
	if a.provIdx < 0 || a.provIdx >= len(a.providers) {
		return ""
	}
	return a.providers[a.provIdx].Preset.ID
}

func (a *App) openSettings(tab int) tea.Cmd {
	a.conf = a.opt.Cfg.Get()
	a.rebuildProviders()
	a.overlay = ovSettings
	return a.enterSettingsTab(tab)
}

func (a *App) enterSettingsTab(tab int) tea.Cmd {
	if tab < 0 {
		tab = 0
	}
	if tab > 3 {
		tab = 3
	}
	a.setTab = tab
	a.editor = nil
	a.skillConfirm = ""
	a.testState = ""
	a.testMsg = ""
	var cmd tea.Cmd
	switch tab {
	case 0:
		if !a.provInit {
			a.provInit = true
			cur := a.currentProvider()
			if cur == "" {
				cur = "anthropic"
			}
			a.provIdx = a.providerIndex(cur)
		}
		a.provIdx = clamp(a.provIdx, 0, maxInt(0, len(a.providers)-1))
		a.provSide = 0
		a.loadProviderForm()
	case 1:
		a.skillsIdx = clamp(a.skillsIdx, 0, maxInt(0, len(a.skillsList)-1))
	case 2:
		a.thCursor = ThemeIndex(a.savedTheme)
		a.applyTheme(ThemeList[a.thCursor])
	case 3:
		a.behaviorIdx = 0
		for i, m := range []string{"ask", "auto", "readonly"} {
			if m == a.conf.PermissionMode {
				a.behaviorIdx = i
			}
		}
	}
	a.syncAllFocus()
	return cmd
}

func (a *App) leaveSettingsTab() {
	if a.setTab == 2 && a.theme.ID != a.savedTheme {
		a.applyTheme(ThemeByID(a.savedTheme))
	}
	if a.setTab == 1 {
		a.editor = nil
		a.skillConfirm = ""
	}
}

func (a *App) switchSettingsTab(dir int) {
	if a.setTab == 1 && a.editor != nil {
		return // Tab moves between fields inside the skill editor
	}
	a.leaveSettingsTab()
	next := (a.setTab + dir + 4) % 4
	a.enterSettingsTab(next)
}

// --- provider form -----------------------------------------------------------

func (a *App) loadProviderForm() {
	p := a.providerByID(a.settingsProviderID())
	if p == nil {
		return
	}
	a.keyInput.SetValue("")
	a.urlInput.SetValue(p.BaseURL)
	switch {
	case !p.Preset.NeedsKey:
		a.keyInput.Placeholder = "not needed for this provider"
	case p.KeySource == "env":
		a.keyInput.Placeholder = "using " + p.Preset.EnvKey + " from environment — paste to override"
	case p.HasKey:
		a.keyInput.Placeholder = "a key is saved — paste a new one to replace it"
	default:
		a.keyInput.Placeholder = "paste your API key…"
	}
	if p.Preset.ID == "custom" {
		a.urlInput.Placeholder = "https://api.example.com/v1"
	} else {
		a.urlInput.Placeholder = p.Preset.BaseURL
	}
	a.urlInput.CursorEnd()
	a.keyInput.CursorEnd()
	a.provField = 0
	a.testState = ""
	a.testMsg = ""
	if f := a.provFields(); len(f) > 0 {
		a.provField = f[0]
	}
	a.syncAllFocus()
}

func (a *App) provFields() []int {
	p := a.providerByID(a.settingsProviderID())
	if p == nil {
		return nil
	}
	var f []int
	if p.Preset.NeedsKey {
		f = append(f, 0) // API key
	}
	f = append(f, 1, 2, 3) // base URL, Save, Test
	return f
}

func (a *App) moveProvField(dir int) {
	fields := a.provFields()
	if len(fields) == 0 {
		return
	}
	idx := 0
	for i, f := range fields {
		if f == a.provField {
			idx = i
		}
	}
	idx = (idx + dir + len(fields)) % len(fields)
	a.provField = fields[idx]
	a.syncAllFocus()
}

// syncAllFocus updates which overlay input owns the keyboard.
func (a *App) syncAllFocus() {
	a.keyInput.Blur()
	a.urlInput.Blur()
	if a.editor != nil {
		a.editor.nameInput.Blur()
		a.editor.descInput.Blur()
		a.editor.content.Blur()
	}
	if a.overlay == ovSettings {
		if a.setTab == 0 && a.provSide == 1 {
			p := a.providerByID(a.settingsProviderID())
			if p != nil {
				if a.provField == 0 && p.Preset.NeedsKey {
					a.keyInput.Focus()
					a.keyInput.CursorEnd()
				}
				if a.provField == 1 {
					a.urlInput.Focus()
					a.urlInput.CursorEnd()
				}
			}
		}
		if a.setTab == 1 && a.editor != nil {
			a.editor.nameInput.Blur()
			a.editor.descInput.Blur()
			a.editor.content.Blur()
			switch a.editor.field {
			case 0:
				a.editor.nameInput.Focus()
				a.editor.nameInput.CursorEnd()
			case 1:
				a.editor.descInput.Focus()
				a.editor.descInput.CursorEnd()
			case 3:
				a.editor.content.Focus()
			}
		}
	}
}

// saveProvider persists the provider form. It returns false when validation failed.
func (a *App) saveProvider(silent bool) (bool, tea.Cmd) {
	p := a.providerByID(a.settingsProviderID())
	if p == nil {
		return false, nil
	}
	id := p.Preset.ID
	rawURL := strings.TrimRight(strings.TrimSpace(a.urlInput.Value()), "/")
	if id == "custom" && rawURL == "" {
		return false, a.toastMsg("Base URL is required for a custom endpoint", "err")
	}
	key := strings.TrimSpace(a.keyInput.Value())
	storedURL := rawURL
	if rawURL == p.Preset.BaseURL {
		storedURL = ""
	}
	err := a.opt.Cfg.Update(func(c *config.Config) {
		pc := c.Providers[id]
		if key != "" {
			pc.APIKey = key
		}
		pc.BaseURL = storedURL
		c.Providers[id] = pc
	})
	if err != nil {
		return false, a.toastMsg("Could not save: "+err.Error(), "err")
	}
	name := p.Name
	a.conf = a.opt.Cfg.Get()
	delete(a.modelCache, id)
	delete(a.modelErr, id)
	a.fetching[id] = false
	a.rebuildProviders()
	a.loadProviderForm()
	a.syncAllFocus()
	if !silent {
		return true, a.toastMsg(name+" saved", "ok")
	}
	return true, nil
}

func (a *App) clearProviderKey() tea.Cmd {
	p := a.providerByID(a.settingsProviderID())
	if p == nil {
		return nil
	}
	id := p.Preset.ID
	if err := a.opt.Cfg.Update(func(c *config.Config) {
		pc := c.Providers[id]
		pc.APIKey = ""
		c.Providers[id] = pc
	}); err != nil {
		return a.toastMsg("Could not update: "+err.Error(), "err")
	}
	a.conf = a.opt.Cfg.Get()
	delete(a.modelCache, id)
	delete(a.modelErr, id)
	a.rebuildProviders()
	a.loadProviderForm()
	a.syncAllFocus()
	return a.toastMsg("Saved API key removed", "ok")
}

func (a *App) testProvider() tea.Cmd {
	ok, cmd := a.saveProvider(true)
	if !ok {
		return cmd
	}
	id := a.settingsProviderID()
	p := a.providerByID(id)
	if p == nil {
		return nil
	}
	if !p.Configured {
		a.testState = "err"
		a.testMsg = "Not connected yet — fill in the missing details first"
		return nil
	}
	if c := a.ensureModels(id, true); c != nil {
		a.testState = "loading"
		a.testMsg = ""
		a.syncAllFocus()
		return c
	}
	return nil
}

func (a *App) viewProvidersPane(inner, bodyH int) []string {
	t := a.theme
	leftW := 22
	if inner < 80 {
		leftW = 18
	}
	rightW := inner - leftW - 3 // " │ "
	if rightW < 20 {
		rightW = 20
	}
	// --- left column: provider list windowed
	left := make([]string, 0, bodyH)
	window := bodyH - 2
	if window < 3 {
		window = 3
	}
	offset := 0
	if a.provIdx >= window {
		offset = a.provIdx - window + 1
	}
	left = append(left, fg(t.Faint, false, false, " Providers"))
	for i := offset; i < len(a.providers) && len(left) < bodyH; i++ {
		p := a.providers[i]
		sel := i == a.provIdx
		dot := fg(t.Faint, false, false, "○")
		if p.Configured {
			dot = fg(t.OK, false, false, "●")
		}
		mark := "  "
		name := fg(t.TextSub, false, false, pad(truncate(p.Name, leftW-4), leftW-4))
		if sel {
			mark = fg(t.Accent, true, false, "▸") + " "
			dot = fg(t.Accent, false, false, strings.TrimSpace(ansi.Strip(dot)))
			if a.provSide == 0 {
				name = fg(t.Text, true, false, pad(truncate(p.Name, leftW-4), leftW-4))
			} else {
				name = fg(t.Text, false, false, pad(truncate(p.Name, leftW-4), leftW-4))
			}
		}
		line := mark + dot + " " + name
		left = append(left, line)
	}
	for len(left) < bodyH {
		left = append(left, "")
	}

	// --- right column: provider detail
	p := a.providerByID(a.settingsProviderID())
	if p == nil {
		return []string{" No provider selected"}
	}
	var right []string
	add := func(s string) { right = append(right, s) }

	status := fg(t.Muted, false, false, "○ not connected")
	if p.Configured {
		status = fg(t.OK, false, false, "● connected")
	}
	add(fg(t.Text, true, false, p.Name) + "  " + fg(t.Faint, false, false, kindLabel(p.Preset.Kind)) + "  " + status)
	add("")

	{
		// API key field
		if p.Preset.NeedsKey {
			focused := a.provSide == 1 && a.provField == 0
			label := fg(t.Muted, false, false, "API key")
			if focused {
				label = fg(t.Accent, true, false, "API key")
			}
			val := a.keyInput.View()
			add(label + "  " + val)
			meta := ""
			switch {
			case p.KeySource == "env":
				meta = "from $" + p.Preset.EnvKey
			case p.KeySource == "config":
				meta = "saved in config"
			}
			if meta != "" {
				add("         " + fg(t.Faint, false, false, meta))
			}
		}
		// Base URL field
		focused := a.provSide == 1 && a.provField == 1
		label := fg(t.Muted, false, false, "Base URL")
		if focused {
			label = fg(t.Accent, true, false, "Base URL")
		}
		add(label + "  " + a.urlInput.View())
		if p.Preset.BaseURL != "" && strings.TrimRight(a.urlInput.Value(), "/") != p.Preset.BaseURL && strings.TrimSpace(a.urlInput.Value()) != "" {
			add("          " + fg(t.Faint, false, false, "default: "+truncate(p.Preset.BaseURL, rightW-14)))
		}
		add("")

		// Buttons
		saveBtn := st(t.TextSub, t.Panel3).Render(" Save ")
		testBtn := st(t.TextSub, t.Panel3).Render(" Test connection ")
		if a.provSide == 1 && a.provField == 2 {
			saveBtn = st(t.AccentInk, t.Accent).Bold(true).Render(" Save ")
		}
		if a.provSide == 1 && a.provField == 3 {
			testBtn = st(t.AccentInk, t.Accent).Bold(true).Render(" Test connection ")
		}
		buttons := " " + saveBtn + "  " + testBtn
		if p.KeySource == "config" && a.provSide == 1 {
			buttons += "  " + fg(t.Danger, false, false, "[x] remove key")
		}
		add(buttons)
		// test result
		switch a.testState {
		case "loading":
			add(" " + fg(t.Muted, false, false, a.spinner()+" Testing connection…"))
		case "ok":
			for i, l := range wrapText(a.testMsg, rightW-3) {
				if i == 0 {
					add(" " + fg(t.OK, false, false, "✓ "+l))
				} else {
					add("   " + fg(t.OK, false, false, l))
				}
			}
		case "err":
			for i, l := range wrapText(a.testMsg, rightW-3) {
				if i == 0 {
					add(" " + fg(t.Danger, false, false, "✗ "+l))
				} else {
					add("   " + fg(t.Danger, false, false, l))
				}
			}
		}
		add("")
		// Models summary
		presetN := len(p.Preset.Models)
		liveN := len(a.modelCache[p.Preset.ID])
		if len(p.Models) > 0 {
			add(fg(t.Muted, false, false, fmt.Sprintf("Models in picker: %d", len(p.Models))) + fg(t.Faint, false, false, fmt.Sprintf("  (%d suggested, %d live)", presetN, liveN)))
			chips := ""
			for i, m := range p.Models {
				if i >= 3 {
					chips += fg(t.Faint, false, false, fmt.Sprintf(" +%d more", len(p.Models)-3))
					break
				}
				if i > 0 {
					chips += fg(t.Faint, false, false, " · ")
				}
				chips += fg(t.TextSub, false, false, truncate(m, 26))
			}
			add(" " + chips)
		} else {
			add(fg(t.Muted, false, false, "No models known yet") + fg(t.Faint, false, false, "  — Test connection to fetch them"))
		}
		if p.Err != "" && a.testState == "" {
			for _, l := range wrapText("Last fetch failed: "+p.Err, rightW-2) {
				add(fg(t.Warn, false, false, l))
			}
		}
		if p.Preset.Docs != "" {
			add("")
			add(fg(t.Faint, false, false, truncate("Docs: "+p.Preset.Docs, rightW)))
		}
	}

	// Compose columns
	out := make([]string, bodyH)
	for i := 0; i < bodyH; i++ {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		selLeft := i-1+offset == a.provIdx && i > 0 && a.provSide == 0
		lw := leftW
		if selLeft {
			out[i] = "SEL:" + pad(l, lw) + fg(t.Border, false, false, " │ ") + pad(r, rightW)
		} else {
			out[i] = pad(l, lw) + fg(t.Border, false, false, " │ ") + pad(r, rightW)
		}
	}
	return out
}

func kindLabel(kind string) string {
	switch kind {
	case "openai":
		return "OpenAI-compatible"
	case "anthropic":
		return "Anthropic API"
	case "gemini":
		return "Gemini API"
	}
	return kind
}

// --- skills pane ---------------------------------------------------------------

func (a *App) viewSkillsEditor(inner, bodyH int) []string {
	e := a.editor
	t := a.theme
	contentW := inner - 4
	if contentW < 20 {
		contentW = 20
	}
	e.content.SetWidth(contentW)
	contentH := clamp(bodyH-9, 4, 10)
	e.content.SetHeight(contentH)

	var lines []string
	lines = append(lines, " "+fg(t.Text, true, false, "New skill")+"  "+fg(t.Faint, false, false, "writes a SKILL.md the model can load"))
	fieldLabel := func(idx int, text, hint string) string {
		if e.field == idx {
			return fg(t.Accent, true, false, "▸ "+text) + "  " + fg(t.Faint, false, false, hint)
		}
		return "  " + fg(t.Muted, false, false, text) + "  " + fg(t.Faint, false, false, hint)
	}
	lines = append(lines, " "+fieldLabel(0, "Name", "short id, e.g. code-review"))
	lines = append(lines, "P3: "+e.nameInput.View())
	lines = append(lines, " "+fieldLabel(1, "Description", "when should the model use this skill?"))
	lines = append(lines, "P3: "+e.descInput.View())

	scope0, scope1 := fg(t.TextSub, false, false, " workspace"), fg(t.TextSub, false, false, " personal")
	if e.scope == 0 {
		scope0 = st(t.AccentInk, t.Accent).Bold(true).Render(" workspace ")
	} else {
		scope1 = st(t.AccentInk, t.Accent).Bold(true).Render(" personal ")
	}
	scopeLabel := fg(t.Muted, false, false, "Save to")
	if e.field == 2 {
		scopeLabel = fg(t.Accent, true, false, "▸ Save to")
	}
	lines = append(lines, " "+scopeLabel+"  "+scope0+"  "+scope1+"  "+fg(t.Faint, false, false, "←/→ or Space to switch"))

	lines = append(lines, " "+fieldLabel(3, "Instructions", "Markdown — tell the model exactly how to do the job"))
	ct := strings.Split(e.content.View(), "\n")
	for i := 0; i < contentH; i++ {
		row := ""
		if i < len(ct) {
			row = ct[i]
		}
		lines = append(lines, "P3: "+pad(row, inner-2))
	}
	if e.err != "" {
		lines = append(lines, " "+fg(t.Danger, false, false, truncate("✗ "+e.err, inner-2)))
	}
	for len(lines) < bodyH {
		lines = append(lines, "")
	}
	if len(lines) > bodyH {
		lines = lines[:bodyH]
	}
	return lines
}

func (a *App) viewSkillsPane(inner, bodyH int) []string {
	if a.editor != nil {
		return a.viewSkillsEditor(inner, bodyH)
	}
	t := a.theme
	var lines []string
	if len(a.skillsList) == 0 {
		lines = append(lines, "")
		lines = append(lines, " "+fg(t.Text, true, false, "No skills installed yet"))
		for _, l := range wrapText("Skills are folders with a SKILL.md file. bivir shows them to the model, and the model loads one with the skill tool whenever a task matches. Press n to create your first skill.", inner-3) {
			lines = append(lines, " "+fg(t.Muted, false, false, l))
		}
		return lines
	}
	rowH := 2
	maxRows := maxInt(1, bodyH/rowH-1)
	offset := 0
	if a.skillsIdx >= maxRows {
		offset = a.skillsIdx - maxRows + 1
	}
	for i := offset; i < len(a.skillsList) && (i-offset) < maxRows; i++ {
		sk := a.skillsList[i]
		sel := i == a.skillsIdx
		attached := false
		if a.sess != nil {
			for _, x := range a.sess.Skills {
				if x == sk.ID {
					attached = true
				}
			}
		}
		mark := "  "
		name := fg(t.TextSub, false, false, sk.Name)
		if sel {
			mark = fg(t.Accent, true, false, "▸") + " "
			name = fg(t.Text, true, false, sk.Name)
		}
		dot := fg(t.Faint, false, false, "○")
		attachLabel := fg(t.Faint, false, false, "not attached")
		if attached {
			dot = fg(t.Accent, false, false, "◈")
			attachLabel = fg(t.Accent, false, false, "attached")
		}
		line1 := mark + dot + " " + name + "  " + fg(t.Faint, false, false, sk.SourceLabel)
		right := attachLabel
		if a.skillConfirm == sk.ID {
			right = fg(t.Danger, true, false, "press d again to delete")
		}
		line1 = lrLine(line1, right+" ", inner)
		desc := "    " + fg(t.Muted, false, false, truncate(sk.Description, inner-6))
		if sel {
			lines = append(lines, "SEL:"+line1)
		} else {
			lines = append(lines, line1)
		}
		lines = append(lines, desc)
	}
	// details for selected
	for len(lines) < bodyH-2 {
		lines = append(lines, "")
	}
	if a.skillsIdx >= 0 && a.skillsIdx < len(a.skillsList) {
		sk := a.skillsList[a.skillsIdx]
		if len(lines) > bodyH-2 {
			lines = lines[:bodyH-2]
		}
		lines = append(lines, fg(t.Border, false, false, strings.Repeat("╌", inner)))
		src := "read-only"
		if sk.Editable {
			src = "editable"
		}
		lines = append(lines, " "+fg(t.Faint, false, false, truncate(sk.SourceLabel+" · "+src+" · "+sk.Dir, inner-2)))
	}
	return lines
}

func (a *App) startSkillEditor() {
	name := textinput.New()
	name.Placeholder = "my-skill"
	name.CharLimit = 60
	name.Prompt = ""
	name.Cursor.SetMode(cursor.CursorStatic)
	desc := textinput.New()
	desc.Placeholder = "What it does and when to use it"
	desc.CharLimit = 220
	desc.Prompt = ""
	desc.Cursor.SetMode(cursor.CursorStatic)
	ct := textarea.New()
	ct.Prompt = ""
	ct.ShowLineNumbers = false
	ct.Placeholder = "# My skill\n\nWhen the user asks for X, do Y step by step…"
	ct.CharLimit = 0
	ct.MaxHeight = 12
	ct.MaxWidth = 500
	ct.SetHeight(8)
	ct.SetWidth(50)
	ct.Cursor.SetMode(cursor.CursorStatic)
	a.editor = &skillEditor{nameInput: name, descInput: desc, content: ct, field: 0}
	a.styleEditor()
	a.syncAllFocus()
}

func (a *App) saveEditor() tea.Cmd {
	e := a.editor
	if e == nil {
		return nil
	}
	name := strings.TrimSpace(e.nameInput.Value())
	if name == "" {
		e.err = "Give the skill a name first."
		return nil
	}
	content := strings.TrimSpace(e.content.Value())
	if content == "" {
		e.err = "Instructions cannot be empty."
		return nil
	}
	scope := "workspace"
	if e.scope == 1 {
		scope = "personal"
	}
	sk, err := a.opt.Skills.Create(name, e.descInput.Value(), content, scope)
	if err != nil {
		e.err = err.Error()
		return nil
	}
	e.err = ""
	a.editor = nil
	a.skillsList = a.opt.Skills.List()
	for i, s := range a.skillsList {
		if s.ID == sk.ID {
			a.skillsIdx = i
		}
	}
	a.syncAllFocus()
	return a.toastMsg("Skill "+sk.ID+" created", "ok")
}

func (a *App) moveEditorField(dir int) {
	if a.editor == nil {
		return
	}
	a.editor.field = (a.editor.field + dir + 4) % 4
	a.editor.err = ""
	a.syncAllFocus()
}

func (a *App) deleteSelectedSkill() tea.Cmd {
	if a.skillsIdx < 0 || a.skillsIdx >= len(a.skillsList) {
		return nil
	}
	sk := a.skillsList[a.skillsIdx]
	if err := a.opt.Skills.Delete(sk.ID); err != nil {
		a.skillConfirm = ""
		return a.toastMsg(err.Error(), "err")
	}
	// Detach from the current session if needed.
	if a.sess != nil {
		var next []string
		for _, x := range a.sess.Skills {
			if x != sk.ID {
				next = append(next, x)
			}
		}
		if len(next) != len(a.sess.Skills) {
			if a.sess.ID == "" {
				a.sess.Skills = next
			} else if !a.running {
				if sess, err := a.opt.Mgr.UpdateSession(a.sess.ID, func(s *store.Session) error { s.Skills = next; return nil }); err == nil {
					a.sess.Skills = sess.Skills
				}
			}
		}
	}
	a.skillConfirm = ""
	a.skillsList = a.opt.Skills.List()
	a.skillsIdx = clamp(a.skillsIdx, 0, maxInt(0, len(a.skillsList)-1))
	return a.toastMsg("Skill "+sk.ID+" deleted", "ok")
}

func (a *App) toggleSkillAttach(id string) tea.Cmd {
	if a.sess == nil {
		return nil
	}
	has := false
	for _, x := range a.sess.Skills {
		if x == id {
			has = true
		}
	}
	var next []string
	if has {
		for _, x := range a.sess.Skills {
			if x != id {
				next = append(next, x)
			}
		}
	} else {
		next = append(append([]string{}, a.sess.Skills...), id)
	}
	if a.sess.ID == "" {
		a.sess.Skills = next
		return nil
	}
	if a.running {
		return a.toastMsg("Still responding — press Esc to stop before changing skills", "warn")
	}
	sess, err := a.opt.Mgr.UpdateSession(a.sess.ID, func(s *store.Session) error {
		s.Skills = next
		return nil
	})
	if err != nil {
		return a.toastMsg(err.Error(), "err")
	}
	a.sess.Skills = sess.Skills
	a.sess.UpdatedAt = sess.UpdatedAt
	return nil
}

// --- appearance pane -------------------------------------------------------------

func (a *App) viewAppearancePane(inner, bodyH int) []string {
	t := a.theme
	var lines []string
	lines = append(lines, fg(t.Border, false, false, strings.Repeat("╌", inner)))
	for i := range ThemeList {
		row := a.themeRow(i, inner)
		if i == a.thCursor {
			lines = append(lines, "SEL:"+row)
		} else {
			lines = append(lines, row)
		}
	}
	lines = append(lines, fg(t.Border, false, false, strings.Repeat("╌", inner)))
	note := "Themes recolor the whole interface live. Your choice is saved in config.json."
	for _, l := range wrapText(note, inner-2) {
		lines = append(lines, " "+fg(t.Faint, false, false, l))
	}
	return lines
}

// --- behavior pane -----------------------------------------------------------------

func (a *App) behaviorRowCount() int {
	n := 4 // 3 modes + "set current model as default"
	n += len(a.conf.AlwaysAllow)
	return n
}

func (a *App) viewBehaviorPane(inner, bodyH int) []string {
	t := a.theme
	var lines []string
	lines = append(lines, " "+fg(t.Muted, true, false, "Tool permissions"))
	modes := []struct{ id, name, desc string }{
		{"ask", "Ask before changes", "File edits and commands wait for your approval. Read-only tools run freely."},
		{"auto", "Auto-approve tools", "bivir edits files and runs commands without asking. Use in trusted workspaces."},
		{"readonly", "Read-only", "bivir can read, search and fetch, but cannot modify files or run commands."},
	}
	row := 0
	for _, m := range modes {
		sel := row == a.behaviorIdx
		mark := "  "
		if sel {
			mark = fg(t.Accent, true, false, "▸") + " "
		}
		radio := fg(t.Faint, false, false, "○")
		if a.conf.PermissionMode == m.id {
			radio = fg(t.Accent, true, false, "●")
		}
		name := fg(t.TextSub, false, false, m.name)
		if sel {
			name = fg(t.Text, true, false, m.name)
		}
		lines = append(lines, mark+radio+" "+name)
		for _, l := range wrapText(m.desc, inner-8) {
			lines = append(lines, "      "+fg(t.Muted, false, false, l))
		}
		row++
	}
	lines = append(lines, "")
	// set default model action
	sel := row == a.behaviorIdx
	mark := "  "
	if sel {
		mark = fg(t.Accent, true, false, "▸") + " "
	}
	cur := a.currentProvider() + " / " + a.modelOf()
	lines = append(lines, mark+fg(t.TextSub, false, false, "Use current chat model as default for new sessions")+"  "+fg(t.Faint, false, false, "("+truncate(cur, 34)+")"))
	row++
	lines = append(lines, "  "+fg(t.Faint, false, false, "current default: "+a.conf.DefaultProvider+" / "+a.conf.DefaultModel))
	lines = append(lines, "")

	lines = append(lines, " "+fg(t.Muted, true, false, "Always allowed tools"))
	if len(a.conf.AlwaysAllow) == 0 {
		lines = append(lines, "  "+fg(t.Faint, false, true, "None — every edit or command asks first (in Ask mode)."))
	} else {
		for _, tool := range a.conf.AlwaysAllow {
			sel := row == a.behaviorIdx
			mark := "  "
			if sel {
				mark = fg(t.Accent, true, false, "▸") + " "
			}
			hint := ""
			if sel {
				hint = fg(t.Danger, false, false, "Enter — remove")
			}
			lines = append(lines, lrLine(mark+fg(t.TextSub, false, false, tool), hint+" ", inner))
			row++
		}
	}
	lines = append(lines, "")
	lines = append(lines, " "+fg(t.Muted, true, false, "Environment"))
	env := []string{
		"workspace  " + a.root(),
		"data       " + a.opt.DataDir,
		"config     " + a.opt.Cfg.Path(),
	}
	for _, e := range env {
		for i, l := range wrapText(e, inner-2) {
			if i == 0 {
				lines = append(lines, "  "+fg(t.Faint, false, false, l))
			} else {
				lines = append(lines, "    "+fg(t.Faint, false, false, l))
			}
		}
	}
	return lines
}

// --- settings shell -------------------------------------------------------------------

func (a *App) viewSettings() []string {
	t := a.theme
	boxW := clamp(a.width-6, 66, 100)
	if boxW > a.width-2 {
		boxW = a.width - 2
	}
	inner := boxW - 4
	boxH := clamp(a.height-5, 18, 26)
	bodyH := boxH - 6 // borders + tabs + separator + hint

	// tabs header
	tabNames := []string{"Providers", "Skills", "Appearance", "Behavior"}
	var hdr strings.Builder
	for i, name := range tabNames {
		if i == a.setTab {
			hdr.WriteString(st(t.AccentInk, t.Accent).Bold(true).Render(" " + name + " "))
		} else {
			hdr.WriteString(fg(t.Muted, false, false, " "+name+" "))
		}
		if i < len(tabNames)-1 {
			hdr.WriteString(" ")
		}
	}
	headLine := lrLine(" "+hdr.String(), fg(t.Faint, false, false, "Tab next section "), inner)

	lines := []string{headLine, fg(t.Border, false, false, strings.Repeat("╌", inner))}
	var body []string
	hint := ""

	switch a.setTab {
	case 0:
		body = a.viewProvidersPane(inner, bodyH)
		if a.provSide == 0 {
			hint = "↑↓ provider · Enter edit · t test · Tab section · Esc close"
		} else {
			hint = "↑↓ field · Enter save / test · Ctrl+X remove key · Esc back to list"
		}
	case 1:
		body = a.viewSkillsPane(inner, bodyH)
		if a.editor != nil {
			hint = "Tab/↑↓ next field · Ctrl+S save · Esc cancel"
			if a.editor.field == 2 {
				hint = "←/→ or Space switch scope · Tab next field · Ctrl+S save · Esc cancel"
			}
		} else {
			hint = "↑↓ select · Space attach · Enter view · n new · d delete · Esc close"
		}
	case 2:
		body = a.viewAppearancePane(inner, bodyH)
		hint = "↑↓ preview live · Enter save theme · Tab section · Esc revert"
	case 3:
		body = a.viewBehaviorPane(inner, bodyH)
		hint = "↑↓ select · Enter activate · Tab section · Esc close"
	}
	for len(body) < bodyH {
		body = append(body, "")
	}
	if len(body) > bodyH {
		body = body[:bodyH]
	}
	lines = append(lines, body...)
	return a.modal("Settings", lines, boxW, hint)
}

func (a *App) keySettings(key string, msg tea.KeyMsg) tea.Cmd {
	lower := strings.ToLower(key)
	switch lower {
	case "esc":
		switch {
		case a.setTab == 0 && a.provSide == 1:
			a.provSide = 0
			a.testState = ""
			a.testMsg = ""
			a.syncAllFocus()
		case a.setTab == 1 && a.editor != nil:
			a.editor = nil
			a.skillConfirm = ""
			a.syncAllFocus()
		case a.setTab == 1 && a.skillConfirm != "":
			a.skillConfirm = ""
		default:
			a.leaveSettingsTab()
			a.closeOverlay()
		}
		return nil
	case "tab":
		a.switchSettingsTab(1)
		return nil
	case "shift+tab":
		a.switchSettingsTab(-1)
		return nil
	}

	switch a.setTab {
	case 0:
		return a.keySettingsProviders(lower, msg)
	case 1:
		return a.keySettingsSkills(lower, key, msg)
	case 2:
		return a.keySettingsAppearance(lower, msg)
	case 3:
		return a.keySettingsBehavior(lower, msg)
	}
	return nil
}

func (a *App) keySettingsProviders(lower string, msg tea.KeyMsg) tea.Cmd {
	if a.provSide == 0 {
		switch lower {
		case "up", "k":
			if a.provIdx > 0 {
				a.provIdx--
				a.loadProviderForm()
				a.syncAllFocus()
			}
		case "down", "j":
			if a.provIdx < len(a.providers)-1 {
				a.provIdx++
				a.loadProviderForm()
				a.syncAllFocus()
			}
		case "enter", "right", "l":
			if fields := a.provFields(); len(fields) > 0 {
				a.provSide = 1
				a.provField = fields[0]
				a.syncAllFocus()
			} else {
				return a.toastMsg("This provider needs no configuration", "info")
			}
		case "t":
			if fields := a.provFields(); len(fields) > 0 {
				return a.testProvider()
			}
		}
		return nil
	}
	// form side
	switch lower {
	case "up", "k":
		a.moveProvField(-1)
	case "down", "j":
		a.moveProvField(1)
	case "left", "h":
		a.provSide = 0
		a.syncAllFocus()
	case "enter":
		switch a.provField {
		case 0, 1:
			_, cmd := a.saveProvider(false)
			return cmd
		case 2:
			_, cmd := a.saveProvider(false)
			return cmd
		case 3:
			return a.testProvider()
		}
	case "ctrl+s":
		_, cmd := a.saveProvider(false)
		return cmd
	case "ctrl+x":
		if a.provField == 0 {
			return a.clearProviderKey()
		}
	default:
		return tea.Batch(a.updateOverlayInput(msg)...)
	}
	return nil
}

func (a *App) keySettingsSkills(lower, key string, msg tea.KeyMsg) tea.Cmd {
	if a.editor != nil {
		e := a.editor
		switch lower {
		case "ctrl+s":
			return a.saveEditor()
		case "up":
			if e.field != 3 {
				a.moveEditorField(-1)
				return nil
			}
		case "down":
			if e.field != 3 {
				a.moveEditorField(1)
				return nil
			}
		case "enter":
			if e.field == 0 || e.field == 1 {
				a.moveEditorField(1)
				return nil
			}
			if e.field == 2 {
				e.scope = 1 - e.scope
				return nil
			}
		case "left", "right":
			if e.field == 2 {
				e.scope = 1 - e.scope
				return nil
			}
		case " ":
			if e.field == 2 {
				e.scope = 1 - e.scope
				return nil
			}
		case "ctrl+o":
			// let the user type nothing special; fall through to input
		}
		e.err = ""
		return tea.Batch(a.updateOverlayInput(msg)...)
	}

	a.skillConfirm = ""
	switch lower {
	case "up", "k":
		if a.skillsIdx > 0 {
			a.skillsIdx--
		}
	case "down", "j":
		if a.skillsIdx < len(a.skillsList)-1 {
			a.skillsIdx++
		}
	case " ", "space":
		if a.skillsIdx >= 0 && a.skillsIdx < len(a.skillsList) {
			return a.toggleSkillAttach(a.skillsList[a.skillsIdx].ID)
		}
	case "enter", "right", "l":
		if a.skillsIdx >= 0 && a.skillsIdx < len(a.skillsList) {
			return a.openSkillView(a.skillsList[a.skillsIdx].ID)
		}
	case "n":
		a.startSkillEditor()
	case "d":
		if a.skillsIdx >= 0 && a.skillsIdx < len(a.skillsList) {
			sk := a.skillsList[a.skillsIdx]
			if !sk.Editable {
				return a.toastMsg("This skill is read-only — only skills in .bivir/skills can be deleted here", "warn")
			}
			a.skillConfirm = sk.ID
			return nil
		}
	case "y":
		if a.skillConfirm != "" {
			return a.deleteSelectedSkill()
		}
	}
	return nil
}

func (a *App) keySettingsAppearance(lower string, msg tea.KeyMsg) tea.Cmd {
	switch lower {
	case "up", "k":
		if a.thCursor > 0 {
			a.thCursor--
			a.applyTheme(ThemeList[a.thCursor])
		}
	case "down", "j":
		if a.thCursor < len(ThemeList)-1 {
			a.thCursor++
			a.applyTheme(ThemeList[a.thCursor])
		}
	case "enter":
		id := ThemeList[a.thCursor].ID
		if cmd := a.saveTheme(id); cmd != nil {
			return cmd
		}
		return a.toastMsg(ThemeByID(id).Name+" theme saved", "ok")
	case "home":
		a.thCursor = 0
		a.applyTheme(ThemeList[0])
	case "end":
		a.thCursor = len(ThemeList) - 1
		a.applyTheme(ThemeList[a.thCursor])
	}
	return nil
}

func (a *App) keySettingsBehavior(lower string, msg tea.KeyMsg) tea.Cmd {
	switch lower {
	case "up", "k":
		if a.behaviorIdx > 0 {
			a.behaviorIdx--
		}
	case "down", "j":
		if a.behaviorIdx < a.behaviorRowCount()-1 {
			a.behaviorIdx++
		}
	case "enter", " ":
		return a.activateBehaviorRow()
	}
	return nil
}

func (a *App) activateBehaviorRow() tea.Cmd {
	idx := a.behaviorIdx
	if idx < 3 {
		mode := []string{"ask", "auto", "readonly"}[idx]
		if err := a.setPermissionMode(mode); err != nil {
			return a.toastMsg(err.Error(), "err")
		}
		return a.toastMsg("Permission mode: "+modeLabel(mode), "ok")
	}
	if idx == 3 {
		pid := a.currentProvider()
		model := a.modelOf()
		if model == "" {
			return a.toastMsg("Pick a model first with Ctrl+P", "warn")
		}
		if err := a.opt.Cfg.Update(func(c *config.Config) {
			c.DefaultProvider = pid
			c.DefaultModel = model
		}); err != nil {
			return a.toastMsg(err.Error(), "err")
		}
		a.conf = a.opt.Cfg.Get()
		return a.toastMsg("New sessions will use "+pid+" / "+model, "ok")
	}
	toolIdx := idx - 4
	if toolIdx >= 0 && toolIdx < len(a.conf.AlwaysAllow) {
		tool := a.conf.AlwaysAllow[toolIdx]
		if err := a.opt.Cfg.Update(func(c *config.Config) {
			var next []string
			for _, t := range c.AlwaysAllow {
				if t != tool {
					next = append(next, t)
				}
			}
			c.AlwaysAllow = next
		}); err != nil {
			return a.toastMsg(err.Error(), "err")
		}
		a.conf = a.opt.Cfg.Get()
		a.behaviorIdx = clamp(a.behaviorIdx, 0, a.behaviorRowCount()-1)
		return a.toastMsg(tool+" will ask for approval again", "ok")
	}
	return nil
}

func (a *App) setPermissionMode(mode string) error {
	if err := a.opt.Cfg.Update(func(c *config.Config) { c.PermissionMode = mode }); err != nil {
		return err
	}
	a.conf = a.opt.Cfg.Get()
	return nil
}
